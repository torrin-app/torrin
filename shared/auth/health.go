package auth

import (
	"context"
	"time"
)

func (s *Store) SetHealth(ctx context.Context, infoHash, verdict string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO usenet_health (info_hash, verdict, checked_at) VALUES ($1,$2,now())
		ON CONFLICT (info_hash) DO UPDATE SET verdict=$2, checked_at=now()`, infoHash, verdict)
	return err
}

func (s *Store) GetHealth(ctx context.Context, infoHash string) (string, bool) {
	var v string
	err := s.pool.QueryRow(ctx, `SELECT verdict FROM usenet_health WHERE info_hash=$1`, infoHash).Scan(&v)
	return v, err == nil
}

// CensusCandidates returns usenet-streamed releases (cairn archives + stored job
// NZBs) not health-checked since before, oldest first, so the background census
// re-verifies them for article rot.
func (s *Store) CensusCandidates(ctx context.Context, before time.Time, limit int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.info_hash FROM (
			SELECT info_hash FROM cairn_archives
			UNION
			SELECT info_hash FROM job_nzbs
		) r
		LEFT JOIN usenet_health h ON h.info_hash = r.info_hash
		WHERE h.checked_at IS NULL OR h.checked_at < $1
		ORDER BY h.checked_at ASC NULLS FIRST
		LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err == nil {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}
