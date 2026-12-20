package rdapi

import (
	"net/url"
	"testing"

	"github.com/torrin-app/torrin/shared/jobs"
)

func TestExtractHash(t *testing.T) {
	h := "0123456789abcdef0123456789abcdef01234567"
	if got := extractHash("magnet:?xt=urn:btih:" + h + "&dn=x"); got != h {
		t.Errorf("got %q", got)
	}
	if extractHash("magnet:?xt=urn:btih:short") != "" {
		t.Error("invalid should be empty")
	}
}

func TestIsValidKey(t *testing.T) {
	good := "0123456789abcdef0123456789abcdef01234567/file_0/Movie.mkv"
	if !isValidKey(good) {
		t.Error("valid key rejected")
	}
	for _, bad := range []string{
		"0123456789abcdef0123456789abcdef01234567/manifest.json",
		"../../etc/passwd",
		"0123456789abcdef0123456789abcdef01234567/file_0/../x",
		"deadbeef/file_0/x.mkv",
	} {
		if isValidKey(bad) {
			t.Errorf("bad key accepted: %q", bad)
		}
	}
}

func TestMapStatus(t *testing.T) {
	cases := map[jobs.Status]string{
		jobs.StatusComplete: "downloaded", jobs.StatusDownloading: "downloading",
		jobs.StatusProcessing: "downloading", jobs.StatusPublishing: "uploading",
		jobs.StatusSeeding: "downloaded",
		jobs.StatusFailed:  "error",
		jobs.StatusPending: "magnet_conversion", jobs.StatusQueued: "queued",
	}
	for in, want := range cases {
		if got := mapStatus(in); got != want {
			t.Errorf("mapStatus(%s)=%q want %q", in, got, want)
		}
	}
}

func TestRDPageRange(t *testing.T) {
	v := func(s string) url.Values { q, _ := url.ParseQuery(s); return q }
	cases := []struct {
		name       string
		query      string
		total      int
		start, end int
	}{
		{"default limit caps first page", "", 250, 0, 100},
		{"page 2 offsets by limit", "page=2&limit=100", 250, 100, 200},
		{"page 3 partial tail", "page=3&limit=100", 250, 200, 250},
		{"explicit offset", "offset=120&limit=50", 250, 120, 170},
		{"limit over cap clamps", "limit=99999", 6000, 0, 5000},
		{"page past end is empty", "page=9&limit=100", 250, 250, 250},
		{"custom limit", "limit=10", 55, 0, 10},
	}
	for _, c := range cases {
		s, e := rdPageRange(v(c.query), c.total)
		if s != c.start || e != c.end {
			t.Errorf("%s: got (%d,%d), want (%d,%d)", c.name, s, e, c.start, c.end)
		}
	}
}
