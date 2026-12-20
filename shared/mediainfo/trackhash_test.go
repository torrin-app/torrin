package mediainfo

import (
	"context"
	"testing"
)

func TestParseFFmpegHash(t *testing.T) {
	if got := parseFFmpegHash([]byte("MD5=fcc003cf03cbc61c8cb358ef\n")); got != "fcc003cf03cbc61c8cb358ef" {
		t.Errorf("got %q", got)
	}
	if got := parseFFmpegHash([]byte("  deadbeef  ")); got != "deadbeef" {
		t.Errorf("no-prefix got %q", got)
	}
}

func TestVideoFingerprintBadInput(t *testing.T) {
	if _, err := VideoFingerprint(context.Background(), "/nonexistent/does-not-exist.mkv", 3600); err == nil {
		t.Error("want error for a missing input")
	}
}
