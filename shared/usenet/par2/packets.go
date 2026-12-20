package par2

import (
	"bytes"
	"encoding/binary"
)

var (
	mainType = []byte("PAR 2.0\x00Main\x00\x00\x00\x00")
	ifscType = []byte("PAR 2.0\x00IFSC\x00\x00\x00\x00")
	recvType = []byte("PAR 2.0\x00RecvSlic")
)

// SliceChecksum is the MD5 and CRC32 of one input slice, from an IFSC packet.
type SliceChecksum struct {
	MD5   [16]byte
	CRC32 uint32
}

// File is a recovery-set member: its id, byte length, name, and per-slice checksums.
type File struct {
	ID     [16]byte
	Length uint64
	Name   string
	Slices []SliceChecksum
}

// Recovery is one recovery slice: its exponent and payload. The payload is one
// slice-size block; callers fetching recovery volumes lazily keep only what they
// fold, so Data may be left nil when only the exponent is wanted.
type Recovery struct {
	Exponent uint32
	Data     []byte
}

// Set is the parsed structure of a PAR2 set: the slice size, the recovery-set
// files in order, and their slice checksums. Recovery slices live in the volume
// files and are read separately with RecoverySlices.
type Set struct {
	SliceSize uint64
	FileIDs   [][16]byte
	Files     map[[16]byte]*File
}

// walk calls fn for each well-formed packet body in data, keyed by its 16-byte
// type. It tolerates the concatenation of several par2 files and stops at the
// first malformed length.
func walk(data []byte, fn func(typ, body []byte)) {
	for i := 0; i+64 <= len(data); {
		if !bytes.Equal(data[i:i+8], Magic) {
			i++
			continue
		}
		length := binary.LittleEndian.Uint64(data[i+8 : i+16])
		if length < 64 || uint64(i)+length > uint64(len(data)) || length%4 != 0 {
			break
		}
		fn(data[i+48:i+64], data[i+64:i+int(length)])
		i += int(length)
	}
}

// Parse reads the index packets (Main, FileDesc, IFSC) from one or more par2
// files. It returns nil if no Main packet with a usable slice size is present,
// since without it the recovery math has no block grid to work from.
func Parse(data []byte) *Set {
	s := &Set{Files: map[[16]byte]*File{}}
	names := map[string]string{}
	FileDescs(data, names)

	walk(data, func(typ, body []byte) {
		switch {
		case bytes.Equal(typ, mainType):
			parseMain(s, body)
		case bytes.Equal(typ, ifscType):
			parseIFSC(s, body)
		}
	})
	if s.SliceSize == 0 || s.SliceSize%4 != 0 || len(s.FileIDs) == 0 {
		return nil
	}
	return s
}

func parseMain(s *Set, body []byte) {
	if s.SliceSize != 0 || len(body) < 12 {
		return // par2 repeats the Main packet in every volume; first wins
	}
	s.SliceSize = binary.LittleEndian.Uint64(body[0:8])
	count := int(binary.LittleEndian.Uint32(body[8:12]))
	ids := body[12:]
	for i := 0; i < count && (i+1)*16 <= len(ids); i++ {
		var id [16]byte
		copy(id[:], ids[i*16:i*16+16])
		s.FileIDs = append(s.FileIDs, id)
		if s.Files[id] == nil {
			s.Files[id] = &File{ID: id}
		}
	}
}

func parseIFSC(s *Set, body []byte) {
	if len(body) < 16 {
		return
	}
	var id [16]byte
	copy(id[:], body[0:16])
	f := s.Files[id]
	if f == nil {
		f = &File{ID: id}
		s.Files[id] = f
	}
	if len(f.Slices) > 0 {
		return // IFSC is repeated per volume; first wins
	}
	for p := 16; p+20 <= len(body); p += 20 {
		var c SliceChecksum
		copy(c.MD5[:], body[p:p+16])
		c.CRC32 = binary.LittleEndian.Uint32(body[p+16 : p+20])
		f.Slices = append(f.Slices, c)
	}
}

// RecoverySlices reads the recovery slice packets from par2 volume data, in the
// order encountered. withData keeps the payloads; pass false to enumerate the
// available exponents cheaply without retaining the blocks.
func RecoverySlices(data []byte, withData bool) []Recovery {
	var out []Recovery
	seen := map[uint32]bool{}
	walk(data, func(typ, body []byte) {
		if !bytes.Equal(typ, recvType) || len(body) < 4 {
			return
		}
		exp := binary.LittleEndian.Uint32(body[0:4])
		if seen[exp] {
			return
		}
		seen[exp] = true
		r := Recovery{Exponent: exp}
		if withData {
			r.Data = body[4:]
		}
		out = append(out, r)
	})
	return out
}

// FileLengths attaches each recovery-set file's byte length from its File
// Description packet, needed to compute how many slices each file spans.
func (s *Set) FileLengths(data []byte) {
	walk(data, func(typ, body []byte) {
		if !bytes.Equal(typ, fileDescType) || len(body) < 56 {
			return
		}
		var id [16]byte
		copy(id[:], body[0:16])
		if f := s.Files[id]; f != nil {
			f.Length = binary.LittleEndian.Uint64(body[48:56])
			f.Name = string(bytes.TrimRight(body[56:], "\x00"))
		}
	})
}
