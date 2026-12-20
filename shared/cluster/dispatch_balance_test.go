package cluster

import (
	"context"
	"testing"
)

func fixRand(t *testing.T, r float64) {
	t.Helper()
	old := randFloat
	randFloat = func() float64 { return r }
	t.Cleanup(func() { randFloat = old })
}

func TestWeightedPick(t *testing.T) {
	nodes := []weightedNode{{"a", 3}, {"b", 1}}
	if got, _ := weightedPick(nodes, 0.0); got != "a" {
		t.Fatalf("r=0 -> a, got %q", got)
	}
	if got, _ := weightedPick(nodes, 0.74); got != "a" {
		t.Fatalf("r=0.74 (<0.75) -> a, got %q", got)
	}
	if got, _ := weightedPick(nodes, 0.8); got != "b" {
		t.Fatalf("r=0.8 -> b, got %q", got)
	}
	if got, _ := weightedPick(nodes, 0.999); got != "b" {
		t.Fatalf("r near 1 -> b, got %q", got)
	}
	if _, ok := weightedPick(nil, 0.5); ok {
		t.Fatal("no candidates -> not ok")
	}
}

func TestTargetNodeSpreadsByFreeFraction(t *testing.T) {
	defer SetStatuser(nil)
	t.Setenv("PRIMARY_NODE_ID", "box1")
	t.Setenv("CLUSTER_NODES", "box3")
	t.Setenv("STORE_MIN_FREE_BYTES", "0")
	// box1 smaller (28) but emptier by fraction (14/28=.50) than box3 (11/46=.24),
	// so box1 should win most picks and both get a real share (no herding).
	SetStatuser(fakeStatuserCap{
		free:  map[string]int64{"box1": 14, "box3": 11},
		total: map[string]int64{"box1": 28, "box3": 46},
	})
	s := reserveSizer{inflight: map[string]int64{}}
	ctx := context.Background()
	counts := map[string]int{}
	old := randFloat
	defer func() { randFloat = old }()
	for i := 0; i < 1000; i++ {
		r := (float64(i) + 0.5) / 1000
		randFloat = func() float64 { return r }
		counts[TargetNode(ctx, s, "torrent", 1)]++
	}
	if counts["box1"] <= counts["box3"] {
		t.Fatalf("emptier-by-fraction box1 should win more: box1=%d box3=%d", counts["box1"], counts["box3"])
	}
	if counts["box3"] == 0 {
		t.Fatal("box3 got zero picks - herding, not spreading")
	}
}
