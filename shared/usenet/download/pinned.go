package download

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/providers"
	"github.com/torrin-app/torrin/shared/usenet/decoder"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"golang.org/x/time/rate"
)

const pinnedReconnectTries = 4

var (
	pinnedReconnectBackoff = time.Second
	errDecode              = errors.New("usenet: yenc decode failed")
	errNoConn              = errors.New("usenet: no healthy connection")

	// usenetPinned switches the bulk downloader to the pinned-worker model.
	usenetPinned = os.Getenv("USENET_PINNED") == "true"

	// openLimiter paces NEW connection opens across the whole process so that
	// refilling after a batch of dropped connections -- or a cold start -- can
	// never burst past a provider's per-minute connection cap (UsenetExpress's
	// "502 too many connections/min"). Warm connections are reused, so this only
	// gates genuine (re)connects. Tunable via USENET_DIAL_RATE (opens/sec).
	openLimiter = rate.NewLimiter(rate.Limit(envInt("USENET_DIAL_RATE", 4)), 4)

	// Seams so the pinned worker's concurrency can be tested without real NNTP.
	pinnedAcquire  = acquirePinned
	pinnedFetchSeg = defaultFetchSeg
)

// defaultFetchSeg reads and yEnc-decodes one article on a worker's own
// connection, returning the decoded part, the raw body length (for the rate
// limiter), and an error classified by the caller into missing / idle-close /
// decode.
func defaultFetchSeg(ctx context.Context, conn *nntpPool.NNTPConn, msgID string) (*decoder.YencResult, int, error) {
	data, err := readBody(ctx, conn, msgID)
	if err != nil {
		return nil, 0, err
	}
	dec, derr := decoder.Decode(data)
	if derr != nil {
		return nil, len(data), errDecode
	}
	return dec, len(data), nil
}

// acquirePinned gets a connection a worker will own and selects the group once
// on it. The GROUP round-trip doubles as a test-on-borrow: a connection the
// provider silently dropped fails it, so we discard and try another rather than
// hand the worker a dead socket that would hang its first BODY read. eweka also
// requires a selected group, so this keeps it working.
func acquirePinned(ctx context.Context, pool nntpPool.ConnectionPool, group string) (*nntpPool.NNTPConn, error) {
	for attempt := 0; attempt < segAttempts; attempt++ {
		if err := openLimiter.Wait(ctx); err != nil {
			return nil, err
		}
		conn, err := getPoolConn(ctx, pool)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if group != "" {
			conn.SetReadDeadline(time.Now().Add(opDeadline))
			if _, _, _, gerr := conn.Group(group); gerr != nil {
				conn.Close()
				pool.Put(conn)
				continue
			}
		}
		return conn, nil
	}
	return nil, errNoConn
}

type segJob struct {
	seg      nzb.Segment
	connErrs int
}

// levelQueue feeds pinned per-connection workers. Segments start at level 0 (the
// primary provider); one every level-0 provider lacks bumps to level 1 (a
// fallback), and so on. A worker at level L only takes level-L jobs, so the
// primary stays primary and fallbacks only see the gaps. Unbounded, so a requeue
// (reconnect-retry or level bump) never blocks a worker holding a connection.
type levelQueue struct {
	mu        sync.Mutex
	cond      *sync.Cond
	levels    [][]*segJob
	remaining int
	fatal     error
	done      bool
}

func newLevelQueue(nLevels int, segs []nzb.Segment) *levelQueue {
	if nLevels < 1 {
		nLevels = 1
	}
	q := &levelQueue{levels: make([][]*segJob, nLevels), remaining: len(segs)}
	q.cond = sync.NewCond(&q.mu)
	for i := range segs {
		q.levels[0] = append(q.levels[0], &segJob{seg: segs[i]})
	}
	if len(segs) == 0 {
		q.done = true
	}
	return q
}

func (q *levelQueue) take(level int) (*segJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		if q.done {
			return nil, false
		}
		if n := len(q.levels[level]); n > 0 {
			j := q.levels[level][n-1]
			q.levels[level] = q.levels[level][:n-1]
			return j, true
		}
		q.cond.Wait()
	}
}

