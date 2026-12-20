package handlers

import "testing"

func TestNormReleaseMatchesSameRelease(t *testing.T) {
	// A grabbed job name and the indexer result title for the same release must
	// normalize equal so the result is flagged cached (not shown as a duplicate).
	job := "Futurama.S01E02.The.Series.Has.Landed.1080p.DSNP.WEB-DL.AAC2.0.H.264-OldT"
	title := "Futurama S01E02 The Series Has Landed 1080p DSNP WEB-DL AAC2.0 H.264-OldT"
	if normRelease(job) != normRelease(title) {
		t.Errorf("same release must match: %q vs %q", normRelease(job), normRelease(title))
	}
	// A different release of the same episode must NOT collapse (it is not cached).
	other := "Futurama.S01E02.The.Series.Has.Landed.720p.WEB-DL.x264-GROUP"
	if normRelease(job) == normRelease(other) {
		t.Error("distinct releases must not normalize equal")
	}
	if normRelease("") != "" {
		t.Error("empty stays empty")
	}
}
