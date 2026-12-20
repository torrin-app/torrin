package handlers

import (
	"net/http"
	"strconv"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/jobs"
)

// jobDownload mints a direct-download link for a single file. The link lives 7
// days and is kept alive by activity (see signDownload), so slow or resumed
// downloads don't break on expiry the way the shared 24h stream link could.
func (s *Server) jobDownload(w http.ResponseWriter, r *http.Request) {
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
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil || idx < 0 || idx >= len(job.Files) {
		web.WriteError(w, 404, "file not found")
		return
	}
	token, err := randToken()
	if err != nil {
		web.WriteError(w, 500, "could not create download link")
		return
	}
	http.Redirect(w, r, s.signDownload(job, idx, token, r), http.StatusTemporaryRedirect)
}
