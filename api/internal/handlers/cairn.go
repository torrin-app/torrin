package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/events"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

func canCairn(plan plans.Plan, user *auth.User) bool {
	return plan.ID != "free" && plan.ID != "starter" && user.Recurrence != "days"
}

func (s *Server) registerCairnRoutes(mux *http.ServeMux, authMW func(http.Handler) http.Handler) {
	mux.Handle("POST /api/cairn", authMW(http.HandlerFunc(s.cairnCreate)))
	mux.Handle("GET /api/cairn", authMW(http.HandlerFunc(s.cairnList)))
	mux.Handle("POST /api/cairn/{hash}/restore", authMW(http.HandlerFunc(s.cairnRestore)))
	mux.Handle("DELETE /api/cairn/{hash}", authMW(http.HandlerFunc(s.cairnDelete)))
}

func (s *Server) cairnCreate(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	if plans.CairnDisabled {
		web.WriteError(w, 503, "cairn is temporarily unavailable, it will be back soon")
		return
	}
	if !canCairn(plan, user) {
		web.WriteError(w, 403, "cairn is available on monthly, yearly, and lifetime plans")
		return
	}
	var req struct {
		InfoHash string `json:"info_hash"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		web.WriteError(w, 400, "invalid request body")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if len(hash) != 40 {
		web.WriteError(w, 400, "invalid info hash")
		return
	}

	_, _, archived := s.Cairns.GetCairnArchive(r.Context(), hash)
	node := ""
	if !archived {
		job, err := s.Jobs.GetByInfoHash(r.Context(), hash)
		if err != nil || job == nil || job.Status != jobs.StatusComplete {
			web.WriteError(w, 409, "file must finish downloading before it can be cairned")
			return
		}
		node = job.Node
		if plan.CairnMaxBytes > 0 {
			if used, _ := s.Cairns.UserCairnBytes(r.Context(), user.ID); used+job.FileSize > plan.CairnMaxBytes {
				web.WriteError(w, 403, "cairn archive limit reached for your plan")
				return
			}
		}
	}
	if err := s.Cairns.AddUserCairn(r.Context(), user.ID, hash); err != nil {
		web.WriteError(w, 500, "failed to save cairn")
		return
	}
	if !archived {
		if err := s.Bus.Publish(events.CairnRequested, events.CairnRequest{InfoHash: hash, Node: node}); err != nil {
			web.WriteError(w, 500, "failed to queue cairn")
			return
		}
		web.WriteJSON(w, 202, map[string]string{"status": "queued"})
		return
	}
	web.WriteJSON(w, 200, map[string]string{"status": "archived"})
}

func (s *Server) RunCairnBackfill(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.cairnBackfillSweep(ctx)
		t.Reset(30 * time.Minute)
	}
}

func (s *Server) cairnBackfillSweep(ctx context.Context) {
	if s.CairnStore == nil {
		return
	}
	hashes, err := s.Cairns.CairnArchivesMissingFiles(ctx, 500)
	if err != nil || len(hashes) == 0 {
		return
	}
	filled := 0
	for _, hash := range hashes {
		if ctx.Err() != nil {
			return
		}
		data, err := s.CairnStore.GetBytes(ctx, nzb.StorageKey(hash))
		if err != nil {
			fb, ok := s.Cairns.GetCairnNZB(ctx, hash)
			if !ok {
				continue
			}
			data = fb
		}
		layout, err := s.cairnLayoutFromNZB(data)
		if err != nil || len(layout) == 0 {
			continue
		}
		if s.Cairns.SetCairnFiles(ctx, hash, layout) == nil {
			filled++
		}
	}
	slog.Info("cairn backfill", "filled", filled, "missing", len(hashes))
}

func (s *Server) cairnRestore(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	if plans.CairnDisabled {
		web.WriteError(w, 503, "cairn is temporarily unavailable, it will be back soon")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	_, name, ok := s.Cairns.GetCairnArchive(r.Context(), hash)
	if !ok {
		web.WriteError(w, 404, "no cairn archive for this item")
		return
	}
	if manifest.Playable(r.Context(), s.Store, hash) {
		job, err := s.buildCachedJob(r.Context(), hash, "", user.ID, jobs.SourceUsenet)
		if err != nil {
			web.WriteError(w, 500, "could not read from cache")
			return
		}
		job.StreamURLs = s.signStreams(job, r)
		web.WriteJSON(w, 200, job)
		return
	}
	if warm := s.cairnCachedJobs(r.Context(), []string{hash})[hash]; warm != nil {
		if streams, playable := s.nodeCairnStreams(r, hash, warm); playable {
			response := *warm
			if warm.UserID != user.ID {
				linked := &jobs.Job{
					UserID: user.ID, InfoHash: hash, Name: warm.Name, Source: jobs.SourceUsenet,
					Status: jobs.StatusComplete, Files: append([]jobs.File(nil), warm.Files...),
					FileSize: warm.FileSize, Node: warm.Node, IMDBID: warm.IMDBID,
				}
				if linked.Name == "" {
					linked.Name = name
				}
				if _, err := jobs.CreateAccountOnce(r.Context(), s.Jobs, linked); err != nil {
					web.WriteError(w, 500, "could not link warm cache")
					return
				}
				response = *linked
			}
			response.StreamURLs = streams
			web.WriteJSON(w, 200, &response)
			return
		}
	}
	if existing, err := s.Jobs.GetByInfoHash(r.Context(), hash); err == nil && existing != nil && existing.UserID == user.ID && existing.Status.Active() {
		web.WriteJSON(w, 200, existing)
		return
	}
	if !s.Cairns.HasUserCairn(r.Context(), user.ID, hash) {
		// shared cairn: anyone can restore any archive; adopt it into their library.
		if err := s.Cairns.AddUserCairn(r.Context(), user.ID, hash); err != nil {
			web.WriteError(w, 500, "failed to save cairn")
			return
		}
	}
	if over, _ := s.Users.MonthlyQuotaExceeded(r.Context(), user.ID, plan.MonthlyIngestBytes); over {
		web.WriteError(w, 429, "monthly download limit reached, resets on the 1st")
		return
	}
	job := &jobs.Job{
		UserID: user.ID, InfoHash: hash, Name: name,
		Source: jobs.SourceUsenet, Status: jobs.StatusPending,
		MaxBytes: plan.MaxTorrentBytes, Priority: plan.Priority,
	}
	disposition, err := s.Slots.Admit(r.Context(), job, plan, false)
	if err != nil {
		writeQueueError(w, err, s.Slots.MaxQueued())
		return
	}
	if disposition == jobs.AdmissionAdmitted {
		s.assign(job)
	}
	web.WriteJSON(w, admissionStatus(disposition), job)
}

func (s *Server) cairnDelete(w http.ResponseWriter, r *http.Request) {
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	if err := s.Cairns.DeleteUserCairn(r.Context(), middleware.GetUser(r).ID, hash); err != nil {
		web.WriteError(w, 500, "failed to remove cairn")
		return
	}
	web.WriteJSON(w, 200, map[string]string{"status": "removed"})
}
