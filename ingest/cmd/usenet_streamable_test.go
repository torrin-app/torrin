package main

import (
	"context"
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/indexer"
)

func TestStreamableKeyNormalizes(t *testing.T) {
	a := streamableKey(indexer.Result{Title: "The.Movie.2026-GRP", Size: 42})
	b := streamableKey(indexer.Result{Title: "the movie 2026 grp", Size: 42})
	if a != b {
		t.Errorf("key should normalize punctuation/case: %q vs %q", a, b)
	}
	if c := streamableKey(indexer.Result{Title: "the movie 2026 grp", Size: 43}); c == a {
		t.Error("different size must produce a different key")
	}
}

func TestEnrichNilRepoIsNoOp(t *testing.T) {
	results := []indexer.Result{{Title: "Movie", Size: 1}}
	enrichStreamable(context.Background(), nil, results, nil, nil)
	if results[0].Streamable != nil {
		t.Errorf("nil repo should leave Streamable unset, got %v", results[0].Streamable)
	}
}
