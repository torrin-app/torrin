package auth

import (
	"context"
	"encoding/json"
	"time"

	"github.com/torrin-app/torrin/shared/video"
)

type CairnFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type CairnItem struct {
	InfoHash  string      `json:"info_hash"`
	Name      string      `json:"name"`
	Size      int64       `json:"size"`
	CreatedAt time.Time   `json:"created_at"`
	Archived  bool        `json:"archived"`
	Files     []CairnFile `json:"files,omitempty"`
}

func (s *Store) SetCairnArchive(ctx context.Context, infoHash, nzbKey, name string, size int64, nzb []byte, files []CairnFile) error {
	fj, _ := json.Marshal(files)
	_, err := s.pool.Exec(ctx,
		`INSERT INTO cairn_archives (info_hash, nzb_key, name, size, nzb, files) VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT (info_hash) DO UPDATE SET nzb_key = $2, name = $3, size = $4, nzb = $5, files = $6`,
		infoHash, nzbKey, name, size, nzb, fj)
	return err
}

func (s *Store) SetCairnFiles(ctx context.Context, infoHash string, files []CairnFile) error {
	fj, _ := json.Marshal(files)
	_, err := s.pool.Exec(ctx, `UPDATE cairn_archives SET files = $2 WHERE info_hash = $1`, infoHash, fj)
	return err
}

