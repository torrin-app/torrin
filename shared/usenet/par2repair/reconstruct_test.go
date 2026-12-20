package par2repair

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	turbo "github.com/javi11/gopar-turbo/par2"
	"github.com/torrin-app/torrin/shared/usenet/par2"
)

// TestReconstructRealPar2 generates a genuine par2 set, parses it with our own
// parser, damages some slices, reconstructs them, and byte-compares to the
// original. It proves the parser, the slice checksums, and the Reed-Solomon
// solve all agree with a real par2 encoder end to end.
func TestReconstructRealPar2(t *testing.T) {
	dir := t.TempDir()
	content := make([]byte, 1000)
	for i := range content {
		content[i] = byte(i*7 + 3)
	}
	cf := filepath.Join(dir, "movie.bin")
	if err := os.WriteFile(cf, content, 0o644); err != nil {
		t.Fatal(err)
	}

	parPath := filepath.Join(dir, "movie.par2")
	if err := turbo.Create(parPath, []string{cf}, turbo.CreateOptions{SliceByteCount: 100, NumParityShards: 6}); err != nil {
		t.Fatalf("par2 create: %v", err)
	}

	matches, _ := filepath.Glob(filepath.Join(dir, "*.par2"))
	var blob []byte
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		blob = append(blob, b...)
	}

	set := par2.Parse(blob)
	if set == nil {
		t.Fatal("Parse returned nil for a real par2 set")
	}
	if set.SliceSize != 100 {
		t.Fatalf("slice size = %d, want 100", set.SliceSize)
	}
	set.FileLengths(blob)
	recs := par2.RecoverySlices(blob, true)
	if len(recs) < 3 {
		t.Fatalf("got %d recovery slices, want >=3", len(recs))
	}

	s := int(set.SliceSize)
	nslices := (len(content) + s - 1) / s
	f := set.Files[set.FileIDs[0]]
	if f == nil || len(f.Slices) != nslices {
		t.Fatalf("ifsc checksums = %d, want %d", len(f.Slices), nslices)
	}

	slices := make([][]byte, nslices)
	orig := make([][]byte, nslices)
	for k := 0; k < nslices; k++ {
		buf := make([]byte, s)
		copy(buf, content[k*s:min((k+1)*s, len(content))])
		slices[k] = buf
		orig[k] = append([]byte{}, buf...)
		if !VerifySlice(buf, f.Slices[k]) {
			t.Fatalf("slice %d failed md5 verify against real par2 (parser/slicing mismatch)", k)
		}
	}

	for _, m := range []int{2, 5, 7} {
		slices[m] = nil
	}
	if err := Reconstruct(slices, recs); err != nil {
		t.Fatalf("reconstruct: %v", err)
	}
	for _, m := range []int{2, 5, 7} {
		if !bytes.Equal(slices[m], orig[m]) {
			t.Errorf("slice %d reconstructed to wrong bytes", m)
		}
		if !VerifySlice(slices[m], f.Slices[m]) {
			t.Errorf("slice %d failed verify after reconstruct", m)
		}
	}
}
