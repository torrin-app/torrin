package server

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestTTFBWriterRecordsFirstByteOnly(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &ttfbWriter{ResponseWriter: rec, start: time.Now().Add(-5 * time.Millisecond)}
	w.WriteHeader(206)
	if w.ttfb != 0 {
		t.Fatal("ttfb set before any write")
	}
	if n, _ := w.Write([]byte("hello")); n != 5 {
		t.Fatalf("write n=%d", n)
	}
	first := w.ttfb
	if first <= 0 {
		t.Fatal("ttfb not recorded on first write")
	}
	w.Write([]byte("world"))
	if w.ttfb != first {
		t.Fatal("ttfb must only capture the first write")
	}
	if w.written != 10 {
		t.Fatalf("written=%d want 10", w.written)
	}
	if w.status != 206 {
		t.Fatalf("status=%d want 206", w.status)
	}
}
