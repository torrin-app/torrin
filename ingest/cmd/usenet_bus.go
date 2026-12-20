package main

import (
	"context"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/bus"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/indexer"
)

// registerUsenetResponders runs indexer search, NZB download, and indexer-test on
// the ingest node so a user's own indexer is only ever contacted from one Torrin
// IP (matters for indexers like althub that limit to a single source IP).
func registerUsenetResponders(ctx context.Context, b *bus.Bus, users *auth.Store, repo *jobs.Postgres, sysURL, sysKey string, creds []download.Credentials) {
	if _, err := bus.Respond(b, indexer.SearchSubject, "ingest-usenet-search", func(req indexer.SearchRequest) indexer.SearchResponse {
		plan, _ := plans.Get(req.PlanID)
		sources := users.IndexerSources(ctx, req.UserID, plan, sysURL, sysKey)
		if len(sources) == 0 {
			return indexer.SearchResponse{Error: "no indexers"}
		}
		sctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		results := indexer.Search(sctx, sources, req.Params)
		enrichStreamable(sctx, repo, results, creds, sources)
		return indexer.SearchResponse{Results: results}
	}); err != nil {
		fatal("subscribe search", err)
	}

	if _, err := bus.Respond(b, indexer.DownloadSubject, "ingest-usenet-download", func(req indexer.DownloadRequest) indexer.DownloadResponse {
		plan, _ := plans.Get(req.PlanID)
		sources := users.IndexerSources(ctx, req.UserID, plan, sysURL, sysKey)
		body, notFound, upstream, err := indexer.Download(sources, req)
		if err != nil {
			return indexer.DownloadResponse{NotFound: notFound, Upstream: upstream, Error: err.Error()}
		}
		return indexer.DownloadResponse{Body: body}
	}); err != nil {
		fatal("subscribe download", err)
	}

	if _, err := bus.Respond(b, indexer.TestSubject, "ingest-usenet-test", func(req indexer.TestRequest) indexer.TestResponse {
		if _, err := indexer.NewClientUA(req.URL, req.APIKey, req.SearchUA, req.GrabUA).SearchQuery("test", "2000", 0, 5); err != nil {
			return indexer.TestResponse{Error: err.Error()}
		}
		return indexer.TestResponse{}
	}); err != nil {
		fatal("subscribe indexer test", err)
	}
}
