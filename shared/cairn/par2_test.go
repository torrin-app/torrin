package cairn

import (
	"os"
	"path/filepath"
	"testing"

	gopar "github.com/javi11/gopar-turbo/par2"
	"github.com/torrin-app/torrin/shared/usenet/par2"
)

func TestGeneratedPar2IsSingleFileAndRepairable(t *testing.T) {
	const slice = 768000
	dir := t.TempDir()
	src := filepath.Join(dir, "movie.mkv")
	data := make([]byte, slice*4+123)
	for i := range data {
		data[i] = byte(i * 7)
	}
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}

	parPath := src + ".par2"
	if err := gopar.Create(parPath, []string{src}, gopar.CreateOptions{SliceByteCount: slice, NumParityShards: 5}); err != nil {
		t.Fatalf("create: %v", err)
	}

	var all []byte
	entries, _ := filepath.Glob(filepath.Join(dir, "*.par2"))
	for _, p := range entries {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}

	set := par2.Parse(all)
	if set == nil {
		t.Fatal("par2.Parse returned nil")
	}
	if len(set.FileIDs) != 1 {
		t.Fatalf("FileIDs = %d, want single-file set", len(set.FileIDs))
	}
	if set.SliceSize != slice {
		t.Fatalf("SliceSize = %d, want %d", set.SliceSize, slice)
	}
	if recs := par2.RecoverySlices(all, false); len(recs) < 5 {
		t.Fatalf("recovery slices = %d, want >= 5", len(recs))
	}
}
