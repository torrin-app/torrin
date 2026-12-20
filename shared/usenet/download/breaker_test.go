package download

import (
	"context"
	"errors"
	"testing"

	"github.com/Tensai75/nntpPool"
)

func TestProviderBreakerTripsAndRecovers(t *testing.T) {
	k := "pool-" + t.Name()

	for i := 0; i < breakerTripAfter-1; i++ {
		recordProvider(k, false)
	}
	if providerTripped(k) {
		t.Fatal("must not trip below the failure threshold")
	}

	recordProvider(k, false) // reaches the threshold
	if !providerTripped(k) {
		t.Fatal("should be tripped after the threshold of hard failures")
	}

	// A good result (a fetch or a clean article-missing) clears it immediately.
	recordProvider(k, true)
	if providerTripped(k) {
		t.Error("a good result should reset the breaker")
	}
}

func TestProviderBreakerMissingDoesNotTrip(t *testing.T) {
	k := "pool-" + t.Name()
	// Article-missing is recorded as ok=true, so a provider that simply lacks
	// many articles must never trip.
	for i := 0; i < breakerTripAfter*3; i++ {
		recordProvider(k, true)
	}
	if providerTripped(k) {
		t.Error("a provider returning article-missing must not be tripped")
	}
}

func TestIsIdleClosed(t *testing.T) {
	closed := []string{"read tcp: connection reset by peer", "EOF", "unexpected EOF",
		"write: broken pipe", "use of closed network connection", "400 idle timeout",
		"nntp: closing connection"}
	for _, s := range closed {
		if !isIdleClosed(errors.New(s)) {
			t.Errorf("want idle-closed: %q", s)
		}
	}
	notClosed := []string{"430 no such article", "dial tcp: connection refused", "500 auth required", ""}
	for _, s := range notClosed {
		if s != "" && isIdleClosed(errors.New(s)) {
			t.Errorf("want NOT idle-closed: %q", s)
		}
	}
	if isIdleClosed(nil) {
		t.Error("nil is not idle-closed")
	}
}

func TestFetchSegmentIdleClosedDoesNotTrip(t *testing.T) {
	orig := fetchOne
	defer func() { fetchOne = orig }()
	pool := &skipPool{id: 7}
	fetchOne = func(_ context.Context, _ nntpPool.ConnectionPool, _, _ string) ([]byte, error) {
		return nil, errors.New("read tcp: connection reset by peer")
	}
	for i := 0; i < breakerTripAfter*2; i++ {
		fetchSegment(context.Background(), []nntpPool.ConnectionPool{pool}, "mid", "grp")
	}
	if providerTripped(pool) {
		t.Fatal("a burst of dropped idle connections must never trip the provider breaker")
	}
}

type skipPool struct{ id int }

func (*skipPool) Conns() (uint32, uint32)                         { return 0, 0 }
func (*skipPool) MaxConns() uint32                                { return 1 }
func (*skipPool) Get(context.Context) (*nntpPool.NNTPConn, error) { return nil, nil }
func (*skipPool) Put(*nntpPool.NNTPConn)                          {}
func (*skipPool) Close()                                          {}

func TestFetchSegmentSkippedProviderNotMissing(t *testing.T) {
	orig := fetchOne
	defer func() { fetchOne = orig }()
	primary := &skipPool{1} // the tripped provider that actually holds the article
	fallback := &skipPool{2}
	for i := 0; i < breakerTripAfter; i++ {
		recordProvider(primary, false)
	}
	defer recordProvider(primary, true)
	fetchOne = func(_ context.Context, _ nntpPool.ConnectionPool, _, _ string) ([]byte, error) {
		return nil, errors.New("430 no such article") // the fallback lacks it
	}
	_, err := fetchSegment(context.Background(),
		[]nntpPool.ConnectionPool{primary, fallback}, "mid", "grp")
	if err == nil || isArticleMissing(err) {
		t.Fatalf("a skipped (tripped) provider must not yield a missing verdict, got %v", err)
	}
}
