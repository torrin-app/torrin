package sevenzip

import (
	"errors"
	"fmt"
	"unicode/utf16"
)

const idArchiveProps = 0x02

func parseHeader(r *reader) (*Archive, error) {
	var si *streamsInfo
	var names []string
	var empty []bool
	for {
		switch id := r.id(); id {
		case idArchiveProps:
			skipArchiveProps(r)
		case idMainStreamsInfo:
			s, err := parseStreamsInfo(r)
			if err != nil {
				return nil, err
			}
			si = s
		case idFilesInfo:
			n, e, err := parseFilesInfo(r)
			if err != nil {
				return nil, err
			}
			names, empty = n, e
		case idEnd:
			return assemble(si, names, empty)
		default:
			return nil, fmt.Errorf("sevenzip: unexpected header id 0x%02x", id)
		}
	}
}

func skipArchiveProps(r *reader) {
	for {
		if r.id() == idEnd {
			return
		}
		r.skip(r.number())
	}
}

type content struct {
	offset, size int64
	copy         bool
}

func assemble(si *streamsInfo, names []string, empty []bool) (*Archive, error) {
	if si == nil {
		return nil, errors.New("sevenzip: no streams info")
	}
	packOff := make([]int64, len(si.packSizes))
	cur := baseOffset + si.packPos
	for i, s := range si.packSizes {
		packOff[i] = cur
		cur += s
	}
	contents := folderContents(si, packOff)

	a := &Archive{}
	ci := 0
	for i, name := range names {
		if i < len(empty) && empty[i] {
			continue
		}
		if ci >= len(contents) {
			break
		}
		c := contents[ci]
		ci++
		a.Entries = append(a.Entries, Entry{Name: name, Offset: c.offset, Size: c.size, Copy: c.copy})
	}
	return a, nil
}

func folderContents(si *streamsInfo, packOff []int64) []content {
	var out []content
	packIdx, subIdx := 0, 0
	for fi, f := range si.folders {
		if packIdx >= len(packOff) {
			break
		}
		off := packOff[packIdx]
		packIdx += f.packStreams
		isCopy := f.copyCoder()
		for j := 0; j < si.numUnpack[fi] && subIdx < len(si.subSizes); j++ {
			sz := si.subSizes[subIdx]
			subIdx++
			out = append(out, content{offset: off, size: sz, copy: isCopy})
			off += sz
		}
	}
	return out
}

func parseFilesInfo(r *reader) ([]string, []bool, error) {
	numFiles := int(r.number())
	names := make([]string, numFiles)
	empty := make([]bool, numFiles)
	for {
		propType := r.id()
		if propType == idEnd {
			break
		}
		size := int(r.number())
		end := r.pos + size
		switch propType {
		case idEmptyStream:
			readBits(r, empty)
		case idName:
			r.readByte() // external flag
			readNames(r, names, end)
		}
		r.pos = end
		if r.pos > len(r.b) {
			return nil, nil, errors.New("sevenzip: filesinfo overran header")
		}
	}
	return names, empty, r.err
}

func readNames(r *reader, names []string, end int) {
	for i := range names {
		var u []uint16
		for r.pos+1 < end {
			c := uint16(r.readByte()) | uint16(r.readByte())<<8
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		names[i] = string(utf16.Decode(u))
	}
}
