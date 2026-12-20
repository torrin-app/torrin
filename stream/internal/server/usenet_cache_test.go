package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/torrin-app/torrin/shared/manifest"
)

func TestServeCachedServesCachedRelease(t *testing.T) {
	ih := strings.Repeat("a", 40)
	mf, err := manifest.Manifest{InfoHash: ih, Name: "x", Files: []manifest.File{
		{FileName: "movie.mkv", DirectURL: "blobs/b_x", FileSize: 100},
	}}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&fakeStorage{manifestJSON: mf, data: []byte("blobbytes!!"), valid: true}, "*", "", nil)
	r := httptest.NewRequest(http.MethodGet, "/nzb/"+ih+".nzb", nil)
	r.Header.Set("Range", "bytes=0-9")
	w := httptest.NewRecorder()
	if !srv.serveCached(w, r, ih) {
		t.Fatal("serveCached should handle a cached release so the /nzb/ link survives caching")
	}
	if w.Code != http.StatusPartialContent && w.Code != http.StatusOK {
		t.Errorf("status = %d", w.Code)
	}
}

func TestServeCachedMissFallsThrough(t *testing.T) {
	ih := strings.Repeat("b", 40)
	srv := New(&fakeStorage{}, "*", "", nil) // no manifest = not cached yet
	r := httptest.NewRequest(http.MethodGet, "/nzb/"+ih+".nzb", nil)
	if srv.serveCached(httptest.NewRecorder(), r, ih) {
		t.Error("serveCached must return false when not cached, so live usenet streaming still runs")
	}
}
