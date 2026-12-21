package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/cluster"
	"github.com/torrin-app/torrin/shared/failure"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
)

func (s *Server) submitJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Magnet string `json:"magnet"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Magnet == "" {
		web.WriteError(w, 400, "magnet required")
		return
	}
	s.ingestText(w, r, req.Magnet)
}

const deadReleaseTTL = 6 * time.Hour

var deadFailCodes = map[string]bool{
	failure.NoSources.Code:   true,
	failure.DeadLinks.Code:   true,
	failure.DeadMagnet.Code:  true,
	failure.Incomplete.Code:  true,
	failure.NotOnUsenet.Code: true,
}

// recentlyDead reports whether another grab for this hash failed as dead within
// the TTL, so we skip re-leeching a release with no working source yet.
func recentlyDead(siblings []*jobs.Job) bool {
	cutoff := time.Now().Add(-deadReleaseTTL)
	for _, j := range siblings {
		if j.Status == jobs.StatusFailed && j.UpdatedAt.After(cutoff) && deadFailCodes[j.FailCode] {
			return true
		}
	}
	return false
}

func (s *Server) cairnUnstreamable(ctx context.Context, infoHash string) bool {
	if s.Users == nil {
		return false
	}
	v, ok := s.Users.GetHealth(ctx, infoHash)
	return ok && v == "unstreamable"
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (s *Server) ingestText(w http.ResponseWriter, r *http.Request, input string) {
	user := middleware.GetUser(r)
	if s.blockedBySafety(w, r, user.ID, input) {
		return
	}
	if isWebURL(input) {
		if src := releaseSourceFor(input); src != "" {
			if middleware.GetPlan(r).ID == "free" {
				web.WriteError(w, 403, "grabbing from release sites requires a paid plan")
				return
			}
			s.submitMagnet(w, r, hosterInfoHash(input), input, releaseTitleFromURL(r.Context(), input), src, false, "")
			return
		}
		if s.knownHosterDomain(r.Context(), urlHost(input)) {
			s.submitHosterURL(w, r, input, "")
			return
		}
		s.submitMagnet(w, r, urlKey(input), input, "", jobs.SourceYtdlp, true, "")
		return
	}
	infoHash := extractInfoHash(input)
	if infoHash == "" {
		web.WriteError(w, 400, "cannot extract infohash")
		return
	}
	s.submitMagnet(w, r, infoHash, input, "", jobs.SourceTorrent, true, "")
}

func (s *Server) submitMagnet(w http.ResponseWriter, r *http.Request, infoHash, magnet, name string, source jobs.Source, budgetGate bool, password string) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	defer lockGrab(infoHash)()

	// 1. Reuse this account's live row before consulting shared cache state.
	siblings, _ := s.Jobs.ListByInfoHash(r.Context(), infoHash)
	if existing := userJobForHash(siblings, user.ID); existing != nil {
		if !existing.Status.Active() {
			existing.StreamURLs = s.signStreams(existing, r)
		}
		web.WriteJSON(w, 200, existing)
		return
	}

	// 2. Already cached → instant.
	if manifest.Playable(r.Context(), s.Store, infoHash) {
		job, err := s.buildCachedJob(r.Context(), infoHash, magnet, user.ID, source)
		if err != nil {
			web.WriteError(w, 500, "could not read from cache")
			return
		}
		job.StreamURLs = s.signStreams(job, r)
		web.WriteJSON(w, 200, job)
		return
	}

	// 3. Link another user's reusable physical cache to this account.
	if existing := reusableJobForHash(siblings); existing != nil {
		linked := &jobs.Job{
			UserID: user.ID, InfoHash: infoHash, Name: existing.Name, Magnet: magnet,
			Source: source, Status: existing.Status, Files: existing.Files, FileSize: existing.FileSize, Node: existing.Node,
		}
		activeLink := linked.Status.Active()
		responseStatus := http.StatusOK
		if activeLink {
			disposition, err := s.Slots.Admit(r.Context(), linked, plan, budgetGate)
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
		web.WriteJSON(w, responseStatus, linked)
		return
	}

	// 2b. Re-hydrate from a Cairn usenet archive instead of re-leeching the source.
	if s.Users != nil {
		if _, _, ok := s.Users.GetCairnArchive(r.Context(), infoHash); ok && !s.cairnUnstreamable(r.Context(), infoHash) {
			job := &jobs.Job{
				UserID: user.ID, InfoHash: infoHash, Magnet: magnet, Name: name,
				Source: jobs.SourceUsenet, Status: jobs.StatusPending,
				MaxBytes: plan.MaxTorrentBytes, Priority: plan.Priority,
			}
			disposition, err := s.Slots.Admit(r.Context(), job, plan, budgetGate)
			if err != nil {
				writeQueueError(w, err, s.Slots.MaxQueued())
				return
			}
			if disposition == jobs.AdmissionAdmitted {
				s.assign(job)
			}
			web.WriteJSON(w, admissionStatus(disposition), job)
			return
		}
	}

	// 2c. In the user's storage but evicted from cache → serve from BYOS, re-warm the cache in the background.
	if s.serveFromBYOS(w, r, infoHash, magnet, source) {
		return
	}

	// Skip a fresh leech for a release another grab just found dead (no peers /
	// dead links); self-heals after the TTL in case sources return.
	if recentlyDead(siblings) {
		web.WriteError(w, 409, failure.NoSources.Msg)
		return
	}

	// 3. New download, monthly quota + durable queue admission.
	if s.Users != nil {
		if over, _ := s.Users.MonthlyQuotaExceeded(r.Context(), user.ID, plan.MonthlyIngestBytes); over {
			web.WriteError(w, 429, "monthly download limit reached, resets on the 1st")
			return
		}
	}
	job := &jobs.Job{
		UserID: user.ID, InfoHash: infoHash, Magnet: magnet, Name: name,
		Source: source, MaxBytes: plan.MaxTorrentBytes, Priority: plan.Priority,
		Password: password,
	}
	disposition, err := s.Slots.Admit(r.Context(), job, plan, budgetGate)
	if err != nil {
		writeQueueError(w, err, s.Slots.MaxQueued())
		return
	}
	if disposition == jobs.AdmissionAdmitted {
		s.assign(job)
	}
	web.WriteJSON(w, admissionStatus(disposition), job)
}

func (s *Server) assign(job *jobs.Job) {
	cluster.Assign(context.Background(), s.Bus, s.JobsPG, s.Jobs, job)
}

func writeQueueError(w http.ResponseWriter, err error, max int) {
	if errors.Is(err, jobs.ErrQueueFull) {
		web.WriteError(w, 429, fmt.Sprintf("download queue full (%d/%d)", max, max))
		return
	}
	web.WriteError(w, 500, "could not queue this download")
}
