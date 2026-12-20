package jobs

import "context"

type Blob struct {
	ContentKey string
	Size       int64
	Encrypted  bool
}

func (p *Postgres) LookupBlob(ctx context.Context, contentKey string) (*Blob, error) {
	b := &Blob{ContentKey: contentKey}
	err := p.pool.QueryRow(ctx,
		`SELECT size, encrypted FROM blobs WHERE content_key=$1`, contentKey).Scan(&b.Size, &b.Encrypted)
	if err != nil {
		return nil, err
	}
	return b, nil
}

type BackfillBlob struct {
	InfoHash   string
	FileIndex  int
	ContentKey string
	Size       int64
	Encrypted  bool
}

func (p *Postgres) UnhashedCachedBlobs(ctx context.Context, limit int) ([]BackfillBlob, error) {
	rows, err := p.pool.Query(ctx,
		`SELECT br.info_hash, br.file_index, br.content_key, b.size, b.encrypted
		 FROM blob_refs br JOIN blobs b ON b.content_key = br.content_key
		 WHERE NOT EXISTS (SELECT 1 FROM release_track_hashes t
		   WHERE t.info_hash = br.info_hash AND t.file_index = br.file_index)
		 LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BackfillBlob
	for rows.Next() {
		var b BackfillBlob
		if err := rows.Scan(&b.InfoHash, &b.FileIndex, &b.ContentKey, &b.Size, &b.Encrypted); err == nil {
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

func (p *Postgres) AddTrackHash(ctx context.Context, infoHash string, idx int, name string, bytes int64, videoHash string, audioHashes []string) error {
	if audioHashes == nil {
		audioHashes = []string{}
	}
	_, err := p.pool.Exec(ctx,
		`INSERT INTO release_track_hashes (info_hash, file_index, file_name, bytes, video_hash, audio_hashes)
		 VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT (info_hash, file_index) DO UPDATE SET
		   file_name=EXCLUDED.file_name, bytes=EXCLUDED.bytes,
		   video_hash=EXCLUDED.video_hash, audio_hashes=EXCLUDED.audio_hashes`,
		infoHash, idx, name, bytes, videoHash, audioHashes)
	return err
}

// RedundantDupes returns info_hashes whose video is cached more than once, minus
// one keeper per video (the largest copy, ties broken by info_hash). Deleting the
// returned set leaves exactly one copy of every video.
func (p *Postgres) RedundantDupes(ctx context.Context) (map[string]struct{}, error) {
	rows, err := p.pool.Query(ctx,
		`WITH cached AS (
			SELECT r.info_hash, th.video_hash, th.bytes
			FROM blob_refs r
			JOIN release_track_hashes th ON th.info_hash=r.info_hash AND th.file_index=r.file_index
			WHERE length(th.video_hash) > 0
		)
		SELECT DISTINCT c.info_hash FROM cached c
		WHERE EXISTS (
			SELECT 1 FROM cached o WHERE o.video_hash=c.video_hash
			  AND (o.bytes > c.bytes OR (o.bytes = c.bytes AND o.info_hash < c.info_hash))
		)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var ih string
		if rows.Scan(&ih) == nil {
			out[ih] = struct{}{}
		}
	}
	return out, rows.Err()
}

func (p *Postgres) AddBlobRef(ctx context.Context, infoHash string, idx int, contentKey string, size int64, encrypted bool) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx,
		`INSERT INTO blobs (content_key, size, encrypted) VALUES ($1,$2,$3) ON CONFLICT (content_key) DO NOTHING`,
		contentKey, size, encrypted); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO blob_refs (info_hash, file_index, content_key) VALUES ($1,$2,$3)
		 ON CONFLICT (info_hash, file_index) DO UPDATE SET content_key=EXCLUDED.content_key`,
		infoHash, idx, contentKey); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) DropBlobRefs(ctx context.Context, infoHash string) ([]string, error) {
	rows, err := p.pool.Query(ctx,
		`WITH removed AS (
			DELETE FROM blob_refs WHERE info_hash=$1 RETURNING content_key
		)
		SELECT DISTINCT r.content_key FROM removed r
		WHERE NOT EXISTS (SELECT 1 FROM blob_refs b WHERE b.content_key=r.content_key)`,
		infoHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var orphaned []string
	for rows.Next() {
		var ck string
		if rows.Scan(&ck) == nil {
			orphaned = append(orphaned, ck)
		}
	}
	return orphaned, rows.Err()
}

func (p *Postgres) DropDanglingRefs(ctx context.Context) (int64, error) {
	tag, err := p.pool.Exec(ctx,
		`DELETE FROM blob_refs r WHERE NOT EXISTS (SELECT 1 FROM jobs j WHERE j.info_hash = r.info_hash)`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (p *Postgres) DeleteBlob(ctx context.Context, contentKey string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM blobs WHERE content_key=$1`, contentKey)
	return err
}

func (p *Postgres) ReferencedKeys(ctx context.Context) (map[string]struct{}, error) {
	rows, err := p.pool.Query(ctx, `SELECT DISTINCT content_key FROM blob_refs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var ck string
		if rows.Scan(&ck) == nil {
			out[ck] = struct{}{}
		}
	}
	return out, rows.Err()
}

func (p *Postgres) OrphanedBlobs(ctx context.Context, limit int) ([]Blob, error) {
	rows, err := p.pool.Query(ctx,
		`SELECT content_key, size FROM blobs b
		 WHERE NOT EXISTS (SELECT 1 FROM blob_refs r WHERE r.content_key = b.content_key)
		 LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Blob
	for rows.Next() {
		var b Blob
		if err := rows.Scan(&b.ContentKey, &b.Size); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