func (q *levelQueue) requeue(j *segJob, level int) {
	q.mu.Lock()
	q.levels[level] = append(q.levels[level], j)
	q.cond.Broadcast()
	q.mu.Unlock()
}

// resolve marks a segment finished (fetched or permanently given up); when none
// remain the queue closes and every blocked worker is released.
func (q *levelQueue) resolve() {
	q.mu.Lock()
	q.remaining--
	if q.remaining <= 0 {
		q.done = true
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

func (q *levelQueue) fail(err error) {
	q.mu.Lock()
	if q.fatal == nil {
		q.fatal = err
	}
	q.done = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// pinnedFetch downloads every segment of a file using one worker per connection.
// Each worker owns its connection for its whole life -- GROUP-ing once then
// looping BODY -- and on a dropped/stale connection closes and reopens only that
// one, retrying its segment, so a dead connection can never wedge the pool.
func pinnedFetch(ctx context.Context, pools []nntpPool.ConnectionPool, segs []nzb.Segment, group string, f *os.File, done *int64, total int64, onProgress func(done, total int64)) (int64, error) {
	q := newLevelQueue(len(pools), segs)
	var missing int64
	bump := func(seg nzb.Segment) {
		if n := atomic.AddInt64(done, seg.Bytes); onProgress != nil && total > 0 {
			onProgress(n, total)
		}
	}
	last := len(pools) - 1
	var wg sync.WaitGroup
	for level, pool := range pools {
		for w := uint32(0); w < poolWorkers(pool); w++ {
			wg.Add(1)
			go func(level int, pool nntpPool.ConnectionPool) {
				defer wg.Done()
				pinnedWorker(ctx, pool, level, last, q, group, f, &missing, bump)
			}(level, pool)
		}
	}
	wg.Wait()
	if q.fatal != nil {
		return 0, q.fatal
	}
	return atomic.LoadInt64(&missing), nil
}

func poolWorkers(p nntpPool.ConnectionPool) uint32 {
	if n := p.MaxConns(); n > 0 {
		return n
	}
	return 1
}

func pinnedWorker(ctx context.Context, pool nntpPool.ConnectionPool, level, last int, q *levelQueue, group string, f *os.File, missing *int64, bump func(nzb.Segment)) {
	var conn *nntpPool.NNTPConn
	defer func() {
		if conn != nil {
			pool.Put(conn)
		}
	}()
	for {
		j, ok := q.take(level)
		if !ok {
			return
		}
		if ctx.Err() != nil {
			q.fail(ctx.Err())
			return
		}
		if conn == nil {
			c, err := pinnedAcquire(ctx, pool, group)
			if err != nil {
				if ctx.Err() != nil {
					q.fail(ctx.Err())
					return
				}
				q.requeue(j, level)
				select {
				case <-ctx.Done():
					q.fail(ctx.Err())
					return
				case <-time.After(pinnedReconnectBackoff):
				}
				continue
			}
			conn = c
		}
		dec, rawLen, err := pinnedFetchSeg(ctx, conn, j.seg.MessageID)
		if err == nil {
			if lim := providers.LimiterFrom(ctx); lim != nil {
				if werr := lim.WaitN(ctx, rawLen); werr != nil {
					q.fail(werr)
					return
				}
			}
			writeSegment(f, dec)
			bump(j.seg)
			q.resolve()
			continue
		}
		if ctx.Err() != nil {
			q.fail(ctx.Err())
			return
		}
		if isArticleMissing(err) {
			if level < last {
				q.requeue(j, level+1)
			} else {
				atomic.AddInt64(missing, j.seg.Bytes)
				bump(j.seg)
				q.resolve()
			}
			continue
		}
		// A stale/broken connection: drop only this one and reopen, retrying the
		// segment. Give up on a segment after repeated connection errors so a
		// genuinely bad article can't loop a worker forever.
		conn.Close()
		conn = nil
		if j.connErrs++; j.connErrs >= pinnedReconnectTries {
			atomic.AddInt64(missing, j.seg.Bytes)
			bump(j.seg)
			q.resolve()
			continue
		}
		q.requeue(j, level)
	}
}
