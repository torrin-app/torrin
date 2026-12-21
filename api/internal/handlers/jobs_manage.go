package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/events"
	"github.com/torrin-app/torrin/shared/georoute"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
)

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	job, err := s.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || job == nil || job.UserID != user.ID {
		web.WriteError(w, 404, "job not found")
		return
	}
	if !job.Status.Active() || job.Status == jobs.StatusSeeding {
		job.StreamURLs = s.signStreams(job, r)
	}
	s.applyUsenetStreamLink(r.Context(), user, job)
	s.attachFailedProviders(r.Context(), user.ID, []*jobs.Job{job})
	web.WriteJSON(w, 200, job)
}

func (s *Server) jobZip(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	job, err := s.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || job == nil || job.UserID != user.ID {
		web.WriteError(w, 404, "job not found")
		return
	}
	if job.Status != jobs.StatusComplete && job.Status != jobs.StatusSeeding {
		web.WriteError(w, 409, "job not complete")
		return
	}
	http.Redirect(w, r, georoute.URL(r, s.Store.SignURLNodeUser(job.Node, manifest.ZipKey(job.InfoHash), user.ID, 24*time.Hour)), http.StatusTemporaryRedirect)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	q := r.URL.Query()
	limit := 50
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		limit = n
	}
	if limit > 200 {
		limit = 200
	}
	var list []*jobs.Job
	if bs := q.Get("before"); bs != "" {
		before, err := time.Parse(time.RFC3339Nano, bs)
		if err != nil {
			web.WriteError(w, 400, "invalid before cursor")
			return
		}
		list, _ = s.Jobs.ListByUserBefore(r.Context(), user.ID, before, q.Get("before_id"), limit)
	} else {
		list, _ = s.Jobs.ListByUser(r.Context(), user.ID, limit)
	}
	for _, j := range list {
		if (!j.Status.Active() || j.Status == jobs.StatusSeeding) && len(j.Files) > 0 {
			j.StreamURLs = s.signStreams(j, r)
		}
		s.applyUsenetStreamLink(r.Context(), user, j)
	}
	s.attachFailedProviders(r.Context(), user.ID, list)
	web.WriteJSON(w, 200, list)
}

func (s *Server) retryJob(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	job, err := s.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || job == nil || job.UserID != user.ID {
		web.WriteError(w, 404, "job not found")
		return
	}
	if job.Status != jobs.StatusFailed && job.Status != jobs.StatusEvicted {
		web.WriteError(w, 409, "only failed or evicted jobs can be retried")
		return
	}
	s.requeue(w, r, job, user.ID, plan)
}

func (s *Server) recheckJob(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	job, err := s.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || job == nil || job.UserID != user.ID {
		web.WriteError(w, 404, "job not found")
		return
	}
	if job.Status != jobs.StatusComplete {
		web.WriteError(w, 409, "only completed downloads can be rechecked")
		return
	}
	if job.Source != jobs.SourceTorrent && job.Source != jobs.SourceUsenet {
		web.WriteError(w, 400, "recheck is only available for torrent and usenet downloads")
		return
	}
	s.requeue(w, r, job, user.ID, plan)
}

func (s *Server) requeue(w http.ResponseWriter, r *http.Request, job *jobs.Job, userID string, plan plans.Plan) {
	disposition, updated, err := s.Slots.Readmit(r.Context(), job.ID, plan)
	if err != nil {
		writeQueueError(w, err, s.Slots.MaxQueued())
		return
	}
	if disposition == jobs.AdmissionAdmitted {
		s.assign(updated)
	}
	web.WriteJSON(w, admissionStatus(disposition), updated)
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	job, err := s.Jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil || job == nil || job.UserID != user.ID {
		web.WriteError(w, 404, "job not found")
		return
	}

	if job.Seed && job.Status == jobs.StatusSeeding {
		web.WriteError(w, 409, "seeding until it meets its ratio/time target, this frees automatically")
		return
	}

	if job.Status == jobs.StatusComplete {
		if sibs, _ := s.Jobs.ListByInfoHash(r.Context(), job.InfoHash); len(sibs) <= 1 {
			job.UserID = "system"
			if err := s.Jobs.Update(r.Context(), job); err != nil {
				web.WriteError(w, 500, "could not delete this download")
				return
			}
			web.WriteJSON(w, 200, map[string]string{"status": "deleted"})
			return
		}
	}

	s.Jobs.Delete(r.Context(), job.ID)
	if job.InputKey != "" {
		s.Store.Delete(r.Context(), job.InputKey)
	}
	if job.Status.Active() && job.Status != jobs.StatusQueued {
		s.Bus.Publish(events.JobDeleted, events.Deleted{JobID: job.ID, InfoHash: job.InfoHash, Source: string(job.Source), Node: job.Node, UserID: job.UserID})
	}
	s.Slots.Wake()
	if job.Source == jobs.SourceUsenet && s.Users != nil {
		s.Users.TombstoneUsenet(r.Context(), user.ID, job.InfoHash, time.Now().Add(usenetDeleteTombstone))
		if sibs, _ := s.Jobs.ListByInfoHash(r.Context(), job.InfoHash); len(sibs) == 0 {
			s.Users.ClearJobNZB(r.Context(), job.InfoHash)
		}
	}
	// Normal in-flight torrents are cancelled by the ingest subscriber so it
	// can meter partial bytes before removing qBittorrent state. Seed downloads
	// may use a separate engine and still need direct cleanup here.
	if job.Seed && job.Status.Active() && job.Status != jobs.StatusQueued && job.Source == jobs.SourceTorrent && s.QbitSeed != nil {
		if sibs, _ := s.Jobs.ListByInfoHash(r.Context(), job.InfoHash); len(sibs) == 0 {
			if s.QbitSeed.Login() == nil {
				s.QbitSeed.Delete(job.InfoHash)
			}
		}
	}
	web.WriteJSON(w, 200, map[string]string{"status": "deleted"})
}
