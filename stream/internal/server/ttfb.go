package server

import (
	"log/slog"
	"net/http"
	"time"
)

// ttfbWriter records the time from request receipt to the first byte written,
// so a cold cross-node pull (slow first byte) is visible against a warm local
// cache serve. It preserves Flush so range streaming still flushes progressively.
type ttfbWriter struct {
	http.ResponseWriter
	start   time.Time
	ttfb    time.Duration
	status  int
	written int64
}

func (w *ttfbWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *ttfbWriter) Write(b []byte) (int, error) {
	if w.ttfb == 0 {
		w.ttfb = time.Since(w.start)
	}
	n, err := w.ResponseWriter.Write(b)
	w.written += int64(n)
	return n, err
}

func (w *ttfbWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logTTFB(r *http.Request, w *ttfbWriter) {
	if w.written == 0 {
		return
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	slog.Info("stream ttfb",
		"ih", r.URL.Query().Get("ih"),
		"node", s.nodeFromReq(r),
		"usenet", r.URL.Query().Get("usenet") == "1",
		"ranged", r.Header.Get("Range") != "",
		"status", status,
		"ttfb_ms", w.ttfb.Milliseconds(),
		"bytes", w.written,
	)
}
