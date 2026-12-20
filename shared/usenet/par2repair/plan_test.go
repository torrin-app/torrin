package par2repair

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	turbo "github.com/javi11/gopar-turbo/par2"
	"github.com/torrin-app/torrin/shared/usenet/par2"
)

func TestDamagedSlices(t *testing.T) {
	// 4 segments of 250 bytes over a 1000-byte file, 100-byte slices.
	segBegin := []int{0, 250, 500, 750}
	segLen := []int{250, 250, 250, 250}
	missing := []bool{false, true, false, false} // segment 1 = bytes 250..500
	miss, avail := DamagedSlices(segBegin, segLen, missing, 100, 10)
	// bytes 250..499 touch slices 2,3,4
	if !eq(miss, []int{2, 3, 4}) {
		t.Fatalf("missing slices = %v, want [2 3 4]", miss)
	}
	if len(avail) != 7 {
		t.Fatalf("available slices = %v", avail)
	}
}

// TestOrchestrationRoundTrip proves the full mapping: damage segments, map to
// slices, reconstruct from a real par2 set, reassemble the segments, compare.
func TestOrchestrationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	content := make([]byte, 1000)
	for i := range content {
		content[i] = byte(i*13 + 5)
	}
	cf := filepath.Join(dir, "movie.bin")
	if err := os.WriteFile(cf, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := turbo.Create(filepath.Join(dir, "m.par2"), []string{cf}, turbo.CreateOptions{SliceByteCount: 100, NumParityShards: 8}); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.par2"))
	var blob []byte
	for _, m := range matches {
		b, _ := os.ReadFile(m)
		blob = append(blob, b...)
	}
	set := par2.Parse(blob)
	if set == nil {
		t.Fatal("parse failed")
	}
	recs := par2.RecoverySlices(blob, true)
	s := int(set.SliceSize)
	nslices := (len(content) + s - 1) / s
	f := set.Files[set.FileIDs[0]]

	// Segment 1 (bytes 250..500) is missing.
	segBegin := []int{0, 250, 500, 750}
	segLen := []int{250, 250, 250, 250}
	missing := []bool{false, true, false, false}
	miss, _ := DamagedSlices(segBegin, segLen, missing, s, nslices)

	slices := make([][]byte, nslices)
	missSet := map[int]bool{}
	for _, k := range miss {
		missSet[k] = true
	}
	for k := 0; k < nslices; k++ {
		if missSet[k] {
			continue // missing: left nil for reconstruction
		}
		buf := make([]byte, s)
		copy(buf, content[k*s:min((k+1)*s, len(content))])
		slices[k] = buf
	}
	if err := Reconstruct(slices, recs); err != nil {
		t.Fatalf("reconstruct: %v", err)
	}

	recon := map[int][]byte{}
	for _, k := range miss {
		if !VerifySlice(slices[k], f.Slices[k]) {
			t.Fatalf("reconstructed slice %d failed verify", k)
		}
		recon[k] = slices[k]
	}
	got, ok := AssembleSegment(recon, s, segBegin[1], segLen[1])
	if !ok {
		t.Fatal("AssembleSegment could not cover the missing segment")
	}
	if !bytes.Equal(got, content[250:500]) {
		t.Error("reassembled segment bytes do not match the original")
	}
}

func eq(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
