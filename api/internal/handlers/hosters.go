package handlers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/providers"
)

var (
	hostersMu     sync.Mutex
	hostersCache  []providers.Host
	hostersExpiry time.Time
)

func (s *Server) hosterList(ctx context.Context) ([]providers.Host, error) {
	hostersMu.Lock()
	cache, exp := hostersCache, hostersExpiry
	hostersMu.Unlock()
	if cache != nil && time.Now().Before(exp) {
		return cache, nil
	}

	var list []providers.Host
	var err error
	rdKey := os.Getenv("RD_API_KEY")
	if rdKey != "" {
		list, err = providers.FetchHostsRD(ctx, rdKey)
	}
	if rdKey == "" || err != nil {
		list, err = providers.FetchHosts(ctx)
	}
	if err != nil {
		return cache, err
	}

	hostersMu.Lock()
	hostersCache, hostersExpiry = list, time.Now().Add(5*time.Minute)
	hostersMu.Unlock()
	return list, nil
}

func (s *Server) hosters(w http.ResponseWriter, r *http.Request) {
	list, _ := s.hosterList(r.Context())
	if list == nil {
		web.WriteError(w, 502, "could not reach hoster list")
		return
	}
	web.WriteJSON(w, 200, list)
}

// knownHosterDomain reports whether a URL host belongs to a supported, online
// hoster, so a pasted hoster link routes to the hoster chain instead of yt-dlp.
// Matches on the registrable brand (eTLD+1's label) so ccTLD aliases line up,
// e.g. a mega.nz link against RD's listed mega.co.nz domain.
func (s *Server) knownHosterDomain(ctx context.Context, host string) bool {
	hb := hostBrand(host)
	if hb == "" {
		return false
	}
	list, _ := s.hosterList(ctx)
	for _, h := range list {
		if h.Up != nil && !*h.Up {
			continue
		}
		for _, d := range h.Domains {
			if d != "" && hostBrand(d) == hb {
				return true
			}
		}
	}
	return false
}

func hostBrand(host string) string {
	host = strings.ToLower(strings.TrimPrefix(host, "www."))
	if host == "" {
		return ""
	}
	e, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || e == "" {
		return host
	}
	return strings.SplitN(e, ".", 2)[0]
}
