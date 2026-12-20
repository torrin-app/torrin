package server

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/video"
)

const (
	warmSeconds   = 15
	warmHeadMin   = 16 << 20
	warmHeadMax   = 256 << 20
	warmTailBytes = 8 << 20
)

func (s *Server) SetWarmSecret(secret string) { s.warmSecret = secret }

func warmSecretEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// handleWarm pre-pulls the start (and, for mp4, the tail where the moov index
// can live) of a release's main video into the local cache, so the first play
// serves from disk instead of a cold cross-node fetch. Fire-and-forget: it
// answers immediately and warms in the background, so publish never waits.
func (s *Server) handleWarm(w http.ResponseWriter, r *http.Request) {
	if s.warmSecret == "" || !warmSecretEqual(r.Header.Get("X-Internal-Secret"), s.warmSecret) {
		httpError(w, 403, "forbidden")
		return
	}
	ih := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ih")))
	if len(ih) != 40 {
		httpError(w, 400, "bad infohash")
		return
	}
	go s.warm(context.WithoutCancel(r.Context()), ih)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) warm(ctx context.Context, ih string) {
	node := s.nodeFor(ctx, ih)
	data, err := s.store.GetBytesNode(ctx, node, manifest.Path(ih))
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
	key := manifest.ResolveKey(ih, best, f.Key, f.Name)
	head := warmHeadLen(f)
	s.warmRange(ctx, node, key, 0, head-1)
	if isMP4(f.Name) && f.Size > warmTailBytes {
		s.warmRange(ctx, node, key, f.Size-warmTailBytes, f.Size-1)
	}
	slog.Info("stream warm", "ih", ih, "node", node, "head_mb", head>>20)
}

// warmHeadLen sizes the head to roughly warmSeconds of playback from the
// file's bitrate, so a high-bitrate remux warms more than a light 1080p, then
// clamps to a sane floor/ceiling and the file size.
func warmHeadLen(f jobs.File) int64 {
	h := int64(warmHeadMin)
	if f.MediaInfo != nil && f.MediaInfo.Bitrate > 0 {
		h = f.MediaInfo.Bitrate / 8 * warmSeconds
	}
	if h < warmHeadMin {
		h = warmHeadMin
	}
	if h > warmHeadMax {
		h = warmHeadMax
	}
	if f.Size > 0 && h > f.Size {
		h = f.Size
	}
	return h
}

func (s *Server) warmRange(ctx context.Context, node, key string, start, end int64) {
	obj, err := s.store.GetNode(ctx, node, key, fmt.Sprintf("bytes=%d-%d", start, end))
	if err != nil {
		return
	}
	defer obj.Body.Close()
	io.Copy(io.Discard, obj.Body)
}

func isMP4(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, ".mp4") || strings.HasSuffix(l, ".m4v") || strings.HasSuffix(l, ".mov")
}
