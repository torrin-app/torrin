package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/video"
)

// usenetVerifyTimeout bounds the pre-stream playability probe. A healthy release
// answers in seconds; a dead one must fail fast with a clear error rather than
// hand the player a void-filled file that spins until it times out.
const usenetVerifyTimeout = 25 * time.Second

type usenetUsers interface {
	GetJobNZB(ctx context.Context, infoHash string) ([]byte, bool)
	EnabledUsenetProviders(ctx context.Context, userID string) ([]*auth.UsenetProvider, error)
	GetUsenetCreds(ctx context.Context, userID string) (*auth.UsenetCreds, error)
	GetByID(ctx context.Context, userID string) (*auth.User, error)
}

type usenetBackend struct {
	users    usenetUsers
	sysCreds []download.Credentials
}

func (s *Server) SetUsenet(users *auth.Store, sysCreds []download.Credentials) {
	s.usenet = &usenetBackend{users: users, sysCreds: sysCreds}
}

type nzbByteStore interface {
	GetBytes(ctx context.Context, key string) ([]byte, error)
}

// nzb reads the release NZB from Postgres first (written synchronously, so no
// fresh-write object-store listing lag), falling back to the object store.
func (u *usenetBackend) nzb(ctx context.Context, infoHash, nzbKey string, store nzbByteStore) ([]byte, bool) {
	if u.users != nil {
		if data, ok := u.users.GetJobNZB(ctx, infoHash); ok && len(data) > 0 {
			return data, true
		}
	}
	data, err := store.GetBytes(ctx, nzbKey)
	return data, err == nil && len(data) > 0
}

// serveCached serves the release from the cache once it has finished downloading.
// A usenet /nzb/ link stays valid ~24h, but the job NZB is deleted on completion,
// so without this a seek (new connection) after caching would 404. Serving from
// cache keeps the same link working and is faster than live usenet. Returns true
// when it handled the request.
func (s *Server) serveCached(w http.ResponseWriter, r *http.Request, infoHash string) bool {
	node := s.nodeFor(r.Context(), infoHash)
	data, err := s.store.GetBytesNode(r.Context(), node, manifest.Path(infoHash))
	if err != nil || len(data) == 0 {
		return false
	}
	_, _, files := manifest.Meta(data)
	best, bestSize := -1, int64(-1)
	for i, f := range files {
		if video.IsVideo(f.Name) && f.Size > bestSize {
			best, bestSize = i, f.Size
		}
	}
	if best < 0 {
		return false
	}
	f := files[best]
	key := manifest.ResolveKey(infoHash, best, f.Key, f.Name)
	q := r.URL.Query()
	q.Set("ih", infoHash)
	r.URL.RawQuery = q.Encode()
	switch {
	case r.Method == http.MethodHead:
		s.serveHead(w, r, key, f.Enc)
	case f.Enc:
		s.serveFileEnc(w, r, key)
	default:
		s.serveFile(w, r, key)
	}
	return true
}

func (s *Server) serveUsenetStream(w http.ResponseWriter, r *http.Request, nzbKey, userID string) {
	if s.usenetBlocked(userID) {
		httpError(w, 503, "usenet is temporarily disabled, it will be back soon")
		return
	}
	u := s.usenet
	if u == nil {
		httpError(w, 503, "usenet streaming unavailable")
		return
	}
	infoHash := strings.TrimSuffix(strings.TrimPrefix(nzbKey, "nzb/"), ".nzb")
	if infoHash == "" {
		httpError(w, 503, "usenet streaming unavailable")
		return
	}
	if s.serveCached(w, r, infoHash) {
		return
	}
	data, ok := u.nzb(r.Context(), infoHash, nzbKey, s.store)
	if !ok {
		httpError(w, 404, "nzb not found")
		return
	}
	parsed, err := nzb.ParseBytes(data)
	if err != nil {
		httpError(w, 422, "invalid nzb")
		return
	}
	creds := u.creds(r.Context(), userID)
	if len(creds) == 0 {
		httpError(w, 403, "no usenet provider configured")
		return
	}

	pools, release, err := download.AcquireSharedMulti(creds)
	if err != nil {
		httpError(w, 503, "usenet provider unavailable")
		return
	}
	defer release()

	vCtx, vCancel := context.WithTimeout(r.Context(), usenetVerifyTimeout)
	playable := true
	if r.Method == http.MethodHead {
		playable = download.VerifyHeader(vCtx, pools, parsed)
	} else {
		playable = download.VerifyPlayable(vCtx, pools, parsed)
	}
	vCancel()
	if !playable {
		httpError(w, 409, "release incomplete (missing articles)")
		return
	}

	if s.nuvio != nil && s.nuvio.serve(s, w, r, infoHash, data, creds) {
		return
	}

	if !download.CensusRelease(r.Context(), pools, parsed).Streamable() {
		httpError(w, 409, "release too damaged to stream")
		return
	}

	reader, total, err := download.OpenStream(r.Context(), pools, parsed)
	if err != nil || total <= 0 {
		httpError(w, 409, "release is not streamable")
		return
	}
	s.attachRepair(reader, parsed, infoHash, creds)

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
	h := w.Header()
	h.Set("Content-Type", usenetContentType(nzbKey))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	s.recordView(r, infoHash+"/")
	w.WriteHeader(status)
	streamCopy(w, io.NewSectionReader(reader, start, end-start+1))
}

func usenetContentType(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".mp4") {
		return "video/mp4"
	}
	return "video/x-matroska"
}

func (u *usenetBackend) creds(ctx context.Context, userID string) []download.Credentials {
	// Use every provider the user configured so streaming gets the same multi-
	// provider fallback as downloading; the legacy single-credential row is the
	// fallback for accounts set up before the providers table.
	if ps, err := u.users.EnabledUsenetProviders(ctx, userID); err == nil && len(ps) > 0 {
		out := make([]download.Credentials, 0, len(ps))
		for _, p := range ps {
			out = append(out, download.Credentials{Host: p.Host, Port: p.Port, Username: p.Username, Password: p.Password, SSL: p.SSL, MaxConns: p.MaxConns})
		}
		return out
	}
	if c, err := u.users.GetUsenetCreds(ctx, userID); err == nil && c.Host != "" {
		return []download.Credentials{{Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, SSL: c.SSL, MaxConns: c.MaxConns}}
	}
	if usr, err := u.users.GetByID(ctx, userID); err == nil && usr != nil {
		if p, ok := plans.Get(usr.PlanID); ok && p.SystemUsenet {
			return u.sysCreds
		}
	}
	return nil
}
