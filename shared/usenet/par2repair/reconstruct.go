// Package par2repair reconstructs missing usenet article bytes from a release's
// own par2 recovery set, using GF(2^16) Reed-Solomon. It is the math core only:
// callers map dead articles to par2 slices, supply the present and recovery
// slices, and persist what comes back. Every reconstructed slice must be checked
// with VerifySlice before it is served, since a wrong solve corrupts playback.
package par2repair

import (
	"crypto/md5"
	"errors"
	"runtime"

	"github.com/javi11/gopar-turbo/rsec16"
	"github.com/torrin-app/torrin/shared/usenet/par2"
)

var (
	// ErrInsufficientRecovery means fewer recovery slices are available than
	// missing data slices, so the release cannot be repaired.
	ErrInsufficientRecovery = errors.New("par2repair: not enough recovery slices")
	// ErrTooMuchDamage means the damage is too large to reconstruct within the
	// in-memory single-pass budget; such releases are left to cache-time repair.
	ErrTooMuchDamage = errors.New("par2repair: damage exceeds in-stream budget")
)

// Reconstruct fills the nil (missing) entries of slices in place from the
// recovery slices, streaming each input through a bounded-memory Reed-Solomon
// fold (memory is proportional to the damage, not the release). Every present
// data slice and every recovery payload must be exactly the par2 slice size (the
// trailing slice of each file is zero-padded to it). The result is unverified:
// check each filled slice with VerifySlice.
func Reconstruct(slices [][]byte, recovery []par2.Recovery) error {
	var available, missing []int
	sliceSize := 0
	for k, s := range slices {
		if s == nil {
			missing = append(missing, k)
		} else {
			available = append(available, k)
			sliceSize = len(s)
		}
	}
	res, err := ReconstructStreaming(len(slices), available, missing, recovery, sliceSize, func(g int) ([]byte, error) {
		return slices[g], nil
	})
	if err != nil {
		return err
	}
	for k, b := range res {
		slices[k] = b
	}
	return nil
}

// ReconstructStreaming reconstructs the missing data slices, pulling each
// available slice through fetch on demand so only the damage-sized working set
// is held in memory. fetch(globalIndex) returns that data slice's slice-size
// bytes. It declines (ErrTooMuchDamage) when the damage is too large for the
// single-pass in-memory budget. The returned map is keyed by global slice index
// and is unverified.
func ReconstructStreaming(n int, available, missing []int, recovery []par2.Recovery, sliceSize int, fetch func(globalIndex int) ([]byte, error)) (map[int][]byte, error) {
	if len(missing) == 0 {
		return map[int][]byte{}, nil
	}
	if len(recovery) < len(missing) || sliceSize == 0 {
		return nil, ErrInsufficientRecovery
	}

	chosen := recovery[:len(missing)]
	exps := make([]int, len(missing))
	for i, r := range chosen {
		exps[i] = int(r.Exponent)
	}

	plan, err := rsec16.NewPAR2ReconstructionPlan(n, available, missing, exps, runtime.NumCPU(), 0)
	if err != nil {
		return nil, err
	}
	defer plan.Close()
	chunk, err := plan.ChunkSize(sliceSize)
	if err != nil {
		return nil, err
	}
	if chunk != sliceSize {
		return nil, ErrTooMuchDamage
	}

	out := make([][]byte, len(missing))
	for m := range out {
		out[m] = make([]byte, sliceSize)
	}
	err = plan.Fold(sliceSize, func(j int, buf []byte) error {
		if j < len(available) {
			b, ferr := fetch(available[j])
			if ferr != nil {
				return ferr
			}
			copy(buf, b)
			return nil
		}
		copy(buf, chosen[j-len(available)].Data)
		return nil
	}, out)
	if err != nil {
		return nil, err
	}
	res := make(map[int][]byte, len(missing))
	for m, k := range missing {
		res[k] = out[m]
	}
	return res, nil
}

// VerifySlice reports whether a reconstructed slice matches its par2 checksum.
// The slice must be the zero-padded slice-size buffer. MD5 is authoritative; the
// CRC32 is a cheap pre-filter the caller may run first.
func VerifySlice(slice []byte, cs par2.SliceChecksum) bool {
	return md5.Sum(slice) == cs.MD5
}
