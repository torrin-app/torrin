package handlers

import (
	"context"
	"net/http"
)

func (s *Server) recordView(w http.ResponseWriter, r *http.Request) {
	if hash := r.PathValue("hash"); hash != "" {
		newViewer, _ := s.Jobs.RecordView(r.Context(), hash, "stream")
		if newViewer && s.CDNWarmBase != "" && s.JobsPG != nil {
			go s.maybeWarmPopular(context.WithoutCancel(r.Context()), hash)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// maybeWarmPopular fires a CDN edge warm the moment a release crosses the popular
// threshold (exact match so it warms once, not on every later view).
func (s *Server) maybeWarmPopular(ctx context.Context, hash string) {
	if n, err := s.JobsPG.AccessCount(ctx, hash); err == nil && n == cdnWarmPopular {
		s.warmCDNChunk(ctx, hash)
	}
}
