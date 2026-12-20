package par2repair

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/decoder"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/par2"
)

// Deps are what the repairer needs from the stream layer. Acquire yields a
// provider pool the background repair owns for its lifetime (the request's pools
// are released before the repair finishes, so it cannot borrow them).
type Deps struct {
	Acquire func() (pools []nntpPool.ConnectionPool, release func(), err error)
	Group   string
	Store   Store
}

// Repairer reconstructs a single streamed release's missing articles from its
// par2 set in the background, writing each repaired segment to the patch store
// for the reader to serve. It runs at most once per release.
type Repairer struct {
	nzb   *nzb.NZB
	video nzb.File
	hash  string
	d     Deps

	pools []nntpPool.ConnectionPool
	once  sync.Once
	cmu   sync.Mutex
	cache map[int][]byte
}

// New builds a repairer for the video file of a release identified by hash.
func New(n *nzb.NZB, video nzb.File, hash string, d Deps) *Repairer {
	return &Repairer{nzb: n, video: video, hash: hash, d: d, cache: map[int][]byte{}}
}

// Patch returns reconstructed bytes for a segment once the repair has produced
// them. The reader calls it on the hole branch before void-filling.
func (r *Repairer) Patch(ctx context.Context, segment int) ([]byte, bool) {
	if r.d.Store == nil {
		return nil, false
	}
	return r.d.Store.GetPatch(ctx, PatchKey(r.hash, segment))
}

// EnsureAsync kicks the background repair the first time it is called.
func (r *Repairer) EnsureAsync() {
	r.once.Do(func() { go r.run(context.WithoutCancel(context.Background())) })
}

func (r *Repairer) run(ctx context.Context) {
	if r.d.Acquire == nil || r.d.Store == nil {
		return
	}
	pools, release, err := r.d.Acquire()
	if err != nil {
		return
	}
	defer release()
	r.pools = pools

	parData := r.par2Data(ctx)
	set := par2.Parse(parData)
	if set == nil {
		return
	}
	set.FileLengths(parData)
	recs := par2.RecoverySlices(parData, true)
	if len(set.FileIDs) != 1 {
		slog.Info("par2repair: multi-file recovery set unsupported, skipping", "hash", r.hash)
		return
	}
	pf := set.Files[set.FileIDs[0]]
	s, l := int(set.SliceSize), int(pf.Length)
	if pf == nil || s <= 0 || l <= 0 || len(pf.Slices) == 0 {
		return
	}

	a := r.articleSize(ctx)
	if a <= 0 {
		return
	}
	segBegin, segLen, missing := r.segments(ctx, a, l)
	miss, avail := DamagedSlices(segBegin, segLen, missing, s, len(pf.Slices))
	if len(miss) == 0 {
		return
	}
	if len(recs) < len(miss) {
		slog.Info("par2repair: insufficient recovery for damage", "hash", r.hash, "missing", len(miss), "recovery", len(recs))
		return
	}

	recon, err := ReconstructStreaming(len(pf.Slices), avail, miss, recs, s, func(g int) ([]byte, error) {
		return r.sliceBytes(ctx, g, s, segBegin, segLen)
	})
	if err != nil {
		slog.Info("par2repair: reconstruct declined", "hash", r.hash, "err", err)
		return
	}
	for k, b := range recon {
		if !VerifySlice(b, pf.Slices[k]) {
			slog.Warn("par2repair: reconstructed slice failed verify, aborting", "hash", r.hash, "slice", k)
			return
		}
	}
	saved := 0
	for i := range missing {
		if !missing[i] {
			continue
		}
		if b, ok := AssembleSegment(recon, s, segBegin[i], segLen[i]); ok {
			if r.d.Store.PutPatch(ctx, PatchKey(r.hash, i), b) == nil {
				saved++
			}
		}
	}
	slog.Info("par2repair: repaired release", "hash", r.hash, "segments", saved)
}

// par2Data fetches and concatenates the article bodies of the release's par2
// files (index plus recovery volumes).
func (r *Repairer) par2Data(ctx context.Context) []byte {
	var out []byte
	for _, f := range r.nzb.Files {
		if !strings.Contains(strings.ToLower(fileName(f)), ".par2") {
			continue
		}
		for _, seg := range f.Segments {
			if dec := r.decode(ctx, seg.MessageID); dec != nil {
				out = append(out, dec...)
			}
		}
	}
	return out
}

// articleSize returns the decoded byte length of the first retrievable segment,
// used as the uniform article size for the slice mapping.
func (r *Repairer) articleSize(ctx context.Context) int {
	for i := range r.video.Segments {
		if dec := r.decode(ctx, r.video.Segments[i].MessageID); dec != nil {
			r.cmu.Lock()
			r.cache[i] = dec
			r.cmu.Unlock()
			return len(dec)
		}
	}
	return 0
}

func (r *Repairer) segments(ctx context.Context, a, l int) (begin, length []int, missing []bool) {
	n := len(r.video.Segments)
	begin = make([]int, n)
	length = make([]int, n)
	missing = make([]bool, n)
	for i := 0; i < n; i++ {
		begin[i] = i * a
		length[i] = a
		if begin[i] >= l {
			length[i] = 0
		} else if begin[i]+a > l {
			length[i] = l - begin[i]
		}
		missing[i] = !download.StatArticle(ctx, r.pools, r.video.Segments[i].MessageID, r.d.Group)
	}
	return begin, length, missing
}

// sliceBytes assembles data slice g from its covering present articles, zero
// padded to the slice size.
func (r *Repairer) sliceBytes(ctx context.Context, g, s int, segBegin, segLen []int) ([]byte, error) {
	buf := make([]byte, s)
	start := g * s
	for a := range segBegin {
		aStart, aEnd := segBegin[a], segBegin[a]+segLen[a]
		if segLen[a] == 0 || aEnd <= start || aStart >= start+s {
			continue
		}
		data := r.article(ctx, a)
		if data == nil {
			return nil, ErrInsufficientRecovery
		}
		lo, hi := max(aStart, start), min(aEnd, start+s)
		if hi-aStart <= len(data) {
			copy(buf[lo-start:], data[lo-aStart:hi-aStart])
		}
	}
	return buf, nil
}

func (r *Repairer) article(ctx context.Context, i int) []byte {
	r.cmu.Lock()
	if d, ok := r.cache[i]; ok {
		r.cmu.Unlock()
		return d
	}
	r.cmu.Unlock()
	dec := r.decode(ctx, r.video.Segments[i].MessageID)
	if dec == nil {
		return nil
	}
	r.cmu.Lock()
	if len(r.cache) > 256 {
		r.cache = map[int][]byte{}
	}
	r.cache[i] = dec
	r.cmu.Unlock()
	return dec
}

func (r *Repairer) decode(ctx context.Context, msgID string) []byte {
	raw, err := download.FetchArticle(ctx, r.pools, msgID, r.d.Group)
	if err != nil {
		return nil
	}
	res, err := decoder.Decode(raw)
	if err != nil || res == nil {
		return nil
	}
	return res.Data
}

func fileName(f nzb.File) string {
	if f.Filename != "" {
		return f.Filename
	}
	return f.Subject
}
