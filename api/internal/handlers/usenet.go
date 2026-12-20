package handlers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/release"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/nzburl"
)

const maxUsenetConns = 30

const (
	usenetFailCooldown    = 30 * time.Minute
	usenetDeleteTombstone = 24 * time.Hour
)

func (s *Server) registerUsenetRoutes(mux *http.ServeMux, authMW func(http.Handler) http.Handler) {
	mux.Handle("POST /api/jobs/nzb", authMW(http.HandlerFunc(s.submitNZB)))
	mux.Handle("POST /api/usenet/credentials", authMW(http.HandlerFunc(s.setUsenetCreds)))
	mux.Handle("GET /api/usenet/credentials", authMW(http.HandlerFunc(s.getUsenetCreds)))
	mux.Handle("DELETE /api/usenet/credentials", authMW(http.HandlerFunc(s.delUsenetCreds)))
	mux.Handle("POST /api/usenet/test", authMW(http.HandlerFunc(s.testUsenetCreds)))
}

func (s *Server) submitNZB(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 20*1024*1024)
	body, err := readNZBBody(r)
	if err != nil {
		web.WriteError(w, 400, "could not read nzb")
		return
	}
	name := strings.TrimSuffix(r.URL.Query().Get("name"), ".nzb")
	s.ingestNZB(w, r, middleware.GetUser(r), middleware.GetPlan(r), body, name, "", true, "")
}

func readNZBBody(r *http.Request) ([]byte, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		file, _, err := r.FormFile("nzb")
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return io.ReadAll(file)
	}
	return io.ReadAll(r.Body)
}

func usenetEntitled(hasOwnCreds bool, plan plans.Plan) bool {
	return (hasOwnCreds && plans.CanBYOK(plan.ID)) || plan.SystemUsenet
}

func userJobForHash(sibs []*jobs.Job, userID string) *jobs.Job {
	for _, j := range sibs {
		if j != nil && j.UserID == userID && !j.Seed && j.Status != jobs.StatusFailed && j.Status != jobs.StatusEvicted {
			return j
		}
	}
	return nil
}

func reusableJobForHash(sibs []*jobs.Job) *jobs.Job {
	for _, j := range sibs {
		if j != nil && !j.Seed && j.Status != jobs.StatusFailed && j.Status != jobs.StatusEvicted {
			return j
		}
	}
	return nil
}

func tombstoneBlocks(explicit, tombstoned bool) bool {
	return !explicit && tombstoned
}

func recentlyFailed(sibs []*jobs.Job, userID string, within time.Duration) *jobs.Job {
	cutoff := time.Now().Add(-within)
	for _, j := range sibs {
		if j.UserID == userID && j.Status == jobs.StatusFailed && j.UpdatedAt.After(cutoff) {
			return j
		}
	}
	return nil
}

func usenetConfigured(hasLegacyCreds bool, enabledProviders int) bool {
	return hasLegacyCreds || enabledProviders > 0
}

func (s *Server) hasUsenetProvider(ctx context.Context, userID string) bool {
	_, err := s.Users.GetUsenetCreds(ctx, userID)
	ps, _ := s.Users.EnabledUsenetProviders(ctx, userID)
	return usenetConfigured(err == nil, len(ps))
}

