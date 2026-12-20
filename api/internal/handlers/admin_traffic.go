package handlers

import (
	"net/http"
	"os"

	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/providers"
)

func (s *Server) adminTraffic(w http.ResponseWriter, r *http.Request) {
	rdKey := os.Getenv("RD_API_KEY")
	if rdKey == "" {
		web.WriteError(w, 503, "realdebrid not configured")
		return
	}
	t, err := providers.RDTraffic(r.Context(), rdKey)
	if err != nil {
		web.WriteError(w, 502, "could not fetch traffic")
		return
	}
	web.WriteJSON(w, 200, t)
}
