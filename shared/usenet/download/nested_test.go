package download

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/rarfs"
)

type memVol []byte

func (m memVol) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, io.EOF
	}
	n := copy(p, m[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
func (m memVol) Size() (int64, error) { return int64(len(m)), nil }

func TestNestedRarPrefersInnerOverSample(t *testing.T) {
	want, err := os.ReadFile("testdata/video.mkv")
	if err != nil {
		t.Fatal(err)
	}
	var vols []rarfs.NamedVolume
	for _, f := range []string{"testdata/nested_outer.part1.rar", "testdata/nested_outer.part2.rar"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		vols = append(vols, rarfs.NamedVolume{Name: filepath.Base(f), Volume: memVol(b)})
	}
	ra, size, err := openArchiveVols(vols)
	if err != nil {
		t.Fatalf("openArchiveVols: %v", err)
	}
	if size != int64(len(want)) {
		t.Fatalf("size=%d, want %d (must recurse to the inner mkv, not the loose sample)", size, len(want))
	}
	got := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(ra, 0, size), got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("nested mkv bytes differ from payload")
	}
}
