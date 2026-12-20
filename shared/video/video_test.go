package video

import "testing"

func TestIsVideo(t *testing.T) {
	for _, name := range []string{"movie.mkv", "x.MP4", "disc/BDMV/STREAM/00800.m2ts", "clip.mts", "a.m2t"} {
		if !IsVideo(name) {
			t.Errorf("IsVideo(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"movie.par2", "readme.nfo", "x.rar", "sub.srt"} {
		if IsVideo(name) {
			t.Errorf("IsVideo(%q) = true, want false", name)
		}
	}
	if ct := ContentType("00800.m2ts"); ct != "video/mp2t" {
		t.Errorf("ContentType(.m2ts) = %q, want video/mp2t", ct)
	}
}

func TestResolveName(t *testing.T) {
	real := map[int64]string{100: "Apex (2026) 1080p.mkv", 200: "S01E02.mkv"}
	cases := []struct {
		name    string
		in      string
		size    int64
		single  bool
		release string
		want    string
	}{
		{"already video kept", "movie.mkv", 999, false, "Rel", "movie.mkv"},
		{"obfuscated matched by size", "0c4b7850", 100, false, "Rel", "Apex (2026) 1080p.mkv"},
		{"obfuscated single fallback to release+ext", "abcd1234", 55, true, "The Movie 2026", "The Movie 2026.mkv"},
		{"obfuscated single release already has ext", "abcd1234", 55, true, "The Movie.mkv", "The Movie.mkv"},
		{"obfuscated multi no match kept", "deadbeef", 77, false, "Rel", "deadbeef"},
	}
	for _, c := range cases {
		if got := ResolveName(c.in, c.size, real, c.single, c.release); got != c.want {
			t.Errorf("%s: ResolveName = %q, want %q", c.name, got, c.want)
		}
	}
}
