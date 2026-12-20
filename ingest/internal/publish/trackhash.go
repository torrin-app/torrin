package publish

import (
	"context"
	"log/slog"
	"time"

	"github.com/torrin-app/torrin/shared/mediainfo"
)

// recordTrackHash computes and persists a sampled video fingerprint so we can
// measure how much duplicate video sits across releases. Best-effort: it only
// reads a few short slices (cheap), runs behind TRACK_HASH_ENABLED, and never
// fails a publish.
func (p *Publisher) recordTrackHash(ctx context.Context, infoHash string, idx int, f File, durationSec float64) {
	hctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	fp, err := mediainfo.VideoFingerprint(hctx, f.Path, durationSec)
	if err != nil || fp == "" {
		slog.Warn("publish: fingerprint skipped", "file", f.Name, "err", err)
		return
	}
	if err := p.blobs.AddTrackHash(context.WithoutCancel(ctx), infoHash, idx, f.Name, f.Size, fp, nil); err != nil {
		slog.Warn("publish: store fingerprint failed", "file", f.Name, "err", err)
	}
}
