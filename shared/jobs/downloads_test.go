package jobs

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTouchDownloadLink(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	repo, err := NewPostgres(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := context.Background()
	tok := "dltest-" + uuid.NewString()
	t.Cleanup(func() { repo.Pool().Exec(ctx, `DELETE FROM download_links WHERE token = $1`, tok) })

	ok, err := repo.TouchDownloadLink(ctx, tok, time.Hour, 7*24*time.Hour)
	if err != nil || !ok {
		t.Fatalf("first touch: ok=%v err=%v, want true", ok, err)
	}
	ok, err = repo.TouchDownloadLink(ctx, tok, time.Hour, 7*24*time.Hour)
	if err != nil || !ok {
		t.Fatalf("active re-touch: ok=%v err=%v, want true", ok, err)
	}
	// a zero idle window makes the link already idle -> invalid, and it stays dead.
	ok, err = repo.TouchDownloadLink(ctx, tok, 0, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("idle touch err: %v", err)
	}
	if ok {
		t.Fatal("expected idle link to be invalid")
	}
}
