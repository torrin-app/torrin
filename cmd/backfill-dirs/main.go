// Command backfill-dirs recovers the original torrent folder structure for
// already-cached torrents, whose sub-directories were discarded at publish time.
// It fetches each torrent's metadata from a public .torrent cache by infohash
// (no swarm, no seeders needed), maps each stored file back to its folder, and
// writes the Dir field so the webdav mount shows the structure. Dry-run unless
// -apply is given.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/torrin-app/torrin/shared/jobs"
)

type tfile struct {
	name string
	size int64
}

func main() {
	apply := flag.Bool("apply", false, "write changes; otherwise dry-run")
	limit := flag.Int("limit", 0, "max torrents to process (0 = all)")
	conc := flag.Int("conc", 6, "concurrent cache fetches")
	timeout := flag.Duration("timeout", 20*time.Second, "http fetch timeout")
	flag.Parse()

	ctx := context.Background()
	repo, err := jobs.NewPostgres(ctx, env("DATABASE_URL"))
	if err != nil {
		log.Fatalf("postgres: %v", err)
	}
	hc := &http.Client{Timeout: *timeout}

	rows, err := repo.Pool().Query(ctx, `
		SELECT DISTINCT ON (info_hash) info_hash, files
		FROM jobs WHERE source='torrent' AND status='complete'
		ORDER BY info_hash, created_at DESC`)
	if err != nil {
		log.Fatalf("query: %v", err)
	}
	type todo struct {
		hash  string
		files []jobs.File
	}
	var work []todo
	for rows.Next() {
		var t todo
		var raw []byte
		if rows.Scan(&t.hash, &raw) != nil {
			continue
		}
		json.Unmarshal(raw, &t.files)
		if len(t.files) < 2 || hasDir(t.files) {
			continue
		}
		work = append(work, t)
	}
	rows.Close()
	if *limit > 0 && len(work) > *limit {
		work = work[:*limit]
	}
	log.Printf("candidates: %d (apply=%v, conc=%d)", len(work), *apply, *conc)

	var wg sync.WaitGroup
	sem := make(chan struct{}, *conc)
	var mu sync.Mutex
	var fixed, missed, flat int
	for _, t := range work {
		wg.Add(1)
		sem <- struct{}{}
		go func(hash string, files []jobs.File) {
			defer wg.Done()
			defer func() { <-sem }()
			tfiles, err := fetchMeta(hc, hash)
			if err != nil {
				mu.Lock()
				missed++
				mu.Unlock()
				return
			}
			dirs := mapDirs(files, tfiles)
			if dirs == nil {
				mu.Lock()
				flat++
				mu.Unlock()
				return
			}
			for i := range files {
				files[i].Dir = dirs[i]
			}
			mu.Lock()
			fixed++
			mu.Unlock()
			if !*apply {
				log.Printf("would fix %s (%d/%d foldered)", short(hash), count(dirs), len(files))
				return
			}
			enc, _ := json.Marshal(files)
			if _, err := repo.Pool().Exec(ctx,
				`UPDATE jobs SET files=$1 WHERE info_hash=$2 AND source='torrent'`, enc, hash); err != nil {
				log.Printf("update %s failed: %v", short(hash), err)
				return
			}
			log.Printf("fixed %s (%d files)", short(hash), count(dirs))
		}(t.hash, t.files)
	}
	wg.Wait()
	log.Printf("done: foldered %d, no-structure %d, not-in-cache %d", fixed, flat, missed)
}

var cacheHosts = []string{
	"https://itorrents.net/torrent/%s.torrent",
	"https://btcache.me/torrent/%s",
}

// fetchMeta pulls the .torrent from a public cache by infohash and returns its
// file list with full paths (root folder included), matching what a client that
// read the real torrent would report.
func fetchMeta(hc *http.Client, hash string) ([]tfile, error) {
	up := strings.ToUpper(hash)
	var lastErr error
	for _, h := range cacheHosts {
		body, err := get(hc, fmt.Sprintf(h, up))
		if err != nil {
			lastErr = err
			continue
		}
		mi, err := metainfo.Load(bytes.NewReader(body))
		if err != nil {
			lastErr = err
			continue
		}
		info, err := mi.UnmarshalInfo()
		if err != nil {
			lastErr = err
			continue
		}
		if len(info.Files) == 0 {
			return nil, fmt.Errorf("single-file")
		}
		out := make([]tfile, 0, len(info.Files))
		for _, f := range info.Files {
			segs := append([]string{info.Name}, f.Path...)
			out = append(out, tfile{name: strings.Join(segs, "/"), size: f.Length})
		}
		return out, nil
	}
	return nil, lastErr
}

func get(hc *http.Client, url string) ([]byte, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if len(body) > 2 && body[0] == 0x1f && body[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(zr)
	}
	return body, nil
}

// mapDirs matches each stored file (basename + size) to its torrent path and
// returns the per-file sub-directory, with the torrent's root folder stripped.
// nil means nothing matched, so there is no structure to restore.
func mapDirs(stored []jobs.File, tfiles []tfile) []string {
	paths := make([]string, len(tfiles))
	byKey := map[string]string{}
	for i, f := range tfiles {
		paths[i] = f.name
		byKey[filepath.Base(f.name)+"|"+fmt.Sprint(f.size)] = f.name
	}
	root := commonRoot(paths)
	out := make([]string, len(stored))
	any := false
	for i, f := range stored {
		p := byKey[f.Name+"|"+fmt.Sprint(f.Size)]
		if p == "" {
			continue
		}
		rel := strings.TrimPrefix(p, root)
		if d := filepath.Dir(rel); d != "." && d != "/" {
			out[i] = strings.Trim(d, "/")
			any = true
		}
	}
	if !any {
		return nil
	}
	return out
}

func commonRoot(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	i := strings.IndexByte(paths[0], '/')
	if i < 0 {
		return ""
	}
	seg := paths[0][:i+1]
	for _, p := range paths {
		if !strings.HasPrefix(p, seg) {
			return ""
		}
	}
	return seg
}

func count(dirs []string) int {
	n := 0
	for _, d := range dirs {
		if d != "" {
			n++
		}
	}
	return n
}

func hasDir(files []jobs.File) bool {
	for _, f := range files {
		if f.Dir != "" {
			return true
		}
	}
	return false
}

func short(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func env(k string) string {
	v := os.Getenv(k)
	if v == "" {
		log.Fatalf("missing env %s", k)
	}
	return v
}
