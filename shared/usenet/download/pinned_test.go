package download

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/decoder"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

func TestLevelQueue(t *testing.T) {
	q := newLevelQueue(2, []nzb.Segment{{MessageID: "a", Bytes: 1}, {MessageID: "b", Bytes: 1}})
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		j, ok := q.take(0)
		if !ok {
			t.Fatal("expected a level-0 job")
		}
		got[j.seg.MessageID] = true
		q.resolve()
	}
	if len(got) != 2 {
		t.Errorf("took %d distinct segments, want 2", len(got))
	}
	if _, ok := q.take(0); ok {
		t.Error("queue should be done after both segments resolve")
	}
}

func TestLevelQueueBumpAndDone(t *testing.T) {
	q := newLevelQueue(2, []nzb.Segment{{MessageID: "x", Bytes: 1}})
	j, _ := q.take(0)
	q.requeue(j, 1) // bump to level 1
	j2, ok := q.take(1)
	if !ok || j2 != j {
		t.Fatal("bumped job must be takeable at level 1")
	}
	q.resolve()
	if _, ok := q.take(0); ok {
		t.Error("queue should be done after the only job resolves")
	}
}

func TestLevelQueueFatalReleasesWorkers(t *testing.T) {
	q := newLevelQueue(1, []nzb.Segment{{MessageID: "x", Bytes: 1}})
	q.fail(errors.New("boom"))
	if _, ok := q.take(0); ok {
		t.Error("fatal must release blocked workers")
	}
	if q.fatal == nil {
		t.Error("fatal error must be recorded")
	}
}

type maxConnPool struct{ max uint32 }

func (f *maxConnPool) Conns() (uint32, uint32)                       { return 0, f.max }
func (f *maxConnPool) MaxConns() uint32                              { return f.max }
func (*maxConnPool) Get(context.Context) (*nntpPool.NNTPConn, error) { return nil, nil }
func (*maxConnPool) Put(*nntpPool.NNTPConn)                          {}
func (*maxConnPool) Close()                                          {}

// TestPinnedFetchLevelsAndMissing drives the pinned workers through the three
// outcomes without real NNTP: present (level 0), present-only-on-fallback
// (level 0 missing -> bumped to level 1), and missing everywhere.
func TestPinnedFetchLevelsAndMissing(t *testing.T) {
	origA, origF := pinnedAcquire, pinnedFetchSeg
	defer func() { pinnedAcquire, pinnedFetchSeg = origA, origF }()

	pinnedAcquire = func(context.Context, nntpPool.ConnectionPool, string) (*nntpPool.NNTPConn, error) {
		return &nntpPool.NNTPConn{}, nil
	}
	var mu sync.Mutex
	calls := map[string]int{}
	pinnedFetchSeg = func(_ context.Context, _ *nntpPool.NNTPConn, msgID string) (*decoder.YencResult, int, error) {
		mu.Lock()
		calls[msgID]++
		n := calls[msgID]
		mu.Unlock()
		switch {
		case strings.HasPrefix(msgID, "present"):
			return &decoder.YencResult{Data: []byte("x")}, 1, nil
		case strings.HasPrefix(msgID, "level1"):
			if n == 1 {
				return nil, 0, errors.New("430 no such article") // missing at level 0
			}
			return &decoder.YencResult{Data: []byte("y")}, 1, nil // served at level 1
		default:
			return nil, 0, errors.New("430 no such article") // missing everywhere
		}
	}

	segs := []nzb.Segment{
		{MessageID: "present-1", Bytes: 100},
		{MessageID: "level1-1", Bytes: 200},
		{MessageID: "missing-1", Bytes: 300},
	}
	pools := []nntpPool.ConnectionPool{&maxConnPool{max: 2}, &maxConnPool{max: 2}}
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var done int64
	missing, err := pinnedFetch(context.Background(), pools, segs, "grp", f, &done, 600, nil)
	if err != nil {
		t.Fatalf("pinnedFetch err = %v", err)
	}
	if missing != 300 {
		t.Errorf("missing = %d, want 300 (only the fully-missing segment)", missing)
	}
	if done != 600 {
		t.Errorf("done = %d, want 600 (every segment resolved)", done)
	}
}