func (s *Server) ingestNZB(w http.ResponseWriter, r *http.Request, user *auth.User, plan plans.Plan, body []byte, nameHint, imdb string, explicit bool, nzbURL string) {
	if plans.UsenetBlocked(user.ID) {
		web.WriteError(w, 503, "usenet is temporarily disabled, it will be back soon")
		return
	}
	if !usenetEntitled(s.hasUsenetProvider(r.Context(), user.ID), plan) {
		web.WriteError(w, 403, "usenet needs your own provider, add NNTP credentials in settings, or upgrade to a plan that includes usenet")
		return
	}

	parsed, err := nzb.ParseBytes(body)
	if err != nil || len(parsed.Files) == 0 {
		web.WriteError(w, 400, "invalid nzb file")
		return
	}

	hash := nzb.Hash(parsed)

	screenTexts := []string{parsed.Name()}
	for _, f := range parsed.Files {
		screenTexts = append(screenTexts, f.Subject, f.Filename)
	}
	if s.blockedBySafetyHash(w, r, user.ID, hash, screenTexts...) {
		return
	}

	dedupKey := hash
	if nzbURL != "" {
		dedupKey = nzburl.Hash(nzbURL)
	}
	defer lockGrab(dedupKey)()

	// Obfuscated indexers re-roll message-ids (so a new content hash) on every
	// fetch; players re-resolve on buffering. Dedup on the stable nzb link so a
	// retry reuses the first job instead of starting another download.
	if nzbURL != "" && s.JobsPG != nil {
		if prior, err := s.JobsPG.ContentHashByURL(r.Context(), dedupKey); err == nil && prior != "" {
			hash = prior
		} else {
			s.JobsPG.MapNzbURL(r.Context(), dedupKey, hash)
		}
	}

	sibs, _ := s.Jobs.ListByInfoHash(r.Context(), hash)
	if j := userJobForHash(sibs, user.ID); j != nil {
		if !j.Status.Active() {
			j.StreamURLs = s.signStreams(j, r)
		}
		s.usenetStreamOverlay(r.Context(), user, body, parsed, j)
		web.WriteJSON(w, 200, j)
		return
	}

	if s.Users != nil {
		tombstoned := s.Users.UsenetTombstoned(r.Context(), user.ID, hash)
		if tombstoneBlocks(explicit, tombstoned) {
			web.WriteError(w, 409, "you removed this download, search for it again to re-add")
			return
		}
		if tombstoned {
			s.Users.ClearUsenetTombstone(r.Context(), user.ID, hash)
		}
	}
	if j := recentlyFailed(sibs, user.ID, usenetFailCooldown); j != nil {
		msg := j.Error
		if msg == "" {
			msg = "this release failed recently, try again later"
		}
		web.WriteError(w, 409, msg)
		return
	}

	name := nameHint
	if name == "" {
		name = parsed.Name()
	}
	if name == "" {
		name = "usenet download"
	}

	season, episode, hasEpisode := release.ParseSeasonEpisode(name)
	if hasEpisode && s.JobsPG != nil {
		// Serialize concurrent grabs for the same episode. A single click can fire
		// several stream requests at once; without this they all run the reuse
		// check below before any job commits, so each starts its own download. The
		// first grab wins and creates the job; the rest then find it and attach.
		defer lockEpisode(user.ID, name, season, episode)()
		// Players rotate release candidates while an episode buffers (or retry the
		// moment one finishes); each is a different NZB (different hash), so the
		// exact-hash dedup above misses them and every candidate starts its own
		// download. Point this one at the copy the user already has instead of
		// piling up duplicates.
		if j, err := s.JobsPG.EpisodeReuseJob(r.Context(), user.ID, name, season, episode); err == nil && j != nil && !strings.EqualFold(j.InfoHash, hash) {
			if j.Status.Active() {
				// Attach to the in-flight copy even when it isn't directly
				// streamable yet -- obfuscated/RAR posts only play once published,
				// and the player polls this job until it is. Falling through on an
				// empty stream link is what spawned a fresh download per retry.
				s.applyUsenetStreamLink(r.Context(), user, j)
				web.WriteJSON(w, 200, j)
				return
			}
			if manifest.Playable(r.Context(), s.Store, j.InfoHash) {
				j.StreamURLs = s.signStreams(j, r)
				web.WriteJSON(w, 200, j)
				return
			}
		}
	}

	size := parsed.TotalSize()
	if plan.MaxTorrentBytes > 0 && size > plan.MaxTorrentBytes {
		web.WriteError(w, 400, fmt.Sprintf("nzb too large (%dGB, max %dGB)", size/1e9, plan.MaxTorrentBytes/1e9))
		return
	}

	if manifest.Playable(r.Context(), s.Store, hash) {
		job, err := s.buildCachedJob(r.Context(), hash, "", user.ID, jobs.SourceUsenet)
		if err != nil {
			web.WriteError(w, 500, "could not read from cache")
			return
		}
		job.Name = name
		job.Season, job.Episode = season, episode
		if imdb != "" {
			s.JobsPG.SetIMDB(r.Context(), hash, imdb)
			job.IMDBID = imdb
		}
		job.StreamURLs = s.signStreams(job, r)
		web.WriteJSON(w, 200, job)
		return
	}

	if existing := reusableJobForHash(sibs); existing != nil {
		linked := &jobs.Job{
			UserID: user.ID, InfoHash: hash, Name: existing.Name, Source: jobs.SourceUsenet,
			Status: existing.Status, Files: existing.Files, FileSize: existing.FileSize, Node: existing.Node,
			IMDBID: existing.IMDBID, Season: season, Episode: episode,
		}
		activeLink := linked.Status.Active()
		responseStatus := http.StatusOK
		if activeLink {
			disposition, err := s.Slots.Admit(r.Context(), linked, plan, true)
			if err != nil {
				writeQueueError(w, err, s.Slots.MaxQueued())
				return
			}
			if disposition == jobs.AdmissionAdmitted {
				s.assign(linked)
			}
			responseStatus = admissionStatus(disposition)
		} else if err := s.Jobs.Create(r.Context(), linked); err != nil {
			web.WriteError(w, 500, "could not start this download")
			return
		}
		if !linked.Status.Active() {
			linked.StreamURLs = s.signStreams(linked, r)
		}
		s.usenetStreamOverlay(r.Context(), user, body, parsed, linked)
		web.WriteJSON(w, responseStatus, linked)
		return
	}

	if over, _ := s.Users.MonthlyQuotaExceeded(r.Context(), user.ID, plan.MonthlyIngestBytes); over {
		web.WriteError(w, 429, "monthly download limit reached, resets on the 1st")
		return
	}
	// Per-day system-usenet cap. Only fresh provider pulls reach here (cached
	// reuses and cairn restores returned earlier), and only system usenet hits
	// our pool -- BYOK uses the user's own provider, so it's exempt.
	if plan.DailyUsenetBytes > 0 && !s.hasUsenetProvider(r.Context(), user.ID) {
		used, _ := s.Users.DailyUsenetGrabbed(r.Context(), user.ID)
		wasted, _ := s.JobsPG.DailyUsenetWastedBytes(r.Context(), user.ID)
		if used+size > plans.EffectiveDailyUsenetCap(plan.DailyUsenetBytes, wasted) {
			web.WriteError(w, 429, "daily usenet limit reached, try again tomorrow")
			return
		}
		s.Users.AddDailyUsenetGrab(r.Context(), user.ID, size)
	}
	if err := s.Store.Put(r.Context(), nzb.StorageKey(hash), bytes.NewReader(body), "application/x-nzb"); err != nil {
		web.WriteError(w, 500, "failed to store nzb")
		return
	}
	s.Users.SetJobNZB(r.Context(), hash, body)

	job := &jobs.Job{
		UserID: user.ID, InfoHash: hash, Name: name, FileSize: size,
		Source: jobs.SourceUsenet, IMDBID: imdb,
		MaxBytes: plan.MaxTorrentBytes, Priority: plan.Priority,
		Season: season, Episode: episode,
	}
	disposition, err := s.Slots.Admit(r.Context(), job, plan, true)
	if err != nil {
		writeQueueError(w, err, s.Slots.MaxQueued())
		return
	}
	if disposition == jobs.AdmissionAdmitted {
		s.assign(job)
	}
	s.usenetStreamOverlay(r.Context(), user, body, parsed, job)
	web.WriteJSON(w, admissionStatus(disposition), job)
}
