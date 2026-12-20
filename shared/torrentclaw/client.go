package torrentclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/torrin-app/torrin/shared/availcache"
	"github.com/torrin-app/torrin/shared/useragent"
)

const (
	userAgent         = useragent.Default
	rateLimitCooldown = time.Minute
	authCooldown      = 15 * time.Minute // a suspended/invalid debrid key: stop hammering it
	maxBatch          = 200              // TorrentClaw rejects >200 infoHashes per call
)

var checkCacheURL = "https://torrentclaw.com/api/v1/debrid/check-cache"

type Client struct {
	apiKey     string
	httpClient *http.Client
	cache      *availcache.Cache
	mu         sync.Mutex
	cooldown   map[string]time.Time
}

func New(apiKey string) *Client {
	return &Client{
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 20 * time.Second},
		cooldown:   map[string]time.Time{},
	}
}

func (c *Client) SetCache(cache *availcache.Cache) { c.cache = cache }

func (c *Client) throttled(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.cooldown[key])
}

func (c *Client) backOff(key string, d time.Duration) {
	c.mu.Lock()
	c.cooldown[key] = time.Now().Add(d)
	c.mu.Unlock()
}

func (c *Client) CheckCache(ctx context.Context, provider, debridKey string, hashes []string) map[string]bool {
	if c.apiKey == "" || debridKey == "" || len(hashes) == 0 {
		return nil
	}
	if c.cache == nil {
		return c.query(ctx, provider, debridKey, hashes)
	}
	return c.cache.CheckCached(ctx, availcache.Prefix(provider, debridKey), hashes, func(ctx context.Context, miss []string) map[string]bool {
		return c.query(ctx, provider, debridKey, miss)
	})
}

func (c *Client) query(ctx context.Context, provider, debridKey string, hashes []string) map[string]bool {
	if len(hashes) > maxBatch {
		out := map[string]bool{}
		for i := 0; i < len(hashes); i += maxBatch {
			end := i + maxBatch
			if end > len(hashes) {
				end = len(hashes)
			}
			for h, v := range c.query(ctx, provider, debridKey, hashes[i:end]) {
				out[h] = v
			}
		}
		return out
	}
	key := availcache.Prefix(provider, debridKey)
	if c.throttled(key) {
		return nil
	}
	body, err := json.Marshal(map[string][]string{"infoHashes": hashes})
	if err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, checkCacheURL, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("X-Debrid-Provider", provider)
	req.Header.Set("X-Debrid-Key", debridKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	// Ask TorrentClaw to surface provider failures as specific 4xx (suspended/invalid
	// debrid key) instead of a generic 502, so we can back the right key off.
	req.Header.Set("X-TC-Client-Features", "provider-4xx")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		slog.Warn("torrentclaw: request failed", "provider", provider, "err", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			// bad/suspended debrid key -- stop retrying it for a while
			c.backOff(key, authCooldown)
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError:
			c.backOff(key, rateLimitCooldown)
		}
		slog.Warn("torrentclaw: non-200", "provider", provider, "status", resp.StatusCode)
		return nil
	}

	var data struct {
		Cached map[string]bool `json:"cached"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		slog.Warn("torrentclaw: decode failed", "provider", provider, "err", err)
		return nil
	}
	return data.Cached
}
