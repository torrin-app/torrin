package publish

import (
	"context"
	"testing"
	"time"
)

func TestParseUploadSlots(t *testing.T) {
	m := ParseUploadSlots("box1:4, box3:8 , bad, box4:0")
	if m["box1"] != 4 || m["box3"] != 8 {
		t.Fatalf("parse = %+v, want box1:4 box3:8", m)
	}
	if _, ok := m["bad"]; ok {
		t.Fatal("entry without a colon should be skipped")
	}
	if _, ok := m["box4"]; ok {
		t.Fatal("zero slots should be skipped")
	}
}

func TestSlotsFromCapacity(t *testing.T) {
	const tb = 1_000_000_000_000
	caps := map[string]int64{"box1": 28 * tb, "box3": 46 * tb, "tiny": 1 * tb}
	cap := func(_ context.Context, n string) (int64, bool) { v, ok := caps[n]; return v, ok }

	p := &Publisher{}
	p.SetUploadSlots(nil, cap, 7*tb) // 1 slot per 7TB
	ctx := context.Background()

	if got := p.slotsFor(ctx, "box1"); got != 4 {
		t.Fatalf("box1 28TB/7 = %d, want 4", got)
	}
	if got := p.slotsFor(ctx, "box3"); got != 6 {
		t.Fatalf("box3 46TB/7 = %d, want 6", got)
	}
	if got := p.slotsFor(ctx, "tiny"); got != minUploadSlots {
		t.Fatalf("tiny 1TB should clamp to min %d, got %d", minUploadSlots, got)
	}

	// per-node override wins over the derived value
	p.slotCfg = map[string]int{"box1": 10}
	if got := p.slotsFor(ctx, "box1"); got != 10 {
		t.Fatalf("override box1 = %d, want 10", got)
	}
}

func TestAcquireSlotCapsConcurrency(t *testing.T) {
	p := &Publisher{}
	p.SetUploadSlots(map[string]int{"box1": 1}, nil, 0)
	ctx := context.Background()

	rel1, ok := p.acquireSlot(ctx, "box1")
	if !ok {
		t.Fatal("first acquire should succeed")
	}

	proceeded := make(chan struct{})
	go func() {
		rel2, _ := p.acquireSlot(ctx, "box1")
		rel2()
		close(proceeded)
	}()

	select {
	case <-proceeded:
		t.Fatal("second acquire proceeded while the only slot was held - cap not enforced")
	case <-time.After(50 * time.Millisecond):
	}

	rel1()
	select {
	case <-proceeded:
	case <-time.After(time.Second):
		t.Fatal("second acquire did not proceed after the slot was released")
	}
}

func TestAcquireSlotUncapped(t *testing.T) {
	p := &Publisher{}
	p.SetUploadSlots(map[string]int{}, nil, 0)
	if _, ok := p.acquireSlot(context.Background(), "anynode"); !ok {
		t.Fatal("uncapped node should acquire immediately")
	}
}
