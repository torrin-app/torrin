package jobs

import (
	"context"

	"github.com/torrin-app/torrin/shared/failure"
)

// SweepStaleJobs clears jobs that get stuck in a non-terminal state and never
// resolve on their own: budget-gated downloads queued behind a monthly quota we
// do not auto-resume, and downloads that never got past ~0% and were never
// driven to a failure. Both otherwise pile up forever -- cluttering the user's
// list and the queue -- so expire them. Returns how many of each were cleared.
func (p *Postgres) SweepStaleJobs(ctx context.Context) (gated, zombies int64, err error) {
	ct, err := p.pool.Exec(ctx, `UPDATE jobs SET status='failed', error=$1, updated_at=now()
		WHERE status='queued' AND budget_gated=true AND created_at < now() - interval '7 days'`,
		failure.QuotaExpired.Msg)
	if err != nil {
		return 0, 0, err
	}
	gated = ct.RowsAffected()

	// A live download is stall-failed within hours, so one still at <1% after days
	// was never driven and will sit forever. Progress>0 downloads are left alone.
	ct, err = p.pool.Exec(ctx, `UPDATE jobs SET status='failed', error=$1, updated_at=now()
		WHERE status='downloading' AND seed=false AND progress < 1
		AND updated_at < now() - interval '2 days'`,
		failure.AddFailed.Msg)
	if err != nil {
		return gated, 0, err
	}
	zombies = ct.RowsAffected()
	return gated, zombies, nil
}

// Scheduler snapshots can be stale when another API replica promotes a job.
// Only mutate queued rows, and never write the snapshot's other fields back.
func (p *Postgres) SetQueuedPriority(ctx context.Context, id string, priority int) (bool, error) {
	ct, err := p.pool.Exec(ctx, `UPDATE jobs SET priority=$2, updated_at=now()
		WHERE id=$1 AND status='queued' AND priority<>$2`, id, priority)
	return ct.RowsAffected() > 0, err
}

func (p *Postgres) FailQueued(ctx context.Context, id, reason string) (bool, error) {
	ct, err := p.pool.Exec(ctx, `UPDATE jobs SET status='failed', error=$2, updated_at=now()
		WHERE id=$1 AND status='queued'`, id, reason)
	return ct.RowsAffected() > 0, err
}
