package handlers

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/urlnorm"
)

func (s *Server) submitHoster(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		web.WriteError(w, 400, "url required")
		return
	}
	if !isHosterURL(req.URL) {
		web.WriteError(w, 400, "invalid url")
		return
	}
	s.submitHosterURL(w, r, req.URL, req.Password)
}

func (s *Server) submitHosterURL(w http.ResponseWriter, r *http.Request, url, password string) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	if s.blockedBySafety(w, r, user.ID, url) {
		return
	}
	if plan.ID == "free" || plan.ID == "starter" {
		web.WriteError(w, 403, "hoster links require Standard or higher")
		return
	}
	if s.hosterLimitReached(w, r, user.ID) {
		return
	}
	s.submitMagnet(w, r, hosterInfoHash(url), url, "", jobs.SourceHoster, false, password)
}

// hosterLimitReached enforces the per-user and fleet hoster caps. hdencode and
// scenerls grabs count here too since they resolve to the same hoster links.
func (s *Server) hosterLimitReached(w http.ResponseWriter, r *http.Request, userID string) bool {
	plan := middleware.GetPlan(r)
	if plan.HosterMonthlyBytes > 0 {
		if used, _ := s.Users.UserHosterBytes(r.Context(), userID); used >= plan.HosterMonthlyBytes {
			web.WriteError(w, 429, "monthly hoster limit reached, resets on the 1st")
			return true
		}
	}
	if plans.HosterFleetMonthlyBytes > 0 {
		if fleet, _ := s.Users.FleetHosterBytes(r.Context()); fleet >= plans.HosterFleetMonthlyBytes {
			web.WriteError(w, 429, "hoster links are temporarily at capacity, try again later")
			return true
		}
	}
	return false
}

func isHosterURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

func hosterInfoHash(url string) string {
	h := sha256.Sum256([]byte(urlnorm.Canonical(url)))
	return fmt.Sprintf("%x", h[:20])
}
