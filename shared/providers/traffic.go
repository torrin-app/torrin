package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// RDTrafficEntry is one host's current debrid allowance from RealDebrid.
type RDTrafficEntry struct {
	Host  string `json:"host"`
	Left  int64  `json:"left"`
	Limit int64  `json:"limit"`
	Used  int64  `json:"used"`
	Type  string `json:"type"`  // "gigabytes" or "links"
	Reset string `json:"reset"` // "daily" / "weekly" / "monthly"
}

var (
	rdTrafficMu   sync.Mutex
	rdTrafficData []RDTrafficEntry
	rdTrafficAt   time.Time
)

const rdTrafficTTL = 2 * time.Minute

// RDTraffic returns RealDebrid's per-host usage/limits, cached briefly so the
// smart-routing check + admin view don't hammer the API.
func RDTraffic(ctx context.Context, rdKey string) ([]RDTrafficEntry, error) {
	rdTrafficMu.Lock()
	if rdTrafficData != nil && time.Since(rdTrafficAt) < rdTrafficTTL {
		d := rdTrafficData
		rdTrafficMu.Unlock()
		return d, nil
	}
	rdTrafficMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rdBase+"/traffic", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+rdKey)
	resp, err := ipv4Client(15 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var m map[string]struct {
		Left  int64  `json:"left"`
		Bytes int64  `json:"bytes"`
		Limit int64  `json:"limit"`
		Type  string `json:"type"`
		Reset string `json:"reset"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	out := make([]RDTrafficEntry, 0, len(m))
	for host, v := range m {
		out = append(out, RDTrafficEntry{Host: host, Left: v.Left, Limit: v.Limit, Used: v.Bytes, Type: v.Type, Reset: v.Reset})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })

	rdTrafficMu.Lock()
	rdTrafficData, rdTrafficAt = out, time.Now()
	rdTrafficMu.Unlock()
	return out, nil
}

// RDHostCapped reports whether RealDebrid's daily allowance for the link's host
// is exhausted, so smart routing can skip RD and go straight to the next provider
// instead of burning an unlock call that would fail. Fails open (false) on error.
func RDHostCapped(ctx context.Context, rdKey, link string) bool {
	t, err := RDTraffic(ctx, rdKey)
	if err != nil {
		return false
	}
	host := strings.ToLower(link)
	for _, e := range t {
		if e.Host == "" || e.Limit <= 0 {
			continue
		}
		if e.Left <= 0 && strings.Contains(host, e.Host) {
			return true
		}
	}
	return false
}
