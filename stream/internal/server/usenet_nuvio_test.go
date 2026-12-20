package server

import (
	"io"
	"net/http"
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/download"
)

func TestCredsToServers(t *testing.T) {
	got := credsToServers([]download.Credentials{
		{Host: "news.newshosting.com", Port: 563, Username: "user", Password: "p@ss:24", SSL: true, MaxConns: 40},
		{Host: "plain.example", Port: 119, Username: "u2", Password: "pw", SSL: false, MaxConns: 0},
	})
	want := []string{
		"nntps://user:p%40ss%3A24@news.newshosting.com:563/40",
		"nntp://u2:pw@plain.example:119/20",
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("server[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNZBFeedServesThenExpires(t *testing.T) {
	f, err := newNZBFeed()
	if err != nil {
		t.Fatal(err)
	}
	url, done := f.put([]byte("NZBDATA"))

	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "NZBDATA" {
		t.Errorf("body = %q", b)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-nzb" {
		t.Errorf("content-type = %q", ct)
	}

	done()
	resp2, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("after done, status = %d, want 404", resp2.StatusCode)
	}
}
