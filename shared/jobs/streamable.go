package jobs

import "context"

// StreamableVerdicts returns the cached streamable verdict for each known
// release key. Unknown keys are absent from the map. Shared across every ingest
// node and persistent across restarts, so a release is probed once ever.
func (p *Postgres) StreamableVerdicts(ctx context.Context, keys []string) map[string]bool {
	out := map[string]bool{}
	if len(keys) == 0 {
		return out
	}
	rows, err := p.pool.Query(ctx, `SELECT release_key, streamable FROM usenet_streamable WHERE release_key = ANY($1)`, keys)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var v bool
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

func (p *Postgres) SetStreamable(ctx context.Context, key string, streamable bool, reason string) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO usenet_streamable (release_key, streamable, reason, checked_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (release_key) DO UPDATE SET streamable = EXCLUDED.streamable, reason = EXCLUDED.reason, checked_at = now()`,
		key, streamable, reason)
	return err
}
