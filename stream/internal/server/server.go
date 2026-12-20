package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/torrin-app/torrin/shared/cairn"
	"github.com/torrin-app/torrin/shared/crypto"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/storage"
	sharedusenet "github.com/torrin-app/torrin/shared/usenet"
)

var copyBufPool = sync.Pool{New: func() any { b := make([]byte, 256*1024); return &b }}

func streamCopy(dst io.Writer, src io.Reader) (int64, error) {
	buf := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(buf)
	return io.CopyBuffer(dst, src, *buf)
}

type Storage interface {
	Get(ctx context.Context, key, rng string) (*storage.Object, error)
	GetNode(ctx context.Context, node, key, rng string) (*storage.Object, error)
	Head(ctx context.Context, key string) (*storage.Object, error)
	HeadNode(ctx context.Context, node, key string) (*storage.Object, error)
	GetBytes(ctx context.Context, key string) ([]byte, error)
	GetBytesNode(ctx context.Context, node, key string) ([]byte, error)
	Verify(path string, expires int64, userID, sig string) bool
}

type CairnStore interface {
	GetBytes(ctx context.Context, key string) ([]byte, error)
}

type Server struct {
	store       Storage
	cors        string
	apiURL      string
	view        *http.Client
	zips        *zipGuard
	byos        *byosBackend
	cairnStore  CairnStore
	cairnFetch  sharedusenet.ArticleFetcher
	cairnSlots  *streamGuard
	cipher      *crypto.Stream
	nodeOf      func(ctx context.Context, ih string) string
	nodeSeen    sync.Map
	usenet      *usenetBackend
	nuvio       *nuvioEngine
	dlTokens    downloadTokens
	warmSecret  string
	usenetOff   bool
	usenetAllow map[string]bool
	cairnOff    bool
}

func (s *Server) SetCairnDisabled(off bool) { s.cairnOff = off }

func (s *Server) SetUsenetDisabled(off bool, allow []string) {
	s.usenetOff = off
	s.usenetAllow = map[string]bool{}
	for _, id := range allow {
		if id = strings.TrimSpace(id); id != "" {
			s.usenetAllow[id] = true
		}
	}
}

func (s *Server) usenetBlocked(userID string) bool {
	return s.usenetOff && !s.usenetAllow[userID]
}

func New(store Storage, corsOrigin, apiURL string, cipher *crypto.Stream) *Server {
	return &Server{
		store: store, cors: corsOrigin, apiURL: apiURL,
		view: &http.Client{Timeout: 5 * time.Second}, zips: newZipGuard(maxZipsPerUser),
		cairnSlots: newStreamGuard(20, 2), cipher: cipher,
	}
}

func (s *Server) SetCairn(store CairnStore, fetcher sharedusenet.ArticleFetcher) {
	s.cairnStore, s.cairnFetch = store, fetcher
}

func (s *Server) SetCairnLimits(total, perUser int) {
	s.cairnSlots = newStreamGuard(total, perUser)
}

func (s *Server) SetNodeResolver(fn func(ctx context.Context, ih string) string) { s.nodeOf = fn }

const nodeCacheTTL = 60 * time.Second

type nodeEntry struct {
	node string
	exp  time.Time
}

func (s *Server) nodeFor(ctx context.Context, ih string) string {
	if s.nodeOf == nil || len(ih) != 40 {
		return ""
	}
	if v, ok := s.nodeSeen.Load(ih); ok {
		if e := v.(nodeEntry); time.Now().Before(e.exp) {
			return e.node
		}
	}
	n := s.nodeOf(ctx, ih)
	s.nodeSeen.Store(ih, nodeEntry{node: n, exp: time.Now().Add(nodeCacheTTL)})
	return n
}

