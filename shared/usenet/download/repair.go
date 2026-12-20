package download

import (
	"context"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

// GroupOf returns the newsgroup to select before fetching a file's articles.
func GroupOf(f nzb.File) string { return groupOf(f) }

// SliceRepairer reconstructs a release's missing articles from its par2 set. The
// reader consults it on a hole: a patch hit is served as real bytes, a miss
// kicks the background repair and falls through to void-fill.
type SliceRepairer interface {
	Patch(ctx context.Context, segment int) ([]byte, bool)
	EnsureAsync()
}

// FetchArticle returns a raw article body, trying each provider in turn.
func FetchArticle(ctx context.Context, pools []nntpPool.ConnectionPool, msgID, group string) ([]byte, error) {
	return fetchSegment(ctx, pools, msgID, group)
}

// StatArticle reports whether an article is present without fetching its body.
func StatArticle(ctx context.Context, pools []nntpPool.ConnectionPool, msgID, group string) bool {
	return statSegment(ctx, pools, msgID, group)
}
