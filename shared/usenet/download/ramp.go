package download

import (
	"context"
	"sync"
	"time"
)

var rampStep = time.Duration(envInt("USENET_RAMP_MS", 0)) * time.Millisecond

// rampGate spaces the first N worker launches of a download so a cold pool opens
// its connections gradually instead of firing one wide burst of NNTP+TLS
// handshakes. Providers soft-throttle such a burst, and the half-open sockets
// still count against the account's connection limit, so the whole download
// stalls at zero. Unlike warming the pool ahead of time, the gate never holds a
// connection: a worker waits for its turn, then immediately does real work. Once
// N launches have passed it opens and adds no latency, so it paces only the cold
// ramp, once per download (the gate is shared across files and passes).
type rampGate struct {
	mu   sync.Mutex
	left int
	next time.Time
	step time.Duration
}

func newRampGate(n int) *rampGate {
	if rampStep <= 0 || n < 1 {
		return nil
	}
	return &rampGate{left: n, step: rampStep}
}

func (g *rampGate) wait(ctx context.Context) {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.left <= 0 {
		g.mu.Unlock()
		return
	}
	g.left--
	now := time.Now()
	if g.next.Before(now) {
		g.next = now.Add(g.step)
		g.mu.Unlock()
		return
	}
	d := g.next.Sub(now)
	g.next = g.next.Add(g.step)
	g.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
