package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nuvio"
)

// nuvioOpenTimeout caps how long nuvio may spend opening the archive (fetching
// the first volume's header across all providers). A healthy release opens in
// seconds; a dead/incomplete one would otherwise hang forever with no read
// deadline. On timeout we fall back to the native fetcher, which has its own
// per-read deadlines and tries every provider, so it fails fast with a clear
// "missing articles" instead of an endless spinner.
const nuvioOpenTimeout = 30 * time.Second

type nuvioEngine struct {
	client *nuvio.Client
	feed   *nzbFeed
	hc     *http.Client
}

func (s *Server) SetNuvio(client *nuvio.Client) error {
	feed, err := newNZBFeed()
	if err != nil {
		return err
	}
	s.nuvio = &nuvioEngine{client: client, feed: feed, hc: &http.Client{}}
	return nil
}

func (e *nuvioEngine) serve(s *Server, w http.ResponseWriter, r *http.Request, infoHash string, data []byte, creds []download.Credentials) (handled bool) {
	nzbURL, done := e.feed.put(data)
	defer done()
	openCtx, cancel := context.WithTimeout(r.Context(), nuvioOpenTimeout)
	sess, err := e.client.Open(openCtx, nzbURL, credsToServers(creds), nuvio.DefaultConfig(), nuvio.Selection{}, infoHash)
	cancel()
	if err != nil {
		slog.Warn("nuvio open failed/timed out, falling back to native", "hash", infoHash, "err", err)
		return false
	}
	defer e.client.Delete(context.WithoutCancel(r.Context()), sess.ID)
	if sess.Size <= 0 {
		slog.Warn("nuvio returned zero size, falling back", "hash", infoHash)
		return false
	}

	if r.Method == http.MethodHead {
		setNuvioHeaders(w, sess.Filename)
		writeNuvioHead(w, r, sess.Size)
		return true
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, e.client.StreamURL(sess), nil)
	if err != nil {
		slog.Warn("nuvio stream request build failed, falling back", "err", err)
		return false
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := e.hc.Do(req)
	if err != nil {
		slog.Warn("nuvio stream request failed, falling back", "err", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		slog.Warn("nuvio stream bad status, falling back", "status", resp.StatusCode)
		return false
	}

	setNuvioHeaders(w, sess.Filename)
	h := w.Header()
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		h.Set("Content-Range", cr)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		h.Set("Content-Length", cl)
	}
	s.recordView(r, infoHash+"/")
	w.WriteHeader(resp.StatusCode)
	streamCopy(w, resp.Body)
	return true
}

func setNuvioHeaders(w http.ResponseWriter, filename string) {
	h := w.Header()
	h.Set("Content-Type", usenetContentType(filename))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "no-store")
}

func writeNuvioHead(w http.ResponseWriter, r *http.Request, total int64) {
	start, end, status := int64(0), total-1, http.StatusOK
	if rng := r.Header.Get("Range"); rng != "" {
		s2, e2, ok := parseByteRange(rng, total)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
			httpError(w, http.StatusRequestedRangeNotSatisfiable, "range not satisfiable")
			return
		}
		start, end, status = s2, e2, http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.WriteHeader(status)
}

func credsToServers(creds []download.Credentials) []string {
	out := make([]string, 0, len(creds))
	for _, c := range creds {
		scheme := "nntps"
		if !c.SSL {
			scheme = "nntp"
		}
		conns := c.MaxConns
		if conns < 1 {
			conns = 20
		}
		u := url.URL{
			Scheme: scheme,
			User:   url.UserPassword(c.Username, c.Password),
			Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
			Path:   "/" + strconv.Itoa(conns),
		}
		out = append(out, u.String())
	}
	return out
}

type nzbFeed struct {
	base string
	mu   sync.Mutex
	m    map[string][]byte
}

func newNZBFeed() (*nzbFeed, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &nzbFeed{base: "http://" + ln.Addr().String(), m: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/nzb/", f.handle)
	go http.Serve(ln, mux)
	return f, nil
}

func (f *nzbFeed) put(data []byte) (string, func()) {
	tok := randToken()
	f.mu.Lock()
	f.m[tok] = data
	f.mu.Unlock()
	return f.base + "/nzb/" + tok, func() {
		f.mu.Lock()
		delete(f.m, tok)
		f.mu.Unlock()
	}
}

func (f *nzbFeed) handle(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.URL.Path, "/nzb/")
	f.mu.Lock()
	data, ok := f.m[tok]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Write(data)
}

func randToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
