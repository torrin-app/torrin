package indexer

import "testing"

func TestPickSource(t *testing.T) {
	a := &Client{baseURL: "https://api.althub.co.za"}
	b := &Client{baseURL: "https://nzbplanet.net"}
	sources := []Source{{ID: "sys", Client: a}, {ID: "x", Client: b}}

	if PickSource(sources, "x", "") != b {
		t.Error("should match by source id")
	}
	if PickSource(sources, "nope", "https://api.althub.co.za/getnzb/1.nzb") != a {
		t.Error("should match by nzb url host")
	}
	if PickSource([]Source{{ID: "only", Client: a}}, "nope", "") != a {
		t.Error("should fall back to the sole source")
	}
	if PickSource(sources, "nope", "") != nil {
		t.Error("unknown source with multiple configured should be nil")
	}
}

func TestParseIndexerError(t *testing.T) {
	xmlErr := []byte(`<?xml version="1.0"?><error code="500" description="Daily account request limit reached"/>`)
	if got := parseIndexerError(xmlErr); got != "Daily account request limit reached" {
		t.Errorf("newznab xml error: got %q", got)
	}
	jsonErr := []byte(`{"error":{"code":"daily_limit_reached","message":"daily download limit reached (5)"}}`)
	if got := parseIndexerError(jsonErr); got != "daily download limit reached (5)" {
		t.Errorf("json error: got %q", got)
	}
	validNZB := []byte(`<?xml version="1.0"?><nzb><file subject="x"></file></nzb>`)
	if got := parseIndexerError(validNZB); got != "" {
		t.Errorf("a valid nzb must not look like an error, got %q", got)
	}
}

func TestDownloadNotFound(t *testing.T) {
	_, notFound, _, err := Download(nil, DownloadRequest{Source: "x"})
	if !notFound || err == nil {
		t.Errorf("no sources should report notFound, got notFound=%v err=%v", notFound, err)
	}
}
