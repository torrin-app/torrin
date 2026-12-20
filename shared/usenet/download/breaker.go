package download

import (
	"context"
	"sync"
	"time"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/failure"
)

// fetchSegment pulls an article, trying each provider in turn and skipping any
// whose breaker has tripped, so a provider that keeps refusing cannot stall the
// whole download.
func fetchSegment(ctx context.Context, pools []nntpPool.ConnectionPool, msgID, group string) ([]byte, error) {
	var lastErr, transientErr error
	triedAny := false
	skipped := false
	for _, pool := range pools {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Skip a provider that keeps refusing (tripped breaker) so its error can
		// never become the verdict and send the segment into an endless retry.
		if providerTripped(pool) {
			skipped = true
			continue
		}
		triedAny = true
		data, err := fetchOne(ctx, pool, msgID, group)
		if err == nil {
			recordProvider(pool, true)
			return data, nil
		}
		lastErr = err
		if isArticleMissing(err) {
			recordProvider(pool, true) // provider is serving, it just lacks this article
		} else if isIdleClosed(err) {
			recordProvider(pool, true) // a dropped idle conn is not a provider fault
			transientErr = err         // retry the segment on a fresh connection
		} else {
			recordProvider(pool, false) // hard failure, counts toward tripping it
			transientErr = err
		}
	}
	// Every provider is tripped: retry the segment later rather than declare it
	// missing, so the download resumes once a provider recovers.
	if !triedAny {
		return nil, failure.Interrupted
	}
	// A 430 from one provider does not mean the article is gone when another
	// provider was merely unreachable -- it may well hold the article. Surface
	// the transient error so the segment is retried rather than counted as
	// permanently missing, which would fail a download whose data is on the
	// provider that was briefly unavailable.
	if transientErr != nil {
		return nil, transientErr
	}
	// A skipped (breaker-tripped) provider may be the very one holding this
	// article -- deep-retention content the primary uniquely has. Never declare
	// it missing when we didn't even ask that provider; retry instead so the
	// breaker re-probes it rather than failing a release that is actually there.
	if skipped && lastErr != nil && isArticleMissing(lastErr) {
		return nil, failure.Interrupted
	}
	if lastErr == nil {
		lastErr = failure.Interrupted
	}
	return nil, lastErr
}

// A provider that authenticates but then refuses to serve (an account over a
// limit or on a billing hold returns 502 on every BODY) would otherwise fail
// every segment and, because that is not a missing-article error, get retried
// forever, stalling the whole download. Like SABnzbd's "optional" servers, such
// a provider is tripped after repeated hard errors and skipped for a cooldown so
// fetches lean on the healthy providers, then re-probed so it self-recovers.
const (
	breakerTripAfter = 8
	breakerCooldown  = 5 * time.Minute
)

type providerBreaker struct {
	mu        sync.Mutex
	fails     int
	trippedAt time.Time
}

var (
	breakerMu sync.Mutex
	breakers  = map[any]*providerBreaker{}
)

func breakerFor(key any) *providerBreaker {
	breakerMu.Lock()
	defer breakerMu.Unlock()
	b := breakers[key]
	if b == nil {
		b = &providerBreaker{}
		breakers[key] = b
	}
	return b
}

// providerTripped reports whether a provider is inside its skip window.
func providerTripped(key any) bool {
	b := breakerFor(key)
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.trippedAt.IsZero() && time.Since(b.trippedAt) < breakerCooldown
}

// recordProvider resets a provider on a good result (a successful fetch or a
// clean article-missing, both of which prove it is serving) and counts hard
// failures toward tripping it.
func recordProvider(key any, ok bool) {
	b := breakerFor(key)
	b.mu.Lock()
	defer b.mu.Unlock()
	if ok {
		b.fails = 0
		b.trippedAt = time.Time{}
		return
	}
	b.fails++
	if b.fails >= breakerTripAfter {
		b.trippedAt = time.Now()
		b.fails = 0
	}
}
