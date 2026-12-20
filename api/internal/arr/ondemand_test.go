package arr

import (
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

func TestStubFilesVideoOnlyWithSummedSizes(t *testing.T) {
	n := &nzb.NZB{Files: []nzb.File{
		{Filename: "Movie.2024.1080p.mkv", Segments: []nzb.Segment{{Bytes: 100}, {Bytes: 200}}},
		{Filename: "movie.nfo", Segments: []nzb.Segment{{Bytes: 5}}},
		{Filename: "subs/extra.mkv", Segments: []nzb.Segment{{Bytes: 10}}},
	}}
	files := stubFiles(n)
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2 (nfo skipped)", len(files))
	}
	if files[0].Name != "Movie.2024.1080p.mkv" || files[0].Size != 300 {
		t.Fatalf("file0 = %q %d, want Movie.2024.1080p.mkv 300", files[0].Name, files[0].Size)
	}
	if files[1].Name != "extra.mkv" || files[1].Size != 10 {
		t.Fatalf("file1 = %q %d, want extra.mkv 10 (basename)", files[1].Name, files[1].Size)
	}
	if files[0].Index != 0 || files[1].Index != 1 {
		t.Fatalf("indexes = %d,%d want 0,1", files[0].Index, files[1].Index)
	}
}

func TestStubFilesNoVideoReturnsNil(t *testing.T) {
	n := &nzb.NZB{Files: []nzb.File{{Filename: "readme.txt", Segments: []nzb.Segment{{Bytes: 1}}}}}
	if got := stubFiles(n); got != nil {
		t.Fatalf("no video should yield nil, got %v", got)
	}
}
