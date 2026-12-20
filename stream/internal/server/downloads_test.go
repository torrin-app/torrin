package server

import (
	"context"
	"testing"
	"time"
)

type fakeDLTokens struct {
	ok  bool
	err error
}

func (f fakeDLTokens) TouchDownloadLink(context.Context, string, time.Duration, time.Duration) (bool, error) {
	return f.ok, f.err
}

const dlTarget = "/hash/file_0/movie.mkv?expires=9999999999&sig=ok&dt=tok"

func TestServeRejectsIdleDownloadToken(t *testing.T) {
	srv := New(&fakeStorage{data: []byte("hello world"), valid: true}, "*", "", nil)
	srv.SetDownloadTokens(fakeDLTokens{ok: false})
	if w := do(srv, "GET", dlTarget, nil); w.Code != 403 {
		t.Fatalf("idle token: status = %d, want 403", w.Code)
	}
}

func TestServeAllowsActiveDownloadToken(t *testing.T) {
	srv := New(&fakeStorage{data: []byte("hello world"), valid: true}, "*", "", nil)
	srv.SetDownloadTokens(fakeDLTokens{ok: true})
	if w := do(srv, "GET", dlTarget, nil); w.Code != 200 {
		t.Fatalf("active token: status = %d, want 200", w.Code)
	}
}

func TestServeDownloadTokenFailsOpenOnDBError(t *testing.T) {
	srv := New(&fakeStorage{data: []byte("hello world"), valid: true}, "*", "", nil)
	srv.SetDownloadTokens(fakeDLTokens{ok: false, err: context.DeadlineExceeded})
	if w := do(srv, "GET", dlTarget, nil); w.Code != 200 {
		t.Fatalf("db error should not block: status = %d, want 200", w.Code)
	}
}
