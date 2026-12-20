package engine

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

var defaultTrackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://open.demonii.com:1337/announce",
	"udp://open.stealth.si:80/announce",
	"udp://tracker.torrent.eu.org:451/announce",
	"udp://exodus.desync.com:6969/announce",
	"udp://tracker.openbittorrent.com:6969/announce",
}

func buildMagnet(infohash string, extra []string) string {
	var b strings.Builder
	b.WriteString("magnet:?xt=urn:btih:")
	b.WriteString(infohash)
	write := func(tr string) {
		b.WriteString("&tr=")
		b.WriteString(url.QueryEscape(tr))
	}
	for _, tr := range defaultTrackers {
		write(tr)
	}
	for _, tr := range extra {
		write(tr)
	}
	return b.String()
}

type Meta struct {
	Name        string
	Size        int64
	ContentType string
}

type FileInfo struct {
	Index       int    `json:"index"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

type Engine struct {
	cl         *torrent.Client
	dataDir    string
	readahead  int64
	idle       time.Duration
	mu         sync.Mutex
	sessions   map[metainfo.Hash]*session
	userHandle map[string]*Handle
}

type session struct {
	t      *torrent.Torrent
	refs   int
	last   time.Time
	warmed bool
}

// New builds a leech-only streaming client. No seeding, no uploads; pieces land
// in dataDir and are removed when a torrent goes idle (ephemeral, no cache).
func New(dataDir string, readaheadBytes int64, idle time.Duration) (*Engine, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.Seed = false
	cfg.NoUpload = true
	cfg.DisableAggressiveUpload = true
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		cl: cl, dataDir: dataDir, readahead: readaheadBytes, idle: idle,
		sessions:   map[metainfo.Hash]*session{},
		userHandle: map[string]*Handle{},
	}
	go e.janitor()
	return e, nil
}

func (e *Engine) Close() { e.cl.Close() }

// Handle is a seekable reader over one file; Close releases the stream's hold on
// the torrent so the janitor can reap it once nobody's watching.
type Handle struct {
	r       torrent.Reader
	ih      metainfo.Hash
	release func()
	once    sync.Once
}

func (h *Handle) Read(p []byte) (int, error)                { return h.r.Read(p) }
func (h *Handle) Seek(off int64, whence int) (int64, error) { return h.r.Seek(off, whence) }
func (h *Handle) Close() error {
	h.once.Do(h.release)
	return h.r.Close()
}

// Open adds (or reuses) the magnet, waits for metadata, prioritises only the
// requested file, and returns a responsive reader over it.
func (e *Engine) Open(ctx context.Context, user, infohash string, trackers []string, fileIdx int) (*Handle, Meta, error) {
	t, err := e.cl.AddMagnet(buildMagnet(infohash, trackers))
	if err != nil {
		return nil, Meta{}, err
	}
	ih := t.InfoHash()

	e.mu.Lock()
	s, exists := e.sessions[ih]
	if !exists {
		s = &session{t: t}
		e.sessions[ih] = s
	}
	s.refs++
	s.last = time.Now()
	e.mu.Unlock()

	select {
	case <-t.GotInfo():
	case <-ctx.Done():
		e.release(ih)
		return nil, Meta{}, ctx.Err()
	}

	files := t.Files()
	if fileIdx < 0 {
		fileIdx = largestVideoFile(files)
	}
	if fileIdx < 0 || fileIdx >= len(files) {
		e.release(ih)
		return nil, Meta{}, errors.New("no playable file")
	}
	// Leech-only, read-only: pull just the chosen file's pieces.
	for i, f := range files {
		if i == fileIdx {
			f.SetPriority(torrent.PiecePriorityNormal)
		} else {
			f.SetPriority(torrent.PiecePriorityNone)
		}
	}
	f := files[fileIdx]
	r := f.NewReader()
	r.SetResponsive()
	r.SetReadahead(e.readahead)

	h := &Handle{r: r, ih: ih, release: func() { e.release(ih) }}

	// One active stream per user: starting a new title takes over (stops) the
	// user's previous one, so switching titles never gets wrongly rejected.
	// Same title reopens (seeks) don't take over — it's the same swarm session.
	if user != "" {
		e.mu.Lock()
		old := e.userHandle[user]
		e.userHandle[user] = h
		e.mu.Unlock()
		if old != nil && old.ih != ih {
			old.Close()
		}
	}
	return h, Meta{Name: path.Base(f.DisplayPath()), Size: f.Length(), ContentType: contentType(f.DisplayPath())}, nil
}

// Resolve fetches a torrent's metadata and returns its playable video files (web
// "paste a magnet, pick a file" flow). It registers a ref-less session so the
// janitor reaps it if the user never actually streams.
// Resolve returns the torrent's playable files. It keeps the torrent added and
// fetching in the background, waiting only briefly for metadata — if it isn't
// ready yet it returns ready=false so the caller can poll instead of blocking
// (fast releases still return on the first call).
func (e *Engine) Resolve(ctx context.Context, infohash string, trackers []string) (files []FileInfo, ready bool, err error) {
	t, err := e.cl.AddMagnet(buildMagnet(infohash, trackers))
	if err != nil {
		return nil, false, err
	}
	ih := t.InfoHash()
	e.mu.Lock()
	if _, ok := e.sessions[ih]; !ok {
		e.sessions[ih] = &session{t: t, last: time.Now()}
	} else {
		e.sessions[ih].last = time.Now()
	}
	e.mu.Unlock()

	select {
	case <-t.GotInfo():
	case <-time.After(3 * time.Second):
		return nil, false, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}

	// Pre-warm the head of the likely file (once) so the first Play has a byte
	// ready instead of timing out on a cold torrent.
	e.mu.Lock()
	if s := e.sessions[ih]; s != nil && !s.warmed {
		s.warmed = true
		go e.prewarmHead(t)
	}
	e.mu.Unlock()

	tf := t.Files()
	out := make([]FileInfo, 0, len(tf))
	for i, f := range tf {
		ct := contentType(f.DisplayPath())
		if ct == "application/octet-stream" {
			continue
		}
		out = append(out, FileInfo{Index: i, Name: path.Base(f.DisplayPath()), Size: f.Length(), ContentType: ct})
	}
	return out, true, nil
}

// prewarmHead pulls the first few MB of the likely-played file so the first
// stream open serves a byte immediately rather than timing out while the cold
// torrent connects to peers.
func (e *Engine) prewarmHead(t *torrent.Torrent) {
	files := t.Files()
	idx := largestVideoFile(files)
	if idx < 0 {
		return
	}
	r := files[idx].NewReader()
	r.SetResponsive()
	r.SetReadahead(4 << 20)
	defer r.Close()
	_, _ = io.CopyN(io.Discard, r, 4<<20)
}

func (e *Engine) release(ih metainfo.Hash) {
	e.mu.Lock()
	if s, ok := e.sessions[ih]; ok {
		s.refs--
		s.last = time.Now()
	}
	e.mu.Unlock()
}

func (e *Engine) janitor() {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for range tick.C {
		now := time.Now()
		e.mu.Lock()
		for ih, s := range e.sessions {
			if s.refs <= 0 && now.Sub(s.last) > e.idle {
				name := s.t.Name()
				s.t.Drop()
				delete(e.sessions, ih)
				if name != "" {
					os.RemoveAll(filepath.Join(e.dataDir, name))
				}
			}
		}
		e.mu.Unlock()
	}
}

func largestVideoFile(files []*torrent.File) int {
	best, bestSize := -1, int64(-1)
	for i, f := range files {
		if contentType(f.DisplayPath()) == "application/octet-stream" {
			continue
		}
		if f.Length() > bestSize {
			best, bestSize = i, f.Length()
		}
	}
	return best
}

func contentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv":
		return "video/x-matroska"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".avi":
		return "video/x-msvideo"
	case ".mov":
		return "video/quicktime"
	case ".ts":
		return "video/mp2t"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}
