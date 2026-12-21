//go:debug tlsmlkem=0

package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/bus"
	"github.com/torrin-app/torrin/shared/cairn"
	"github.com/torrin-app/torrin/shared/env"
	"github.com/torrin-app/torrin/shared/events"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/service"
	"github.com/torrin-app/torrin/shared/storage"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/post"
)

func main() {
	ctx := context.Background()
	dsn := mustEnv("DATABASE_URL")

	users, err := auth.NewPostgres(ctx, dsn)
	if err != nil {
		fatal("auth db", err)
	}
	if err := users.SetCredsKey(env.Get("CREDS_KEY", "")); err != nil {
		fatal("creds key", err)
	}
	store := storage.NewFSClient(env.Get("STORE_DIR", "/mnt/cache/store"), env.Get("PUBLIC_URL", ""), mustEnv("SIGNING_KEY"))
	if err := store.SetStorageKey(env.Get("STORAGE_KEY", "")); err != nil {
		fatal("storage key", err)
	}
	b, err := bus.Connect(mustEnv("NATS_URL"))
	if err != nil {
		fatal("nats", err)
	}
	defer b.Close()

	poster, err := post.New(post.Config{
		Host: mustEnv("USENET_POST_HOST"), Port: env.Get("USENET_POST_PORT", "563"),
		Username: mustEnv("USENET_POST_USER"), Password: mustEnv("USENET_POST_PASS"),
		Group: env.Get("USENET_POST_GROUP", "alt.binaries.boneless"), From: env.Get("USENET_POST_FROM", ""),
		PartSize: int(env.Int("USENET_POST_PART_SIZE", 0)), MaxConns: int(env.Int("USENET_POST_MAXCONNS", 0)),
	})
	if err != nil {
		fatal("poster", err)
	}
	cairnStore := service.CairnStore()
	arch := cairn.NewArchiver(store, cairnStore, users, poster, int(env.Int("CAIRN_PAR2_SHARDS", 0)), env.Get("CAIRN_PAR2_TMP", ""))
	nodeID := env.Get("NODE_ID", "")

	if _, err := bus.Subscribe(b, events.CairnRequested, func(req events.CairnRequest) {
		if req.Node != nodeID {
			return
		}
		go arch.Archive(context.Background(), req.InfoHash)
	}); err != nil {
		fatal("subscribe", err)
	}
	go reconcile(ctx, users, store, arch)
	go backfillImdb(ctx, users)
	if cairnStore != nil {
		go backfillNZB(ctx, users, cairnStore)
	}

	slog.Info("cairn service started")
	service.RunHealth("cairn", env.Get("PORT", "8080"))
}

func reconcile(ctx context.Context, users *auth.Store, store *storage.Client, arch *cairn.Archiver) {
	t := time.NewTimer(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			hashes, err := users.PendingCairns(ctx)
			if err != nil {
				slog.Warn("cairn: pending query", "err", err)
			}
			for _, h := range hashes {
				if cached, _ := store.Has(ctx, manifest.Path(h)); cached {
					arch.Archive(ctx, h)
				}
			}
			t.Reset(5 * time.Minute)
		}
	}
}

func backfillImdb(ctx context.Context, users *auth.Store) {
	t := time.NewTimer(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := users.BackfillCairnImdb(ctx); err != nil {
				slog.Warn("cairn: imdb backfill", "err", err)
			} else if n > 0 {
				slog.Info("cairn: imdb backfill", "updated", n)
			}
			t.Reset(10 * time.Minute)
		}
	}
}

func backfillNZB(ctx context.Context, users *auth.Store, dst *storage.Client) {
	moved := 0
	for {
		batch, err := users.CairnArchivesToBackfill(ctx, 10)
		if err != nil {
			slog.Warn("cairn backfill: query", "err", err)
			return
		}
		if len(batch) == 0 {
			slog.Info("cairn backfill: complete", "moved", moved)
			return
		}
		for _, c := range batch {
			key := nzb.StorageKey(c.InfoHash)
			if has, _ := dst.Has(ctx, key); !has {
				if err := dst.Put(ctx, key, bytes.NewReader(c.NZB), "application/x-nzb"); err != nil {
					slog.Warn("cairn backfill: upload", "hash", c.InfoHash, "err", err)
					continue
				}
			}
			if err := users.ClearCairnNZB(ctx, c.InfoHash); err != nil {
				slog.Warn("cairn backfill: clear", "hash", c.InfoHash, "err", err)
				continue
			}
			moved++
		}
	}
}

func mustEnv(k string) string {
	v := os.Getenv(k)
	if v == "" {
		fatal("missing env "+k, nil)
	}
	return v
}

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}
