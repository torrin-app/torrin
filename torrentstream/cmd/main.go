package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/env"
	"github.com/torrin-app/torrin/torrentstream/internal/engine"
	"github.com/torrin-app/torrin/torrentstream/internal/server"
)

func main() {
	dir := env.Get("TORRENT_STREAM_DIR", "/mnt/cache/torrentstream")
	readahead := env.Int("TORRENT_STREAM_READAHEAD_MB", 32) << 20
	idle := time.Duration(env.Int("TORRENT_STREAM_IDLE_SEC", 120)) * time.Second

	eng, err := engine.New(dir, readahead, idle)
	if err != nil {
		slog.Error("torrentstream: engine init failed", "err", err)
		os.Exit(1)
	}
	defer eng.Close()

	allow := map[string]bool{}
	for _, id := range strings.Split(env.Get("TORRENT_STREAM_ALLOW_USERS", ""), ",") {
		if id = strings.TrimSpace(id); id != "" {
			allow[id] = true
		}
	}
	globalOn := env.Get("TORRENT_STREAM_ENABLED", "false") == "true"
	srv := server.New(eng, []byte(env.Get("SIGNING_KEY", "")), allow, globalOn)

	addr := env.Get("TORRENT_STREAM_LISTEN", ":8090")
	slog.Info("listening", "service", "torrentstream", "addr", addr,
		"allow", len(allow), "global", globalOn)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		slog.Error("torrentstream: server exited", "err", err)
		os.Exit(1)
	}
}