func (s *Store) CairnArchivesMissingFiles(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT info_hash FROM cairn_archives WHERE files IS NULL LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetCairnArchive(ctx context.Context, infoHash string) (nzbKey, name string, ok bool) {
	err := s.pool.QueryRow(ctx, `SELECT nzb_key, name FROM cairn_archives WHERE info_hash = $1`, infoHash).Scan(&nzbKey, &name)
	return nzbKey, name, err == nil && nzbKey != ""
}

func (s *Store) GetCairnNZB(ctx context.Context, infoHash string) ([]byte, bool) {
	var nzb []byte
	err := s.pool.QueryRow(ctx, `SELECT nzb FROM cairn_archives WHERE info_hash = $1`, infoHash).Scan(&nzb)
	return nzb, err == nil && len(nzb) > 0
}

type CairnNZB struct {
	InfoHash string
	NZB      []byte
}

func (s *Store) CairnArchivesToBackfill(ctx context.Context, limit int) ([]CairnNZB, error) {
	rows, err := s.pool.Query(ctx, `SELECT info_hash, nzb FROM cairn_archives WHERE nzb IS NOT NULL LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CairnNZB
	for rows.Next() {
		var c CairnNZB
		if err := rows.Scan(&c.InfoHash, &c.NZB); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ClearCairnNZB(ctx context.Context, infoHash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE cairn_archives SET nzb = NULL WHERE info_hash = $1`, infoHash)
	return err
}

func (s *Store) PendingCairns(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT c.info_hash FROM user_cairns c
		LEFT JOIN cairn_archives a ON a.info_hash = c.info_hash
		WHERE a.info_hash IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// BackfillCairnImdb copies imdb_id from the jobs table onto cairn archives that
// lack one, so cairned content becomes discoverable by a regular imdb search.
func (s *Store) BackfillCairnImdb(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE cairn_archives a SET imdb = j.imdb_id
		FROM jobs j
		WHERE a.info_hash = j.info_hash
		  AND COALESCE(a.imdb, '') = '' AND COALESCE(j.imdb_id, '') <> ''`)
	if err != nil {
		return 0, err
	}
	n := tag.RowsAffected()

	// Name-only cairns (grabbed by title, never imdb-tagged) borrow the imdb from a
	// sibling job sharing their normalized title. Majority vote per hash so a rare
	// title collision can't pick the wrong one.
	tag2, err := s.pool.Exec(ctx, `
		UPDATE cairn_archives a SET imdb = sub.imdb_id
		FROM (
			SELECT j1.info_hash, j2.imdb_id,
				ROW_NUMBER() OVER (PARTITION BY j1.info_hash ORDER BY COUNT(*) DESC) AS rn
			FROM jobs j1
			JOIN jobs j2 ON j2.title_norm = j1.title_norm AND COALESCE(j2.imdb_id, '') <> ''
			WHERE COALESCE(j1.title_norm, '') <> ''
			  AND j1.info_hash IN (SELECT info_hash FROM cairn_archives WHERE COALESCE(imdb, '') = '')
			GROUP BY j1.info_hash, j2.imdb_id
		) sub
		WHERE a.info_hash = sub.info_hash AND sub.rn = 1 AND COALESCE(a.imdb, '') = ''`)
	if err != nil {
		return n, err
	}
	return n + tag2.RowsAffected(), nil
}

// CairnByIMDB returns the shared, playable cairn archives for an imdb id, so a
// regular search can surface community-archived content to any user.
func (s *Store) CairnByIMDB(ctx context.Context, imdb string) ([]CairnItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT info_hash, name, size, created_at, files
		FROM cairn_archives
		WHERE imdb = $1 AND files IS NOT NULL
		ORDER BY size DESC`, imdb)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CairnItem{}
	for rows.Next() {
		var it CairnItem
		var fj []byte
		if err := rows.Scan(&it.InfoHash, &it.Name, &it.Size, &it.CreatedAt, &fj); err != nil {
			return nil, err
		}
		it.Archived = true
		if len(fj) > 0 {
			json.Unmarshal(fj, &it.Files)
		}
		out = append(out, it)
	}
	s.applyRealNames(ctx, out)
	return out, rows.Err()
}

// applyRealNames swaps a cairn's obfuscated file names for the real release names
// kept on the original job (matched by size), so a lone obfuscated file still reads
// as a video for Comet, players, and subtitle addons.
func (s *Store) applyRealNames(ctx context.Context, items []CairnItem) {
	if len(items) == 0 {
		return
	}
	hashes := make([]string, len(items))
	for i := range items {
		hashes[i] = items[i].InfoHash
	}
	real := map[string]map[int64]string{}
	if rows, err := s.pool.Query(ctx,
		`SELECT info_hash, files FROM jobs WHERE info_hash = ANY($1) AND files IS NOT NULL`, hashes); err == nil {
		defer rows.Close()
		for rows.Next() {
			var h string
			var fj []byte
			if rows.Scan(&h, &fj) != nil {
				continue
			}
			var jf []struct {
				Name string `json:"name"`
				Size int64  `json:"size"`
			}
			json.Unmarshal(fj, &jf)
			m := real[h]
			if m == nil {
				m = map[int64]string{}
				real[h] = m
			}
			for _, f := range jf {
				if video.IsVideo(f.Name) {
					m[f.Size] = f.Name
				}
			}
		}
	}
	for i := range items {
		m := real[items[i].InfoHash]
		single := len(items[i].Files) == 1
		for j := range items[i].Files {
			items[i].Files[j].Name = video.ResolveName(items[i].Files[j].Name, items[i].Files[j].Size, m, single, items[i].Name)
		}
	}
}

func (s *Store) AddUserCairn(ctx context.Context, userID, infoHash string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO user_cairns (user_id, info_hash) VALUES ($1,$2) ON CONFLICT DO NOTHING`,
		userID, infoHash)
	return err
}

func (s *Store) UserCairnBytes(ctx context.Context, userID string) (int64, error) {
	var total int64
	// A deduped archive is stored once, so it counts against only the user who
	// cairned it first (they caused the storage); later linkers ride free. If the
	// first un-cairns, the next-earliest holder inherits the cost.
	err := s.pool.QueryRow(ctx,
		`SELECT COALESCE(SUM(a.size),0)
		   FROM user_cairns c
		   JOIN cairn_archives a ON a.info_hash = c.info_hash
		  WHERE c.user_id = $1
		    AND c.created_at = (SELECT MIN(uc.created_at) FROM user_cairns uc WHERE uc.info_hash = c.info_hash)`,
		userID).Scan(&total)
	return total, err
}

func (s *Store) DeleteUserCairn(ctx context.Context, userID, infoHash string) error {
	_, err := s.pool.Exec(ctx,
		`DELETE FROM user_cairns WHERE user_id = $1 AND info_hash = $2`, userID, infoHash)
	return err
}

func (s *Store) HasUserCairn(ctx context.Context, userID, infoHash string) bool {
	var ok bool
	s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM user_cairns WHERE user_id = $1 AND info_hash = $2)`,
		userID, infoHash).Scan(&ok)
	return ok
}

func (s *Store) ListUserCairns(ctx context.Context, userID string) ([]CairnItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.info_hash, COALESCE(a.name, ''), COALESCE(a.size, 0), c.created_at, a.info_hash IS NOT NULL, a.files
		FROM user_cairns c
		LEFT JOIN cairn_archives a ON a.info_hash = c.info_hash
		WHERE c.user_id = $1
		ORDER BY c.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CairnItem{}
	for rows.Next() {
		var it CairnItem
		var fj []byte
		if err := rows.Scan(&it.InfoHash, &it.Name, &it.Size, &it.CreatedAt, &it.Archived, &fj); err != nil {
			return nil, err
		}
		if len(fj) > 0 {
			json.Unmarshal(fj, &it.Files)
		}
		out = append(out, it)
	}
	s.applyRealNames(ctx, out)
	return out, rows.Err()
}
