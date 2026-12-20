package main

import (
	"log/slog"
	"net/http"
	_ "net/http/pprof"

	"github.com/torrin-app/torrin/shared/env"
)

// startPprof serves net/http/pprof on PPROF_ADDR when set (off by default). Bind
// it to a loopback-published port so heap/goroutine profiles can be pulled to
// diagnose leaks without exposing the endpoint publicly.
func startPprof() {
	addr := env.Get("PPROF_ADDR", "")
	if addr == "" {
		return
	}
	go func() {
		slog.Info("pprof enabled", "addr", addr)
		if err := http.ListenAndServe(addr, nil); err != nil {
			slog.Warn("pprof server stopped", "err", err)
		}
	}()
}
