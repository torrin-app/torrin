// Package sevenzip reads just enough of a 7z archive to locate stored (copy)
// files for random-access streaming -- it never decompresses content. The header
// metadata itself may be LZMA-compressed (multi-file archives), which is inflated
// in-memory; everything else is offset arithmetic over the pack area.
package sevenzip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

var signature = []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C}

const baseOffset = 32 // the pack area starts right after the signature header

// property ids
const (
	idEnd              = 0x00
	idHeader           = 0x01
	idMainStreamsInfo  = 0x04
	idFilesInfo        = 0x05
	idPackInfo         = 0x06
	idUnpackInfo       = 0x07
	idSubStreamsInfo   = 0x08
	idSize             = 0x09
	idCRC              = 0x0A
	idFolder           = 0x0B
	idCodersUnpackSize = 0x0C
	idNumUnpackStream  = 0x0D
	idEmptyStream      = 0x0E
	idEmptyFile        = 0x0F
	idName             = 0x11
	idEncodedHeader    = 0x17
	idDummy            = 0x19
)

// Entry is a file inside the archive. Copy means its bytes sit uncompressed at
// Offset (relative to the archive start), so it can be streamed with seeking.
type Entry struct {
	Name   string
	Offset int64
	Size   int64
	Copy   bool
}

type Archive struct {
	Entries []Entry
}

// Open parses the archive metadata from a reader over the whole .7z file.
func Open(ra io.ReaderAt, size int64) (*Archive, error) {
	head := make([]byte, 32)
	if _, err := ra.ReadAt(head, 0); err != nil {
		return nil, err
	}
	if !bytes.Equal(head[:6], signature) {
		return nil, errors.New("sevenzip: bad signature")
	}
	nextOff := int64(binary.LittleEndian.Uint64(head[12:20]))
	nextSize := int64(binary.LittleEndian.Uint64(head[20:28]))
	if nextSize <= 0 || baseOffset+nextOff+nextSize > size {
		return nil, errors.New("sevenzip: header out of range")
	}
	hdr := make([]byte, nextSize)
	if _, err := ra.ReadAt(hdr, baseOffset+nextOff); err != nil {
		return nil, err
	}
	r := &reader{b: hdr}
	id := r.id()
	if id == idEncodedHeader {
		decoded, err := decodeEncodedHeader(ra, r)
		if err != nil {
			return nil, err
		}
		r = &reader{b: decoded}
		id = r.id()
	}
	if id != idHeader {
		return nil, errors.New("sevenzip: unexpected top-level header")
	}
	return parseHeader(r)
}

// reader walks the 7z header byte stream. 7z encodes lengths/counts as a
// variable-width "number" (first byte's high 1-bits count the trailing bytes).
type reader struct {
	b   []byte
	pos int
	err error
}

func (r *reader) id() int { return int(r.readByte()) }

func (r *reader) readByte() byte {
	if r.err != nil || r.pos >= len(r.b) {
		r.err = io.ErrUnexpectedEOF
		return 0
	}
	c := r.b[r.pos]
	r.pos++
	return c
}

func (r *reader) number() uint64 {
	first := r.readByte()
	mask := byte(0x80)
	var val uint64
	for i := 0; i < 8; i++ {
		if first&mask == 0 {
			return val | uint64(first&(mask-1))<<(8*i)
		}
		val |= uint64(r.readByte()) << (8 * i)
		mask >>= 1
	}
	return val
}

func (r *reader) skip(n uint64) {
	for i := uint64(0); i < n; i++ {
		r.readByte()
	}
}

func (r *reader) bytes(n uint64) []byte {
	out := make([]byte, 0, n)
	for i := uint64(0); i < n; i++ {
		out = append(out, r.readByte())
	}
	return out
}
