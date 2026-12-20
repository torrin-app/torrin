package download

import (
	"context"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

type StreamReason string

const (
	ReasonSingleFile    StreamReason = "single_file"
	ReasonStoredArchive StreamReason = "stored_archive"
	ReasonCompressed    StreamReason = "compressed"
	ReasonNoVideo       StreamReason = "no_video"
	ReasonUnknown       StreamReason = "unknown"
)

type StreamVerdict struct {
	Streamable bool
	Reason     StreamReason
}

// ProbeStreamable reports whether a release plays directly (a stored single file
// or a stored archive) rather than needing a full download and extraction first.
// A single-file release is decided from the NZB alone with no provider fetch;
// archives need the first volume header, so pools must be supplied for those.
// It reuses the real open path so the verdict can never drift from what plays.
func ProbeStreamable(ctx context.Context, pools []nntpPool.ConnectionPool, n *nzb.NZB) StreamVerdict {
	kind, _ := Classify(n)
	switch kind {
	case KindDirect:
		return StreamVerdict{Streamable: true, Reason: ReasonSingleFile}
	case KindNone:
		return StreamVerdict{Streamable: false, Reason: ReasonNoVideo}
	case KindArchive:
		vols, err := orderVolumes(ctx, pools, n)
		if err != nil {
			return StreamVerdict{Streamable: false, Reason: ReasonUnknown}
		}
		if _, _, err := openArchiveVols(vols); err != nil {
			return StreamVerdict{Streamable: false, Reason: ReasonCompressed}
		}
		return StreamVerdict{Streamable: true, Reason: ReasonStoredArchive}
	case Kind7z:
		if _, _, err := open7z(ctx, pools, n); err != nil {
			return StreamVerdict{Streamable: false, Reason: ReasonCompressed}
		}
		return StreamVerdict{Streamable: true, Reason: ReasonStoredArchive}
	}
	return StreamVerdict{Streamable: false, Reason: ReasonUnknown}
}
