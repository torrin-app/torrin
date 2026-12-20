package nuvio

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenSendsBearerAndParsesSession(t *testing.T) {
	var gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		json.NewEncoder(w).Encode(Session{ID: "abc", Path: "/stream/abc/v.mp4", Filename: "v.mp4", Size: 42})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok123")
	idx := 2
	s, err := c.Open(context.Background(), "http://nzb", []string{"nntps://u:p@h:563/40"}, DefaultConfig(), Selection{FileIdx: &idx}, "scope1")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok123" {
		t.Errorf("auth = %q", gotAuth)
	}
	if s.Size != 42 || s.Path != "/stream/abc/v.mp4" {
		t.Errorf("session = %+v", *s)
	}
	if c.StreamURL(s) != srv.URL+"/stream/abc/v.mp4" {
		t.Errorf("stream url = %q", c.StreamURL(s))
	}
	if !strings.Contains(gotBody, `"fileIdx":2`) || !strings.Contains(gotBody, `"profile":"throughput"`) {
		t.Errorf("body = %s", gotBody)
	}
}

func TestOpenRejectsEmptyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Session{ID: "abc"})
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "t").Open(context.Background(), "u", nil, DefaultConfig(), Selection{}, ""); err == nil {
		t.Fatal("want error on empty path")
	}
}

func TestOpenNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "t").Open(context.Background(), "u", nil, DefaultConfig(), Selection{}, ""); err == nil {
		t.Fatal("want error on non-200")
	}
}
