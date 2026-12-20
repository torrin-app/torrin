package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/indexer"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"golang.org/x/time/rate"
)

const (
	streamableTop     = 6
	streamableConc    = 6
	streamableBudget  = 60 * time.Second
	streamableProbeTO = 8 * time.Second
)

// probeSem globally caps concurrent probes across every search so a burst of
// different searches can't stampede the indexer or providers.
var probeSem = make(chan struct{}, streamableConc)

// indexerRL throttles probe NZB fetches across every search so bursts stay under
// indexer request caps and never trip a rate-limit ban. The DB cache means each
// release is fetched once ever, so a slow fill rate costs nothing long-term.
var indexerRL = rate.NewLimiter(rate.Every(2*time.Second), 2)

func streamableKey(r indexer.Result) string {
	var b strings.Builder
	for _, c := range strings.ToLower(r.Title) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		}
	}
	return fmt.Sprintf("%s|%d", b.String(), r.Size)
}

// enrichStreamable sets Streamable from the shared DB cache and probes uncached
// top releases in the background, writing verdicts back. It never blocks the
// search: probing inline would add NZB fetches and blow the addon's timeout.
// The cache is in Postgres so a release is probed once ever, shared across every
// ingest node and surviving restarts.
func enrichStreamable(ctx context.Context, repo *jobs.Postgres, results []indexer.Result, creds []download.Credentials, sources []indexer.Source) {
	if repo == nil || len(results) == 0 {
		return
	}
	keys := make([]string, len(results))
	for i := range results {
		keys[i] = streamableKey(results[i])
	}
	cached := repo.StreamableVerdicts(ctx, keys)

	var todo []indexer.Result
	for i := range results {
		if v, ok := cached[keys[i]]; ok {
			results[i].Streamable = boolPtr(v)
		} else if len(todo) < streamableTop {
			todo = append(todo, results[i])
		}
	}
	if len(todo) > 0 {
		go probeAndCache(repo, creds, sources, todo)
	}
}

func probeAndCache(repo *jobs.Postgres, creds []download.Credentials, sources []indexer.Source, results []indexer.Result) {
	ctx, cancel := context.WithTimeout(context.Background(), streamableBudget)
	defer cancel()

	var pools []nntpPool.ConnectionPool
	var releasePools func()
	var poolOnce sync.Once
	getPools := func() []nntpPool.ConnectionPool {
		poolOnce.Do(func() {
			if len(creds) > 0 {
				pools, releasePools, _ = download.AcquireSharedMulti(creds)
			}
		})
		return pools
	}
	defer func() {
		if releasePools != nil {
			releasePools()
		}
	}()

	var wg sync.WaitGroup
	for i := range results {
		select {
		case probeSem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(r indexer.Result) {
			defer wg.Done()
			defer func() { <-probeSem }()
			if v, known, reason := probeResult(ctx, getPools, sources, r); known {
				repo.SetStreamable(ctx, streamableKey(r), v, reason)
			}
		}(results[i])
	}
	wg.Wait()
}

// probeResult returns the verdict, whether it is definitive, and the reason. A
// failure to fetch or parse leaves it unknown, so a transient miss never caches
// a release as non-streamable (which would wrongly hide it).
func probeResult(ctx context.Context, getPools func() []nntpPool.ConnectionPool, sources []indexer.Source, r indexer.Result) (streamable, known bool, reason string) {
	pctx, cancel := context.WithTimeout(ctx, streamableProbeTO)
	defer cancel()
	if err := indexerRL.Wait(ctx); err != nil {
		return false, false, ""
	}
	body, _, _, err := indexer.Download(sources, indexer.DownloadRequest{Source: r.Source, ID: r.ID, NZBURL: r.NZBURL, Category: r.Category})
	if err != nil || len(body) == 0 {
		return false, false, ""
	}
	parsed, err := nzb.ParseBytes(body)
	if err != nil {
		return false, false, ""
	}
	switch kind, _ := download.Classify(parsed); kind {
	case download.KindDirect:
		return true, true, string(download.ReasonSingleFile)
	case download.KindNone:
		return false, true, string(download.ReasonNoVideo)
	}
	v := download.ProbeStreamable(pctx, getPools(), parsed)
	if v.Reason == download.ReasonUnknown {
		return false, false, ""
	}
	return v.Streamable, true, string(v.Reason)
}

func boolPtr(b bool) *bool { return &b }
