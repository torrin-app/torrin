package download

import (
	"context"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

// VerifyPlayable body-fetches the video's header plus a couple of later sample
// points and reports whether the file is genuinely retrievable. A STAT only asks
// whether an article exists, which some providers answer optimistically; this
// fetches real bytes so a present-but-corrupt header, or a hole the reader would
// zero-fill into an unplayable file, is caught before serving. The header
// (segment 0) is always probed because a missing start makes the whole file
// unplayable even when par2 could repair it on disk. Transient errors count as
// present so a provider blip never fails a good release; only a genuine
// all-provider 430 is treated as missing.
func VerifyPlayable(ctx context.Context, pools []nntpPool.ConnectionPool, n *nzb.NZB) bool {
	points := VerifySamplePoints()
	if points <= 0 {
		return true
	}
	f, ok := Streamable(n)
	if !ok {
		return true
	}
	group := groupOf(f)
	return verify(ctx, func(msgID string) error {
		_, err := fetchSegment(ctx, pools, msgID, group)
		return err
	}, f.Segments, points)
}

// VerifyHeader is a fast header-only playability probe: it checks just the
// video's first article, the one whose absence makes the whole file unplayable.
// Used where a full sample would add too much latency (a HEAD request, or the
// pre-download admission check); the full VerifyPlayable still runs on GET.
func VerifyHeader(ctx context.Context, pools []nntpPool.ConnectionPool, n *nzb.NZB) bool {
	f, ok := Streamable(n)
	if !ok {
		return true
	}
	group := groupOf(f)
	return verify(ctx, func(msgID string) error {
		_, err := fetchSegment(ctx, pools, msgID, group)
		return err
	}, f.Segments, 1)
}

// verify is split from the network fetch so the sampling and the transient-safe
// verdict can be unit-tested directly. A nil fetch error (or a transient one)
// counts as present; only a genuine missing-article error fails it.
func verify(ctx context.Context, fetch func(msgID string) error, segs []nzb.Segment, points int) bool {
	if len(segs) == 0 {
		return true
	}
	for _, i := range samplePoints(len(segs), points) {
		if ctx.Err() != nil {
			return true
		}
		if err := fetch(segs[i].MessageID); err != nil && isArticleMissing(err) {
			return false
		}
	}
	return true
}

// samplePoints returns up to points evenly-spread segment indexes, always
// including the first (the header) and, when more than one, the last.
func samplePoints(total, points int) []int {
	if total <= 0 {
		return nil
	}
	if points < 1 {
		points = 1
	}
	if points > total {
		points = total
	}
	if points == 1 {
		return []int{0}
	}
	idxs := make([]int, points)
	for k := range idxs {
		idxs[k] = k * (total - 1) / (points - 1)
	}
	return idxs
}
