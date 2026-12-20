package sevenzip

import "fmt"

type coder struct {
	id    []byte
	props []byte
}

type folder struct {
	coders      []coder
	packStreams int
	numOut      int
	unpackSize  int64
}

func (f folder) copyCoder() bool {
	return len(f.coders) == 1 && len(f.coders[0].id) == 1 && f.coders[0].id[0] == 0x00
}

type streamsInfo struct {
	packPos   int64
	packSizes []int64
	folders   []folder
	folderCRC []bool
	numUnpack []int
	subSizes  []int64
}

func parseStreamsInfo(r *reader) (*streamsInfo, error) {
	si := &streamsInfo{}
	for {
		switch id := r.id(); id {
		case idPackInfo:
			parsePackInfo(r, si)
		case idUnpackInfo:
			parseUnpackInfo(r, si)
		case idSubStreamsInfo:
			parseSubStreamsInfo(r, si)
		case idEnd:
			if r.err != nil {
				return nil, r.err
			}
			if si.numUnpack == nil {
				defaultSubStreams(si)
			}
			return si, nil
		default:
			return nil, fmt.Errorf("sevenzip: unexpected id 0x%02x in streamsinfo", id)
		}
	}
}

func defaultSubStreams(si *streamsInfo) {
	si.numUnpack = make([]int, len(si.folders))
	for i, f := range si.folders {
		si.numUnpack[i] = 1
		si.subSizes = append(si.subSizes, f.unpackSize)
	}
}

func parsePackInfo(r *reader, si *streamsInfo) {
	si.packPos = int64(r.number())
	num := r.number()
	for {
		switch r.id() {
		case idSize:
			for i := uint64(0); i < num; i++ {
				si.packSizes = append(si.packSizes, int64(r.number()))
			}
		case idEnd:
			return
		case idCRC:
			parseDigests(r, int(num))
		default:
			return
		}
	}
}

func parseUnpackInfo(r *reader, si *streamsInfo) {
	if r.id() != idFolder {
		r.err = fmt.Errorf("sevenzip: expected kFolder")
		return
	}
	num := r.number()
	r.readByte() // external flag; 0 = folders stored inline
	for i := uint64(0); i < num; i++ {
		si.folders = append(si.folders, parseFolder(r))
	}
	if r.id() != idCodersUnpackSize {
		return
	}
	for i := range si.folders {
		var last int64
		for j := 0; j < si.folders[i].numOut; j++ {
			last = int64(r.number())
		}
		si.folders[i].unpackSize = last
	}
	for {
		switch r.id() {
		case idEnd:
			return
		case idCRC:
			si.folderCRC = parseDigests(r, len(si.folders))
		default:
			return
		}
	}
}

func parseFolder(r *reader) folder {
	numCoders := r.number()
	var f folder
	totalIn, totalOut := 0, 0
	for i := uint64(0); i < numCoders; i++ {
		flags := r.readByte()
		id := r.bytes(uint64(flags & 0x0F))
		c := coder{id: id}
		in, out := 1, 1
		if flags&0x10 != 0 {
			in = int(r.number())
			out = int(r.number())
		}
		if flags&0x20 != 0 {
			c.props = r.bytes(r.number())
		}
		totalIn += in
		totalOut += out
		f.coders = append(f.coders, c)
	}
	numBindPairs := totalOut - 1
	for i := 0; i < numBindPairs; i++ {
		r.number()
		r.number()
	}
	numPacked := totalIn - numBindPairs
	if numPacked > 1 {
		for i := 0; i < numPacked; i++ {
			r.number()
		}
	}
	f.packStreams = numPacked
	f.numOut = totalOut
	return f
}

func parseSubStreamsInfo(r *reader, si *streamsInfo) {
	numUnpack := make([]int, len(si.folders))
	for i := range numUnpack {
		numUnpack[i] = 1
	}
	id := r.id()
	if id == idNumUnpackStream {
		for i := range si.folders {
			numUnpack[i] = int(r.number())
		}
		id = r.id()
	}
	var subSizes []int64
	if id == idSize {
		for fi := range si.folders {
			var sum int64
			for j := 0; j < numUnpack[fi]-1; j++ {
				s := int64(r.number())
				subSizes = append(subSizes, s)
				sum += s
			}
			if numUnpack[fi] > 0 {
				subSizes = append(subSizes, si.folders[fi].unpackSize-sum)
			}
		}
		id = r.id()
	} else {
		for fi := range si.folders {
			if numUnpack[fi] == 1 {
				subSizes = append(subSizes, si.folders[fi].unpackSize)
			}
		}
	}
	if id == idCRC {
		n := 0
		for fi := range si.folders {
			if numUnpack[fi] == 1 && fi < len(si.folderCRC) && si.folderCRC[fi] {
				continue
			}
			n += numUnpack[fi]
		}
		parseDigests(r, n)
		id = r.id()
	}
	for id != idEnd {
		id = r.id()
		if r.err != nil {
			break
		}
	}
	si.numUnpack = numUnpack
	si.subSizes = subSizes
}

func parseDigests(r *reader, n int) []bool {
	defined := make([]bool, n)
	if r.readByte() != 0 {
		for i := range defined {
			defined[i] = true
		}
	} else {
		readBits(r, defined)
	}
	cnt := 0
	for _, d := range defined {
		if d {
			cnt++
		}
	}
	r.skip(uint64(cnt) * 4)
	return defined
}

func readBits(r *reader, bits []bool) {
	var b, mask byte
	for i := range bits {
		if mask == 0 {
			b = r.readByte()
			mask = 0x80
		}
		bits[i] = b&mask != 0
		mask >>= 1
	}
}
