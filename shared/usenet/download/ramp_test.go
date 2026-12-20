package download

import (
	"context"
	"testing"
	"time"
)

func setRampStep(d time.Duration) func() {
	old := rampStep
	rampStep = d
	return func() { rampStep = old }
}

func TestRampGateDisabledWhenStepZero(t *testing.T) {
	defer setRampStep(0)()
	if newRampGate(10) != nil {
		t.Fatal("ramp should be nil when step is 0")
	}
	var g *rampGate
	g.wait(context.Background()) // nil receiver must be a no-op, not panic
}

func TestRampGateSpacesFirstNThenOpens(t *testing.T) {
	defer setRampStep(10 * time.Millisecond)()
	g := newRampGate(5)
	if g == nil {
		t.Fatal("ramp should be enabled")
	}
	ctx := context.Background()
	start := time.Now()
	for i := 0; i < 5; i++ {
		g.wait(ctx)
	}
	if d := time.Since(start); d < 30*time.Millisecond {
		t.Fatalf("first 5 waits took %v, expected ~40ms of spacing", d)
	}
	start = time.Now()
	for i := 0; i < 5; i++ {
		g.wait(ctx) // gate spent -> instant
	}
	if d := time.Since(start); d > 10*time.Millisecond {
		t.Fatalf("post-ramp waits took %v, expected ~0 (gate open)", d)
	}
}

func TestRampGateRespectsContextCancel(t *testing.T) {
	defer setRampStep(10 * time.Second)()
	g := newRampGate(5)
	ctx, cancel := context.WithCancel(context.Background())
	g.wait(ctx) // first release is instant
	cancel()
	start := time.Now()
	g.wait(ctx) // would wait ~10s, but ctx is cancelled
	if d := time.Since(start); d > time.Second {
		t.Fatalf("wait ignored context cancel: %v", d)
	}
}
