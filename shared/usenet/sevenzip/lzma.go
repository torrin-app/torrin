package sevenzip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"github.com/ulikunitz/xz/lzma"
)

var lzmaCoderID = []byte{0x03, 0x01, 0x01}

// decodeEncodedHeader inflates an LZMA-compressed header (the common case for
// multi-file archives). The reader is positioned right after the kEncodedHeader
// id, at its StreamsInfo describing where and how the real header is packed.
func decodeEncodedHeader(ra io.ReaderAt, r *reader) ([]byte, error) {
	si, err := parseStreamsInfo(r)
	if err != nil {
		return nil, err
	}
	if len(si.folders) != 1 || len(si.packSizes) != 1 {
		return nil, errors.New("sevenzip: unsupported encoded-header layout")
	}
	f := si.folders[0]
	if len(f.coders) != 1 || !bytes.Equal(f.coders[0].id, lzmaCoderID) {
		return nil, errors.New("sevenzip: encoded header is not lzma")
	}
	packed := make([]byte, si.packSizes[0])
	if _, err := ra.ReadAt(packed, baseOffset+si.packPos); err != nil {
		return nil, err
	}
	return lzmaInflate(f.coders[0].props, packed, f.unpackSize)
}

// lzmaInflate decodes raw 7z LZMA by reconstructing the .lzma container header
// (5 prop bytes + the 8-byte uncompressed size) that ulikunitz expects.
func lzmaInflate(props, packed []byte, unpackSize int64) ([]byte, error) {
	if len(props) != 5 {
		return nil, errors.New("sevenzip: bad lzma props")
	}
	var hdr [13]byte
	copy(hdr[:5], props)
	binary.LittleEndian.PutUint64(hdr[5:], uint64(unpackSize))
	zr, err := lzma.NewReader(io.MultiReader(bytes.NewReader(hdr[:]), bytes.NewReader(packed)))
	if err != nil {
		return nil, err
	}
	out := make([]byte, unpackSize)
	if _, err := io.ReadFull(zr, out); err != nil {
		return nil, err
	}
	return out, nil
}
