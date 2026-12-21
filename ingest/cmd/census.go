package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/env"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

const (
	censusInterval = 6 * time.Hour
	censusStale    = 7 * 24 * time.Hour
	censusBatch    = 40
)

// runCensus periodically re-checks cached cairn archives for article rot so
// degraded/dead releases are flagged before a user hits a broken stream. Gated
// behind CENSUS_ENABLED (off by default) since false verdicts would result if
// the providers are unhealthy, e.g. while usenet is on its kill-switch.
func runCensus(ctx context.Context, users *auth.Store, creds []download.Credentials) {
	if len(creds) == 0 || !env.Bool("CENSUS_ENABLED", false) {
		return
	}
	t := time.NewTicker(censusInterval)
	defer t.Stop()
	censusSweep(ctx, users, creds)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			censusSweep(ctx, users, creds)
		}
	}
}

func censusSweep(ctx context.Context, users *auth.Store, creds []download.Credentials) {
	hashes, err := users.CensusCandidates(ctx, time.Now().Add(-censusStale), censusBatch)
	if err != nil || len(hashes) == 0 {
		return
	}
	pools, release, err := download.AcquireSharedMulti(creds)
	if err != nil {
		slog.Warn("census: acquire pools failed", "err", err)
		return
	}
	defer release()
	for _, h := range hashes {
		if ctx.Err() != nil {
			return
		}
		raw, ok := users.GetCairnNZB(ctx, h)
		if !ok {
			raw, ok = users.GetJobNZB(ctx, h)
		}
		if !ok {
			continue
		}
		parsed, err := nzb.ParseBytes(raw)
		if err != nil {
			continue
		}
		v := censusName(download.CensusRelease(ctx, pools, parsed))
		users.SetHealth(ctx, h, v)
		slog.Info("census checked", "hash", h, "verdict", v)
	}
}

func censusName(v download.CensusVerdict) string {
	switch v {
	case download.CensusClean:
		return "clean"
	case download.CensusDegraded:
		return "degraded"
	default:
		return "unstreamable"
	}
}
