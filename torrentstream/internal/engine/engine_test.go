package engine

import "testing"

func TestContentType(t *testing.T) {
	cases := map[string]string{
		"Movie.Name.mkv": "video/x-matroska",
		"x.MP4":          "video/mp4",
		"a.m4v":          "video/mp4",
		"b.avi":          "video/x-msvideo",
		"c.mov":          "video/quicktime",
		"d.ts":           "video/mp2t",
		"e.webm":         "video/webm",
		"notes.nfo":      "application/octet-stream",
		"noext":          "application/octet-stream",
	}
	for name, want := range cases {
		if got := contentType(name); got != want {
			t.Errorf("contentType(%q) = %q, want %q", name, got, want)
		}
	}
}
