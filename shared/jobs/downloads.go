package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// TouchDownloadLink records activity for a direct-download token and reports
// whether the link is still valid. The first touch creates the row; later
// touches refresh last_seen only while the link is still live, so a link that
// has gone idle past idle (or is older than maxAge) can never be revived.
func (p *Postgres) TouchDownloadLink(ctx context.Context, token string, idle, maxAge time.Duration) (bool, error) {
	var out string
	err := p.pool.QueryRow(ctx, `
		INSERT INTO download_links (token) VALUES ($1)
		ON CONFLICT (token) DO UPDATE SET last_seen = now()
		WHERE download_links.last_seen > now() - make_interval(secs => $2)
		  AND download_links.created_at > now() - make_interval(secs => $3)
		RETURNING token`,
		token, idle.Seconds(), maxAge.Seconds()).Scan(&out)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// DeleteExpiredDownloadLinks drops tokens older than maxAge so the table can't
// grow without bound; safe to run on a schedule.
func (p *Postgres) DeleteExpiredDownloadLinks(ctx context.Context, maxAge time.Duration) error {
	_, err := p.pool.Exec(ctx,
		`DELETE FROM download_links WHERE created_at < now() - make_interval(secs => $1)`,
		maxAge.Seconds())
	return err
}
