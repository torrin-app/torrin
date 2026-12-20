package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/magnet"
	"github.com/torrin-app/torrin/shared/plans"
)

func canTorrentStream(plan plans.Plan, user *auth.User) bool {
	return plan.ID != "free" && plan.ID != "starter" && user.Recurrence != "days"
}

func (s *Server) registerTorrentStreamRoutes(mux *http.ServeMux, authMW func(http.Handler) http.Handler) {
	mux.Handle("POST /api/torrentstream/resolve", authMW(http.HandlerFunc(s.torrentStreamResolve)))
}

type tsFile struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	URL   string `json:"url"`
}

func (s *Server) torrentStreamResolve(w http.ResponseWriter, r *http.Request) {
	if s.TorrentStreamURL == "" || s.TorrentStreamPublic == "" {
		web.WriteError(w, 503, "torrent streaming is not available right now")
		return
	}
	user := middleware.GetUser(r)
	if !canTorrentStream(middleware.GetPlan(r), user) {
		web.WriteError(w, 403, "torrent streaming is available on standard and pro plans")
		return
	}
	var req struct {
		Magnet string `json:"magnet"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		web.WriteError(w, 400, "invalid request body")
		return
	}
	ih := magnet.Hash(req.Magnet)
	if len(ih) != 40 {
		web.WriteError(w, 400, "invalid magnet link")
		return
	}
	trQ := tsTrackerQuery(req.Magnet)

	exp := time.Now().Add(24 * time.Hour).Unix()
	metaURL := fmt.Sprintf("%s/meta/%s?expires=%d&u=%s&sig=%s%s",
		strings.TrimRight(s.TorrentStreamURL, "/"), ih, exp, user.ID,
		s.signTS("meta/"+ih, exp, user.ID), trQ)

	// The engine answers within ~3s: 200 with files when metadata is ready, or
	// 202 while it's still fetching. We relay "resolving" so the web polls (with
	// a spinner) instead of blocking or erroring.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	hreq, _ := http.NewRequestWithContext(ctx, http.MethodGet, metaURL, nil)
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		web.WriteJSON(w, 200, map[string]any{"info_hash": ih, "resolving": true})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		web.WriteJSON(w, 200, map[string]any{"info_hash": ih, "resolving": true})
		return
	}
	if resp.StatusCode != http.StatusOK {
		web.WriteError(w, 502, "could not resolve torrent")
		return
	}
	var meta struct {
		Files []tsFile `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		web.WriteError(w, 502, "could not resolve torrent")
		return
	}
	if len(meta.Files) == 0 {
		web.WriteError(w, 404, "no playable video files in this torrent")
		return
	}

	pub := strings.TrimRight(s.tsPublicBase(r), "/")
	for i := range meta.Files {
		f := &meta.Files[i]
		f.URL = fmt.Sprintf("%s/t/%s/%d?expires=%d&u=%s&sig=%s%s",
			pub, ih, f.Index, exp, user.ID, s.signTS(fmt.Sprintf("%s/%d", ih, f.Index), exp, user.ID), trQ)
	}
	web.WriteJSON(w, 200, map[string]any{"info_hash": ih, "files": meta.Files})
}

var tsCountryRegion = buildTSRegions()

func buildTSRegions() map[string]string {
	groups := map[string]string{
		"za":      "ZA NG KE EG GH MA DZ TN ET UG TZ ZW ZM AO MZ CM CI SN ML BF NE RW BW NA MU MG",
		"in":      "IN PK BD LK NP BT MV CN JP KR TW HK ID MY SG TH VN PH KH LA MM AU NZ AE SA QA KW BH OM JO IL IQ IR AF KZ UZ",
		"america": "US CA MX BR AR CO CL PE VE EC BO PY UY GT CR PA DO CU HN NI SV JM TT",
	}
	m := map[string]string{}
	for region, list := range groups {
		for _, c := range strings.Fields(list) {
			m[c] = region
		}
	}
	return m
}

// tsPublicBase routes the playback host to the viewer's nearest relay (by CF
// country), falling back to the configured EU base. Relays proxy /ts to the
// engine, so only the host changes; the signature covers the path, not the host.
func (s *Server) tsPublicBase(r *http.Request) string {
	base := s.TorrentStreamPublic
	if reg := tsCountryRegion[strings.ToUpper(r.Header.Get("CF-IPCountry"))]; reg != "" {
		base = strings.Replace(base, "beam-eu.", "beam-"+reg+".", 1)
	}
	return base
}

// tsTrackerQuery pulls the magnet's trackers into a "&tr=...&tr=..." suffix so
// the engine can discover peers via the release's own trackers (faster than the
// built-in set alone). Trackers aren't signed — they only add peer sources, not
// change which infohash plays. Capped so URLs stay sane.
func tsTrackerQuery(mag string) string {
	i := strings.Index(mag, "?")
	if i < 0 {
		return ""
	}
	q, err := url.ParseQuery(mag[i+1:])
	if err != nil {
		return ""
	}
	trs := q["tr"]
	if len(trs) > 8 {
		trs = trs[:8]
	}
	var b strings.Builder
	for _, t := range trs {
		if t != "" {
			b.WriteString("&tr=")
			b.WriteString(url.QueryEscape(t))
		}
	}
	return b.String()
}

func (s *Server) signTS(path string, exp int64, user string) string {
	msg := fmt.Sprintf("%s:%d", path, exp)
	if user != "" {
		msg = fmt.Sprintf("%s:%d:%s", path, exp, user)
	}
	m := hmac.New(sha256.New, []byte(s.TorrentStreamKey))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}
