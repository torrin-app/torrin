package par2

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// pkt builds a well-formed par2 packet: 64-byte header then body padded to a
// multiple of 4 (the whole packet length must be divisible by 4).
func pkt(typ string, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	length := 64 + len(body)
	out := make([]byte, length)
	copy(out[0:8], Magic)
	binary.LittleEndian.PutUint64(out[8:16], uint64(length))
	copy(out[48:64], typ)
	copy(out[64:], body)
	return out
}

func TestParseSet(t *testing.T) {
	var fileID [16]byte
	for i := range fileID {
		fileID[i] = 0xAB
	}

	mainBody := make([]byte, 12)
	binary.LittleEndian.PutUint64(mainBody[0:8], 8) // slice size 8
	binary.LittleEndian.PutUint32(mainBody[8:12], 1)
	mainBody = append(mainBody, fileID[:]...)

	fdBody := make([]byte, 56)
	copy(fdBody[0:16], fileID[:])
	binary.LittleEndian.PutUint64(fdBody[48:56], 13) // length 13 bytes -> 2 slices of 8
	fdBody = append(fdBody, []byte("movie.mkv")...)

	ifscBody := append([]byte{}, fileID[:]...)
	for s := 0; s < 2; s++ {
		cs := make([]byte, 20)
		cs[0] = byte(s + 1)
		binary.LittleEndian.PutUint32(cs[16:20], uint32(0xDEAD0000+s))
		ifscBody = append(ifscBody, cs...)
	}

	recvBody := make([]byte, 4)
	binary.LittleEndian.PutUint32(recvBody[0:4], 7)
	recvBody = append(recvBody, []byte("ABCD")...)

	var blob []byte
	blob = append(blob, pkt("PAR 2.0\x00Main\x00\x00\x00\x00", mainBody)...)
	blob = append(blob, pkt("PAR 2.0\x00FileDesc", fdBody)...)
	blob = append(blob, pkt("PAR 2.0\x00IFSC\x00\x00\x00\x00", ifscBody)...)
	blob = append(blob, pkt("PAR 2.0\x00RecvSlic", recvBody)...)

	set := Parse(blob)
	if set == nil {
		t.Fatal("Parse returned nil for a valid set")
	}
	if set.SliceSize != 8 {
		t.Errorf("slice size = %d, want 8", set.SliceSize)
	}
	if len(set.FileIDs) != 1 || set.FileIDs[0] != fileID {
		t.Fatalf("recovery-set file ids = %v", set.FileIDs)
	}
	f := set.Files[fileID]
	if f == nil || len(f.Slices) != 2 {
		t.Fatalf("file slices = %+v", f)
	}
	if f.Slices[1].CRC32 != 0xDEAD0001 {
		t.Errorf("slice crc = %x, want DEAD0001", f.Slices[1].CRC32)
	}

	set.FileLengths(blob)
	if f.Length != 13 || f.Name != "movie.mkv" {
		t.Errorf("file desc = len %d name %q", f.Length, f.Name)
	}

	recs := RecoverySlices(blob, true)
	if len(recs) != 1 || recs[0].Exponent != 7 || !bytes.Equal(recs[0].Data, []byte("ABCD")) {
		t.Errorf("recovery slices = %+v", recs)
	}
	if got := RecoverySlices(blob, false); len(got) != 1 || got[0].Data != nil {
		t.Errorf("enumerate-only should drop payloads, got %+v", got)
	}
}

func TestParseRejectsNoMain(t *testing.T) {
	fdBody := make([]byte, 56)
	if Parse(pkt("PAR 2.0\x00FileDesc", fdBody)) != nil {
		t.Error("a set with no Main packet must not parse (no slice grid)")
	}
}
