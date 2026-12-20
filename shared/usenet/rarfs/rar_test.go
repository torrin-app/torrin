package rarfs

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type bytesVolume []byte

func (b bytesVolume) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(b)) {
		return 0, io.EOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (b bytesVolume) Size() (int64, error) { return int64(len(b)), nil }

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadVols(t *testing.T, names ...string) []NamedVolume {
	t.Helper()
	vols := make([]NamedVolume, len(names))
	for i, n := range names {
		vols[i] = NamedVolume{Name: filepath.Base(n), Volume: bytesVolume(mustRead(t, n))}
	}
	return vols
}

func findEntry(t *testing.T, a *Archive, name string) Entry {
	t.Helper()
	for _, e := range a.Entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("entry %q not found; got %+v", name, a.Entries)
	return Entry{}
}

func readAllEntry(t *testing.T, a *Archive, name string) []byte {
	t.Helper()
	rc, err := a.Open(name)
	if err != nil {
		t.Fatalf("open %q: %v", name, err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %q: %v", name, err)
	}
	return got
}

func assertPayload(t *testing.T, a *Archive, name string, want []byte) {
	t.Helper()
	e := findEntry(t, a, name)
	if e.Size != int64(len(want)) {
		t.Fatalf("size = %d, want %d", e.Size, len(want))
	}
	got := readAllEntry(t, a, name)
	if !bytes.Equal(got, want) {
		t.Fatalf("inner bytes differ from payload")
	}
}

func TestRar5StoreSingle(t *testing.T) {
	want := mustRead(t, "testdata/video.mkv")
	a, err := Open(loadVols(t, "testdata/store5_single.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if !findEntry(t, a, "video.mkv").Streamable {
		t.Fatal("store method must be streamable")
	}
	assertPayload(t, a, "video.mkv", want)
}

func TestRar5StoreMultiVolume(t *testing.T) {
	want := mustRead(t, "testdata/video.mkv")
	a, err := Open(loadVols(t, "testdata/store5_multi.part1.rar", "testdata/store5_multi.part2.rar", "testdata/store5_multi.part3.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if !findEntry(t, a, "video.mkv").Streamable {
		t.Fatal("store method must be streamable")
	}
	assertPayload(t, a, "video.mkv", want)
}

func TestRar5UnknownSizeMultiVolume(t *testing.T) {
	want := mustRead(t, "testdata/video.mkv")
	a, err := Open(loadVols(t, "testdata/store5_stdin.part1.rar", "testdata/store5_stdin.part2.rar", "testdata/store5_stdin.part3.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if !findEntry(t, a, "CAKES/video.mkv").Streamable {
		t.Fatal("store method must be streamable")
	}
	assertPayload(t, a, "CAKES/video.mkv", want)
}

func TestRar5CompressedNotStreamable(t *testing.T) {
	a, err := Open(loadVols(t, "testdata/comp5.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if findEntry(t, a, "video.mkv").Streamable {
		t.Fatal("compressed method must not be flagged streamable")
	}
}

func TestRar4StoreSingle(t *testing.T) {
	want := mustRead(t, "testdata/video.mkv")
	a, err := Open(loadVols(t, "testdata/store4_single.rar"))
	if err != nil {
		t.Fatal(err)
	}
	if !findEntry(t, a, "video.mkv").Streamable {
		t.Fatal("rar4 store method must be streamable")
	}
	assertPayload(t, a, "video.mkv", want)
}

func TestSeekRandomAccess(t *testing.T) {
	want := mustRead(t, "testdata/video.mkv")
	a, err := Open(loadVols(t, "testdata/store5_multi.part1.rar", "testdata/store5_multi.part2.rar", "testdata/store5_multi.part3.rar"))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := a.Open("video.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	for _, off := range []int64{0, 1, 11999, 12000, 12001, 20000, 29999} {
		if _, err := rc.Seek(off, io.SeekStart); err != nil {
			t.Fatalf("seek(%d): %v", off, err)
		}
		buf := make([]byte, 64)
		n, err := io.ReadFull(rc, buf)
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			t.Fatalf("read at %d: %v", off, err)
		}
		if !bytes.Equal(buf[:n], want[off:off+int64(n)]) {
			t.Fatalf("read at %d mismatch", off)
		}
	}
}

type countingVolume struct {
	Volume
	n *int64
}

func (c countingVolume) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.Volume.ReadAt(p, off)
	*c.n += int64(n)
	return n, err
}

func TestSeekIsTrueSeekNotReadFromStart(t *testing.T) {
	var read int64
	names := []string{"testdata/store5_multi.part1.rar", "testdata/store5_multi.part2.rar", "testdata/store5_multi.part3.rar"}
	vols := make([]NamedVolume, len(names))
	for i, n := range names {
		vols[i] = NamedVolume{Name: filepath.Base(n), Volume: countingVolume{Volume: bytesVolume(mustRead(t, n)), n: &read}}
	}
	a, err := Open(vols)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := a.Open("video.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	read = 0
	const off = 24000
	if _, err := rc.Seek(off, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(rc, make([]byte, 64)); err != nil && err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
	if read >= off {
		t.Fatalf("seek to %d read %d volume bytes; looks like read-from-start, not a true seek", off, read)
	}
}

func TestRar5MultiVolumeNestedDirSizing(t *testing.T) {
	a, err := Open(loadVols(t, "testdata/out.part1.rar", "testdata/out.part2.rar", "testdata/out.part3.rar"))
	if err != nil {
		t.Fatal(err)
	}
	var name string
	for _, e := range a.Entries {
		if strings.HasSuffix(e.Name, "video.bin") {
			name = e.Name
			if e.Size != 120000 {
				t.Fatalf("size = %d, want 120000", e.Size)
			}
			if !e.Streamable {
				t.Fatal("stored entry must be streamable")
			}
		}
	}
	if name == "" {
		t.Fatalf("video.bin entry not found; got %+v", a.Entries)
	}
	got := readAllEntry(t, a, name)
	if len(got) != 120000 {
		t.Fatalf("read %d bytes, want 120000", len(got))
	}
}
