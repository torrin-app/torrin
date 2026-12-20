package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestGateNilIsUnlimited(t *testing.T) {
	var g *gate
	if !g.acquire(context.Background()) {
		t.Fatal("nil gate should always acquire")
	}
	g.release()
}

func TestGateLimitsAndReleases(t *testing.T) {
	g := newGate(2)
	ctx := context.Background()
	if !g.acquire(ctx) {
		t.Fatal("first acquire should succeed")
	}
	if !g.acquire(ctx) {
		t.Fatal("second acquire should succeed")
	}

	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if g.acquire(cctx) {
		t.Fatal("acquire past capacity must fail when ctx is canceled")
	}

	g.release()
	if !g.acquire(ctx) {
		t.Fatal("should acquire after a release frees a slot")
	}
}

// A backlog larger than the cap (what the reconcile re-assigns after a restart)
// must drain through the gate without ever exceeding the cap, and all of it must
// eventually run.
func TestGateDrainsBacklogWithinCap(t *testing.T) {
	g := newGate(2)
	var mu sync.Mutex
	var cur, max, done int
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.acquire(context.Background())
			mu.Lock()
			cur++
			if cur > max {
				max = cur
			}
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			cur--
			done++
			mu.Unlock()
			g.release()
		}()
	}
	wg.Wait()
	if max > 2 {
		t.Fatalf("peak concurrency %d exceeded the cap of 2", max)
	}
	if done != 6 {
		t.Fatalf("drained %d of 6", done)
	}
}
