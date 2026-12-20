package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/torrin-app/torrin/torrentstream/internal/engine"
)

type Server struct {
	eng      *engine.Engine
	signKey  []byte
	allow    map[string]bool
	globalOn bool
	buffer   time.Duration
}

func New(eng *engine.Engine, signKey []byte, allow map[string]bool, globalOn bool) *Server {
	return &Server{eng: eng, signKey: signKey, allow: allow, globalOn: globalOn, buffer: 30 * time.Second}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("/meta/", s.meta)
	mux.HandleFunc("/t/", s.stream)
	return mux
}

// meta serves /meta/<infohash>?expires=&u=&sig= as JSON listing the torrent's
// playable video files (web "paste a magnet, pick a file" flow).
func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	ih := strings.Trim(strings.TrimPrefix(r.URL.Path, "/meta/"), "/")
	if ih == "" {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	expires, sig, user := q.Get("expires"), q.Get("sig"), q.Get("u")
	if expires == "" || sig == "" {
		http.Error(w, "missing signature parameters", http.StatusUnauthorized)
		return
	}
	exp, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		http.Error(w, "link expired", http.StatusUnauthorized)
		return
	}
	if !s.verify("meta/"+ih, exp, user, sig) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	if !s.globalOn && !s.allow[user] {
		http.Error(w, "torrent streaming is not enabled for your account", http.StatusForbidden)
		return
	}

	files, ready, err := s.eng.Resolve(r.Context(), ih, q["tr"])
	if err != nil {
		http.Error(w, "could not resolve torrent", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if !ready {
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"info_hash": ih, "resolving": true})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"info_hash": ih, "files": files})
}

// stream serves /t/<infohash>/<fileIdx>?expires=&u=&sig= as a seekable HTTP range
// response, backed by a live leech of the torrent built from the signed infohash.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/t/"), "/", 2)
	if len(parts) != 2 || parts[0] == "" {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	idxStr := parts[1]
	fileIdx, err := strconv.Atoi(idxStr)
	if err != nil {
		http.Error(w, "bad file index", http.StatusBadRequest)
		return
	}

	q := r.URL.Query()
	expires, sig, user := q.Get("expires"), q.Get("sig"), q.Get("u")
	if expires == "" || sig == "" {
		http.Error(w, "missing signature parameters", http.StatusUnauthorized)
		return
	}
	exp, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		http.Error(w, "link expired", http.StatusUnauthorized)
		return
	}
	if !s.verify(parts[0]+"/"+idxStr, exp, user, sig) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	if !s.globalOn && !s.allow[user] {
		http.Error(w, "torrent streaming is not enabled for your account", http.StatusForbidden)
		return
	}

	h, meta, err := s.eng.Open(r.Context(), user, parts[0], q["tr"], fileIdx)
	if err != nil {
		http.Error(w, "could not open torrent stream", http.StatusBadGateway)
		return
	}
	defer h.Close()

	// No peers / dead torrent: don't hang the player, 503 with Retry-After.
	if !firstByteReady(r.Context(), h, s.buffer) {
		w.Header().Set("Retry-After", "15")
		http.Error(w, "buffering, not enough peers yet", http.StatusServiceUnavailable)
		return
	}
	if _, err := h.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "stream seek failed", http.StatusBadGateway)
		return
	}

	if meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, meta.Name, time.Time{}, h)
}

// firstByteReady reads one byte with a deadline so a torrent with no reachable
// peers fails fast instead of blocking the request forever.
func firstByteReady(ctx context.Context, rs io.ReadSeeker, d time.Duration) bool {
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return false
	}
	done := make(chan bool, 1)
	go func() {
		_, err := rs.Read(make([]byte, 1))
		done <- err == nil
	}()
	select {
	case ok := <-done:
		return ok
	case <-time.After(d):
		return false
	case <-ctx.Done():
		return false
	}
}

func (s *Server) verify(path string, expires int64, user, sig string) bool {
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	msg := fmt.Sprintf("%s:%d", path, expires)
	if user != "" {
		msg = fmt.Sprintf("%s:%d:%s", path, expires, user)
	}
	mac := hmac.New(sha256.New, s.signKey)
	mac.Write([]byte(msg))
	return hmac.Equal(want, mac.Sum(nil))
}
