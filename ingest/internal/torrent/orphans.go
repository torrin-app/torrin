package torrent

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/jobs"
)

// orphanGrace is how long a torrent must stay jobless before it is reaped. A
// torrent can be momentarily jobless without being abandoned -- admission
// churn, a transient error that recovers, or a user re-adding the same hash --
// so an immediate delete races those and makes a live download vanish. Hold it
// across a few reap passes first, matching how the stall recovery already gives
// active downloads hours before giving up.
const orphanGrace = 15 * time.Minute

func (r *Runner) ReapOrphans(ctx context.Context) {
	if r.qb.Login() != nil {
		return
	}
	torrents, err := r.qb.ListTorrents(r.category)
	if err != nil || len(torrents) == 0 {
		return
	}
	keep := r.activeHashes(ctx)
	live := map[string]bool{}
	now := time.Now()
	for i := range torrents {
		t := &torrents[i]
		h := strings.ToLower(t.Hash)
		if h == "" || keep[h] {
			continue
		}
		if _, busy := r.inflight.Load(t.Hash); busy {
			continue
		}
		// A torrent still pulling bytes is not an orphan to kill mid-transfer.
		if t.DlSpeed > 0 {
			r.orphanSince.Delete(h)
			continue
		}
		live[h] = true
		first, seen := r.orphanSince.LoadOrStore(h, now)
		if !seen || now.Sub(first.(time.Time)) < orphanGrace {
			continue
		}
		slog.Info("reaping orphan torrent", "hash", h, "name", t.Name, "state", t.State,
			"orphaned_for", now.Sub(first.(time.Time)).Round(time.Second).String())
		r.qb.Delete(t.Hash)
		r.orphanSince.Delete(h)
	}
	// Forget hashes that are no longer orphaned so a later re-orphan starts its
	// grace window fresh.
	r.orphanSince.Range(func(k, _ any) bool {
		if !live[k.(string)] {
			r.orphanSince.Delete(k)
		}
		return true
	})
}

func (r *Runner) activeHashes(ctx context.Context) map[string]bool {
	keep := map[string]bool{}
	for _, st := range []jobs.Status{jobs.StatusPending, jobs.StatusQueued, jobs.StatusDownloading, jobs.StatusProcessing, jobs.StatusPublishing, jobs.StatusSeeding} {
		list, _ := r.repo.ListByStatus(ctx, st)
		for _, j := range list {
			if !r.mine(j.Node) {
				continue
			}
			if j.InfoHash != "" {
				keep[strings.ToLower(j.InfoHash)] = true
			}
			if v2 := extractV2Hash(j.Magnet); v2 != "" {
				keep[strings.ToLower(v2)] = true
			}
		}
	}
	return keep
}
