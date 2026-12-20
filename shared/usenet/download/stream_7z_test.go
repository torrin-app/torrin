package download

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/decoder"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/sevenzip"
)

func memPart(data []byte, chunk int) *FileReaderAt {
	var segs []nzb.Segment
	for i, off := 0, 0; off < len(data); i, off = i+1, off+chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		segs = append(segs, nzb.Segment{Number: i + 1, Bytes: int64(end - off)})
	}
	f := nzb.File{Segments: segs}
	return newReaderAt(context.Background(), f, func(_ context.Context, s nzb.Segment) (*decoder.YencResult, error) {
		off := (s.Number - 1) * chunk
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		return &decoder.YencResult{Begin: int64(off) + 1, Data: append([]byte(nil), data[off:end]...)}, nil
	})
}

func read7zVideo(t *testing.T, parts []*FileReaderAt) []byte {
	t.Helper()
	ra, err := newConcat(parts)
	if err != nil {
		t.Fatal(err)
	}
	arc, err := sevenzip.Open(ra, ra.total)
	if err != nil {
		t.Fatalf("sevenzip open: %v", err)
	}
	e := pick7z(arc)
	if e == nil {
		t.Fatal("no streamable video located in 7z")
	}
	got := make([]byte, e.Size)
	if _, err := io.ReadFull(io.NewSectionReader(ra, e.Offset, e.Size), got); err != nil {
		t.Fatalf("read video range: %v", err)
	}
	return got
}

func TestOpen7zSingleAndSplitConcat(t *testing.T) {
	raw, err := os.ReadFile("../sevenzip/testdata/store.7z")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../sevenzip/testdata/video.mkv")
	if err != nil {
		t.Fatal(err)
	}

	single := read7zVideo(t, []*FileReaderAt{memPart(raw, 700)})
	if !bytes.Equal(single, want) {
		t.Fatal("single-file 7z: streamed bytes do not match video.mkv")
	}

	half := len(raw) / 2
	split := read7zVideo(t, []*FileReaderAt{memPart(raw[:half], 512), memPart(raw[half:], 512)})
	if !bytes.Equal(split, want) {
		t.Fatal("split .7z.001/.002 concat: streamed bytes do not match video.mkv")
	}
}

func TestClassify7z(t *testing.T) {
	n := &nzb.NZB{Files: []nzb.File{{Subject: "Some.Release.2026.7z", Segments: []nzb.Segment{{Number: 1, Bytes: 10}}}}}
	if k, _ := Classify(n); k != Kind7z {
		t.Fatalf("Classify = %v, want Kind7z", k)
	}
	split := &nzb.NZB{Files: []nzb.File{
		{Subject: "rel.7z.002", Segments: []nzb.Segment{{Number: 1, Bytes: 10}}},
		{Subject: "rel.7z.001", Segments: []nzb.Segment{{Number: 1, Bytes: 10}}},
	}}
	if k, _ := Classify(split); k != Kind7z {
		t.Fatalf("Classify split = %v, want Kind7z", k)
	}
}
