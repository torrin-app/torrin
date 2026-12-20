// Package backfill fingerprints already-cached releases so the duplicate-video
// measurement covers the existing cache, not just new ingests. It reads each
// blob through the stream service (decrypt + range) and samples a few video
// slices, so a whole release costs ~tens of MB, not a full read.
package backfill

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/torrin-app/torrin/shared/blob"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/mediainfo"
)

type Store interface {
	UnhashedCachedBlobs(ctx context.Context, limit int) ([]jobs.BackfillBlob, error)
	AddTrackHash(ctx context.Context, infoHash string, idx int, name string, bytes int64, videoHash string, audioHashes []string) error
}

type Signer interface {
	SignURL(path string, expiry time.Duration) string
}

type Runner struct {
	store  Store
	signer Signer
	conc   int
}

func New(store Store, signer Signer, conc int) *Runner {
	if conc < 1 {
		conc = 8
	}
	return &Runner{store: store, signer: signer, conc: conc}
}

func (r *Runner) Run(ctx context.Context) {
	slog.Info("trackhash backfill: starting", "conc", r.conc)
	sem := make(chan struct{}, r.conc)
	var done int
	for ctx.Err() == nil {
		batch, err := r.store.UnhashedCachedBlobs(ctx, 200)
		if err != nil {
			slog.Warn("trackhash backfill: enumerate failed", "err", err)
			return
		}
		if len(batch) == 0 {
			slog.Info("trackhash backfill: complete", "fingerprinted", done)
			return
		}
		var wg sync.WaitGroup
		for _, b := range batch {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(b jobs.BackfillBlob) {
				defer wg.Done()
				defer func() { <-sem }()
				r.one(ctx, b)
			}(b)
		}
		wg.Wait()
		done += len(batch)
		slog.Info("trackhash backfill: progress", "processed", done)
	}
}

// one fingerprints a single cached blob. It always writes a row (an empty
// fingerprint for non-video or unreadable blobs) so the release is not
// re-enumerated on the next pass.
func (r *Runner) one(ctx context.Context, b jobs.BackfillBlob) {
	url := r.signer.SignURL(blob.StorageKey(b.ContentKey), 6*time.Hour) + "&ih=" + b.InfoHash
	if b.Encrypted {
		url += "&enc=1"
	}
	fp := ""
	pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	info, err := mediainfo.Probe(pctx, url)
	cancel()
	if err == nil && mediainfo.Playable(info) {
		fctx, c2 := context.WithTimeout(ctx, 5*time.Minute)
		fp, _ = mediainfo.VideoFingerprint(fctx, url, info.DurationSec)
		c2()
	}
	if err := r.store.AddTrackHash(context.WithoutCancel(ctx), b.InfoHash, b.FileIndex, "", b.Size, fp, nil); err != nil {
		slog.Warn("trackhash backfill: store failed", "ih", b.InfoHash, "idx", b.FileIndex, "err", err)
	}
}
