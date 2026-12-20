package download

import (
	"context"
	"strings"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

const (
	precheckSample     = 64
	precheckMinSamples = 12
	precheckMargin     = 0.05
	precheckFloor      = 0.08
	precheckGiveUp     = 0.90
)

// Health is the result of a pre-download availability probe.
type Health struct {
	MissingPct float64
	RepairPct  float64
	Sampled    int
	OK         bool
}

// PrecheckHealth stats a sample of a release's content articles before the full
// download and decides whether too many are missing for par2 to recover. It is
// deliberately conservative: it only reports not-OK when the sampled miss rate
// clearly exceeds the recovery blocks on offer, and never on a wholesale miss
// (a provider being unreachable looks like 100% missing, which is not a verdict
// about the release). Content and par2 are weighed by bytes so a release with
// generous recovery blocks isn't failed for a few gaps the repair can fill.
func PrecheckHealth(ctx context.Context, pools []nntpPool.ConnectionPool, n *nzb.NZB) Health {
	var segs []nzb.Segment
	var contentBytes, par2Bytes int64
	group := ""
	for _, f := range n.Files {
		name := strings.ToLower(FileName(f))
		if isOptional(name) {
			continue
		}
		if strings.Contains(name, ".par2") {
			par2Bytes += f.Size()
			continue
		}
		segs = append(segs, f.Segments...)
		contentBytes += f.Size()
		if group == "" {
			group = groupOf(f)
		}
	}

	res := Health{OK: true}
	if len(segs) == 0 || contentBytes <= 0 {
		return res
	}
	res.RepairPct = float64(par2Bytes) / float64(contentBytes)

	missing, probed := sampleMissing(ctx, func(msgID string) bool {
		return statSegment(ctx, pools, msgID, group)
	}, segs, precheckSample)
	if ctx.Err() != nil {
		return res // canceled, inconclusive -> let the download proceed
	}
	return evalHealth(missing, probed, contentBytes, par2Bytes)
}

// evalHealth turns a sample into a verdict. Split out from the network probe so
// the thresholds can be unit-tested directly.
func evalHealth(missing, probed int, contentBytes, par2Bytes int64) Health {
	res := Health{OK: true}
	if contentBytes > 0 {
		res.RepairPct = float64(par2Bytes) / float64(contentBytes)
	}
	if probed < precheckMinSamples {
		return res // too few to judge, let the download proceed
	}
	res.Sampled = probed
	res.MissingPct = float64(missing) / float64(probed)
	if res.MissingPct >= precheckGiveUp {
		return res // provider likely unreachable, not a dead release
	}
	threshold := res.RepairPct + precheckMargin
	if threshold < precheckFloor {
		threshold = precheckFloor
	}
	res.OK = res.MissingPct <= threshold
	return res
}