func (s *Server) nodeFromReq(r *http.Request) string {
	return s.nodeFor(r.Context(), r.URL.Query().Get("ih"))
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("/internal/warm", s.handleWarm)
	s.registerSpeedtest(mux)
	mux.HandleFunc("/", s.serve)
	return mux
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tw := &ttfbWriter{ResponseWriter: w, start: time.Now()}
	w = tw
	defer s.logTTFB(r, tw)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		httpError(w, 405, "method not allowed")
		return
	}

	key, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/"))
	if err != nil || key == "" {
		httpError(w, 400, "missing path")
		return
	}

	q := r.URL.Query()
	expires, sig, user := q.Get("expires"), q.Get("sig"), q.Get("u")
	if expires == "" || sig == "" {
		httpError(w, 401, "missing signature parameters")
		return
	}
	expNum, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || time.Now().Unix() > expNum {
		httpError(w, 401, "link expired")
		return
	}
	if !s.store.Verify(key, expNum, user, sig) {
		httpError(w, 403, "invalid signature")
		return
	}
	if s.downloadExpired(r.Context(), q.Get("dt")) {
		httpError(w, 403, "download link expired after inactivity")
		return
	}
	if r.URL.Query().Get("usenet") == "1" {
		s.serveUsenetStream(w, r, key, user)
		return
	}
	if _, _, _, ok := cairn.ParseStreamPath(key); ok {
		s.serveCairn(w, r, key, user)
		return
	}

	if hash, ok := manifest.ZipHash(key); ok {
		s.serveZip(w, r, hash)
		return
	}
	if q.Get("byos") == "1" && s.serveBYOS(w, r, key, user) {
		return
	}
	enc := s.cipher != nil && r.URL.Query().Get("enc") == "1"
	if r.Method == http.MethodHead {
		s.serveHead(w, r, key, enc)
		return
	}
	if enc {
		s.serveFileEnc(w, r, key)
		return
	}
	s.serveFile(w, r, key)
}

func (s *Server) serveHead(w http.ResponseWriter, r *http.Request, key string, enc bool) {
	obj, err := s.store.HeadNode(r.Context(), s.nodeFromReq(r), key)
	if err != nil {
		s.notFound(w, r, key, err)
		return
	}
	size := obj.Size
	if enc {
		if p, err := s.cipher.PlainSize(size); err == nil {
			size = p
		}
	}
	h := w.Header()
	if obj.ContentType != "" {
		h.Set("Content-Type", obj.ContentType)
	}
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("X-File-Size", strconv.FormatInt(size, 10))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) setDownloadDisposition(w http.ResponseWriter, r *http.Request, key string) {
	if r.URL.Query().Get("dl") != "1" {
		return
	}
	name := s.downloadName(r.Context(), r.URL.Query().Get("ih"), key)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

func (s *Server) downloadName(ctx context.Context, ih, key string) string {
	fallback := sanitizeFilename(key[strings.LastIndex(key, "/")+1:])
	if len(ih) != 40 {
		return fallback
	}
	data, err := s.store.GetBytesNode(ctx, s.nodeFor(ctx, ih), manifest.Path(ih))
	if err != nil {
		return fallback
	}
	_, _, files := manifest.Meta(data)
	for i, f := range files {
		if manifest.ResolveKey(ih, i, f.Key, f.Name) == key {
			return sanitizeFilename(f.Name[strings.LastIndex(f.Name, "/")+1:])
		}
	}
	return fallback
}

func sanitizeFilename(name string) string {
	return strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(name)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, key string) {
	rng := r.Header.Get("Range")
	obj, err := s.store.GetNode(r.Context(), s.nodeFromReq(r), key, rng)
	if err != nil {
		s.notFound(w, r, key, err)
		return
	}
	defer obj.Body.Close()
	s.recordView(r, key)

	h := w.Header()
	if obj.ContentType != "" {
		h.Set("Content-Type", obj.ContentType)
	}
	h.Set("Accept-Ranges", "bytes")
	s.setDownloadDisposition(w, r, key)

	status := http.StatusOK
	if rng != "" && obj.ContentRange != "" {
		h.Set("Content-Range", obj.ContentRange)
		status = http.StatusPartialContent
	}
	if obj.Size > 0 {
		h.Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	}
	w.WriteHeader(status)
	streamCopy(w, obj.Body)
}

func (s *Server) recordView(r *http.Request, key string) {
	if s.apiURL == "" {
		return
	}
	if rng := r.Header.Get("Range"); rng != "" && !strings.HasPrefix(rng, "bytes=0-") {
		return
	}
	id := r.URL.Query().Get("ih")
	if id == "" {
		if i := strings.Index(key, "/"); i > 0 {
			id = key[:i]
		}
	}
	if len(id) != 40 {
		return
	}
	go func() {
		req, err := http.NewRequest(http.MethodPost, s.apiURL+"/internal/view/"+id, nil)
		if err != nil {
			return
		}
		if resp, err := s.view.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
}

func (s *Server) setCORS(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", s.cors)
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Range")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, X-File-Size")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, key string, err error) {
	slog.Warn("stream: fetch failed", "key", key, "range", r.Header.Get("Range"), "err", err)
	httpError(w, 404, "not found")
}

func httpError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(`{"error":"` + msg + `"}`))
}
