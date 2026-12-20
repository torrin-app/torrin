package par2repair

// DamagedSlices partitions a file's par2 slices into those that must be
// reconstructed (any byte comes from a missing segment) and those still
// available. segBegin and segLen give each segment's file byte range; missing
// marks which segments are absent. Every slice that overlaps a missing segment
// is reported missing, so a reconstructed segment can always be reassembled
// entirely from the reconstructed slice set.
func DamagedSlices(segBegin, segLen []int, missing []bool, sliceSize, nslices int) (missingSlices, availableSlices []int) {
	bad := make([]bool, nslices)
	for i := range segBegin {
		if !missing[i] || segLen[i] <= 0 {
			continue
		}
		lo := segBegin[i] / sliceSize
		hi := (segBegin[i] + segLen[i] - 1) / sliceSize
		for k := lo; k <= hi && k < nslices; k++ {
			if k >= 0 {
				bad[k] = true
			}
		}
	}
	for k := 0; k < nslices; k++ {
		if bad[k] {
			missingSlices = append(missingSlices, k)
		} else {
			availableSlices = append(availableSlices, k)
		}
	}
	return missingSlices, availableSlices
}

// AssembleSegment rebuilds a segment's bytes from the reconstructed slices
// covering its file byte range. It returns false if a covering slice is absent.
func AssembleSegment(slices map[int][]byte, sliceSize, begin, length int) ([]byte, bool) {
	out := make([]byte, length)
	for off := 0; off < length; {
		pos := begin + off
		s, ok := slices[pos/sliceSize]
		if !ok {
			return nil, false
		}
		n := copy(out[off:], s[pos%sliceSize:])
		if n == 0 {
			return nil, false
		}
		off += n
	}
	return out, true
}
