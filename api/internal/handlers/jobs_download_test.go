package handlers

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/jobs"
)

func TestJobDownloadMintsTokenedLink(t *testing.T) {
	job := &jobs.Job{ID: "j1", UserID: "u1", InfoHash: testHash, Status: jobs.StatusComplete,
		Files: []jobs.File{{Name: "movie.mkv", Size: 100}}}
	s := newTestServer(&fakeRepo{toGet: job}, &fakeStore{}, &fakePub{}, 0)

	r := httptest.NewRequest("GET", "/api/jobs/j1/download/0", nil)
	r.SetPathValue("id", "j1")
	r.SetPathValue("idx", "0")
	r = r.WithContext(context.WithValue(r.Context(), middleware.UserContextKey, &auth.User{ID: "u1"}))
	w := httptest.NewRecorder()

	s.jobDownload(w, r)

	if w.Code != 307 {
		t.Fatalf("status = %d, want 307", w.Code)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "dl=1") || !strings.Contains(loc, "dt=") {
		t.Fatalf("location missing dl/dt token: %s", loc)
	}
}

func TestJobDownloadNotOwner(t *testing.T) {
	job := &jobs.Job{ID: "j1", UserID: "owner", Status: jobs.StatusComplete, Files: []jobs.File{{Name: "a"}}}
	s := newTestServer(&fakeRepo{toGet: job}, &fakeStore{}, &fakePub{}, 0)
	r := httptest.NewRequest("GET", "/api/jobs/j1/download/0", nil)
	r.SetPathValue("id", "j1")
	r.SetPathValue("idx", "0")
	r = r.WithContext(context.WithValue(r.Context(), middleware.UserContextKey, &auth.User{ID: "u1"}))
	w := httptest.NewRecorder()
	s.jobDownload(w, r)
	if w.Code != 404 {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestJobDownloadBadIndex(t *testing.T) {
	job := &jobs.Job{ID: "j1", UserID: "u1", Status: jobs.StatusComplete, Files: []jobs.File{{Name: "a"}}}
	s := newTestServer(&fakeRepo{toGet: job}, &fakeStore{}, &fakePub{}, 0)
	r := httptest.NewRequest("GET", "/api/jobs/j1/download/9", nil)
	r.SetPathValue("id", "j1")
	r.SetPathValue("idx", "9")
	r = r.WithContext(context.WithValue(r.Context(), middleware.UserContextKey, &auth.User{ID: "u1"}))
	w := httptest.NewRecorder()
	s.jobDownload(w, r)
	if w.Code != 404 {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}
