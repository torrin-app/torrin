package server

import (
	"testing"

	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/mediainfo"
)

func TestWarmHeadLen(t *testing.T) {
	// ~15 Mbps for 15s = 15_000_000/8*15 ≈ 28 MB, within clamps.
	got := warmHeadLen(jobs.File{Size: 10 << 30, MediaInfo: &mediainfo.Info{Bitrate: 15_000_000}})
	if want := int64(15_000_000 / 8 * warmSeconds); got != want {
		t.Fatalf("bitrate head = %d, want %d", got, want)
	}
	// No bitrate falls back to the floor.
	if got := warmHeadLen(jobs.File{Size: 10 << 30}); got != warmHeadMin {
		t.Fatalf("no-bitrate head = %d, want floor %d", got, warmHeadMin)
	}
	// Absurd bitrate is capped.
	if got := warmHeadLen(jobs.File{Size: 100 << 30, MediaInfo: &mediainfo.Info{Bitrate: 10_000_000_000}}); got != warmHeadMax {
		t.Fatalf("huge head = %d, want cap %d", got, warmHeadMax)
	}
	// Head never exceeds a tiny file.
	if got := warmHeadLen(jobs.File{Size: 1 << 20, MediaInfo: &mediainfo.Info{Bitrate: 15_000_000}}); got != 1<<20 {
		t.Fatalf("tiny-file head = %d, want file size %d", got, 1<<20)
	}
}

func TestIsMP4(t *testing.T) {
	for _, n := range []string{"a.mp4", "A.M4V", "clip.mov"} {
		if !isMP4(n) {
			t.Fatalf("%s should be mp4-family", n)
		}
	}
	if isMP4("show.mkv") {
		t.Fatal("mkv is not mp4-family")
	}
}
