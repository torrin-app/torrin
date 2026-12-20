package indexer

import "sync"

var (
	systemSemMu sync.Mutex
	systemSem   chan struct{}
)

// SetSystemConcurrency caps in-flight requests to the shared system indexer so a
// burst of user searches cannot exhaust its connection pool. Excess requests wait
// for a slot rather than failing. n <= 0 removes the cap. Set once at startup.
func SetSystemConcurrency(n int) {
	systemSemMu.Lock()
	defer systemSemMu.Unlock()
	if n > 0 {
		systemSem = make(chan struct{}, n)
	} else {
		systemSem = nil
	}
}

func (c *Client) acquire() func() {
	if !c.system {
		return func() {}
	}
	systemSemMu.Lock()
	sem := systemSem
	systemSemMu.Unlock()
	if sem == nil {
		return func() {}
	}
	sem <- struct{}{}
	return func() { <-sem }
}
