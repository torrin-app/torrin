package torrentclaw

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestQueryBacksOffAfterRateLimit(t *testing.T) {
	orig := checkCacheURL
	defer func() { checkCacheURL = orig }()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	checkCacheURL = srv.URL

	c := New("apikey")
	ctx := context.Background()

	c.query(ctx, "alldebrid", "dkey", []string{"aabb"})
	c.query(ctx, "alldebrid", "dkey", []string{"ccdd"})
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("second call to a rate-limited key should be skipped: got %d HTTP calls, want 1", got)
	}

	c.query(ctx, "alldebrid", "otherkey", []string{"eeff"})
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("a different key must not be throttled: got %d HTTP calls, want 2", got)
	}
}

func TestQueryChunksLargeBatches(t *testing.T) {
	orig := checkCacheURL
	defer func() { checkCacheURL = orig }()

	var maxSeen, calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var body struct {
			InfoHashes []string `json:"infoHashes"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if n := int32(len(body.InfoHashes)); n > maxSeen {
			maxSeen = n
		}
		json.NewEncoder(w).Encode(map[string]any{"cached": map[string]bool{}})
	}))
	defer srv.Close()
	checkCacheURL = srv.URL

	hashes := make([]string, 450)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("h%03d", i)
	}
	New("apikey").query(context.Background(), "alldebrid", "dkey", hashes)

	if maxSeen > 200 {
		t.Fatalf("batch exceeded 200: got %d", maxSeen)
	}
	if calls != 3 {
		t.Fatalf("450 hashes should split into 3 calls, got %d", calls)
	}
}
