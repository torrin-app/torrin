package publish

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

// SetWarm points the publisher at stream nodes to nudge for edge head-prewarm
// on publish, so the first play of fresh content serves from a warm cache.
func (p *Publisher) SetWarm(urls []string, secret string) {
	p.warmURLs = urls
	p.warmSecret = secret
	p.warmHTTP = &http.Client{Timeout: 10 * time.Second}
}

// warmEdge asks each stream node to pre-pull the release head into its cache.
// Best-effort: the stream warms in the background, so a slow or down node never
// holds up publish, and a miss just means the first play pays the cold pull.
func (p *Publisher) warmEdge(ctx context.Context, infoHash string) {
	if len(p.warmURLs) == 0 || p.warmHTTP == nil {
		return
	}
	for _, u := range p.warmURLs {
		go func(u string) {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(rctx, http.MethodPost, u+"/internal/warm?ih="+infoHash, nil)
			if err != nil {
				return
			}
			req.Header.Set("X-Internal-Secret", p.warmSecret)
			resp, err := p.warmHTTP.Do(req)
			if err != nil {
				slog.Warn("publish: edge warm nudge failed", "url", u, "err", err)
				return
			}
			resp.Body.Close()
		}(u)
	}
}
