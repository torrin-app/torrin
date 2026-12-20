package sevenzip

import (
	"bytes"
	"os"
	"testing"
)

func largestVideo(a *Archive) *Entry {
	var best *Entry
	for i := range a.Entries {
		e := &a.Entries[i]
		if !e.Copy {
			continue
		}
		if best == nil || e.Size > best.Size {
			best = e
		}
	}
	return best
}

func TestOpenSingleFileStore(t *testing.T) {
	assertFindsVideo(t, "testdata/store.7z")
}

func TestOpenMultiFileStore(t *testing.T) {
	assertFindsVideo(t, "testdata/multi.7z")
}

func assertFindsVideo(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/video.mkv")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	e := largestVideo(a)
	if e == nil {
		t.Fatalf("no copy-stored entry found in %d entries: %+v", len(a.Entries), a.Entries)
	}
	if e.Size != int64(len(want)) {
		t.Fatalf("size = %d, want %d", e.Size, len(want))
	}
	got := make([]byte, e.Size)
	if _, err := bytes.NewReader(raw).ReadAt(got, e.Offset); err != nil {
		t.Fatalf("ReadAt(off=%d): %v", e.Offset, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("bytes at offset %d do not match video.mkv", e.Offset)
	}
}
