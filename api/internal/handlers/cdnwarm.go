package handlers

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/video"
)

const (
	cdnWarmPopular = 10
	cdnWarmExpiry  = 6 * time.Hour
)

var cdnWarmClient = &http.Client{Timeout: 15 * time.Second}

// warmCDNChunk primes the edge R2 cache with the first chunk of a release's main
// video once it crosses into popular, so the first viewer served through the CDN
// worker gets an instant start instead of a cold origin pull. Best-effort: a miss
// just means that first play pays the one-chunk cold fetch the worker does anyway.
func (s *Server) warmCDNChunk(ctx context.Context, infoHash string) {
	if s.CDNWarmBase == "" || s.CDNChunkBytes <= 0 {
		return
	}
	node := s.Jobs.NodeForInfoHash(ctx, infoHash)
	data, err := s.storeForNode(node).GetBytes(ctx, manifest.Path(infoHash))
	if err != nil || len(data) == 0 {
		return
	}
	_, _, files := manifest.Meta(data)
	best, bestSize := -1, int64(-1)
	for i, f := range files {
		if video.IsVideo(f.Name) && f.Size > bestSize {
			best, bestSize = i, f.Size
		}
	}
	if best < 0 {
		return
	}
	f := files[best]
	cdnURL, ok := s.signedCDNURL(manifest.ResolveKey(infoHash, best, f.Key, f.Name))
	if !ok {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdnURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", s.CDNChunkBytes-1))
	resp, err := cdnWarmClient.Do(req)
	if err != nil {
		slog.Warn("cdn warm failed", "ih", infoHash, "err", err)
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

// signedCDNURL signs the path with the storage key (the one the stream origin
// verifies) and swaps the host for the CDN base, so the worker's pull from origin
// carries a valid signature.
func (s *Server) signedCDNURL(key string) (string, bool) {
	u, err := url.Parse(s.Store.SignURLNode("", key, cdnWarmExpiry))
	if err != nil {
		return "", false
	}
	return strings.TrimRight(s.CDNWarmBase, "/") + u.EscapedPath() + "?" + u.RawQuery, true
}
