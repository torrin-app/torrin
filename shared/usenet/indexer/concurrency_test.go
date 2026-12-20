package indexer

import (
	"sync"
	"testing"
	"time"
)

func TestSystemConcurrencyCap(t *testing.T) {
	SetSystemConcurrency(2)
	defer SetSystemConcurrency(0)

	c := &Client{system: true}
	var mu sync.Mutex
	var cur, max int
	var wg sync.WaitGroup

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := c.acquire()
			mu.Lock()
			cur++
			if cur > max {
				max = cur
			}
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			release()
		}()
	}
	wg.Wait()

	if max > 2 {
		t.Fatalf("concurrency exceeded cap: peak %d, want <= 2", max)
	}
}

func TestNonSystemClientNotCapped(t *testing.T) {
	SetSystemConcurrency(1)
	defer SetSystemConcurrency(0)

	c := &Client{system: false}
	r1 := c.acquire()
	done := make(chan struct{})
	go func() {
		r2 := c.acquire()
		r2()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("non-system client blocked on the system semaphore")
	}
	r1()
}

func TestUncappedWhenDisabled(t *testing.T) {
	SetSystemConcurrency(0)
	c := &Client{system: true}
	r1 := c.acquire()
	r2 := c.acquire()
	r1()
	r2()
}
