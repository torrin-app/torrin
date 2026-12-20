package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/cinemeta"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/usenet/indexer"
)

const usenetMaxPage = 100

var usenetMeta = cinemeta.NewClient()

func (s *Server) registerUsenetSearchRoutes(mux *http.ServeMux, authMW func(http.Handler) http.Handler) {
	mux.Handle("GET /api/usenet/search", authMW(http.HandlerFunc(s.usenetSearch)))
	mux.Handle("GET /api/usenet/cached", authMW(http.HandlerFunc(s.usenetCached)))
	mux.Handle("POST /api/usenet/grab", authMW(http.HandlerFunc(s.usenetGrab)))
	mux.Handle("POST /api/usenet/stream", authMW(http.HandlerFunc(s.streamUsenetResult)))
	mux.Handle("POST /api/usenet/indexer/test", authMW(http.HandlerFunc(s.testIndexer)))
	mux.Handle("POST /api/usenet/indexer", authMW(http.HandlerFunc(s.setIndexer)))
	mux.Handle("GET /api/usenet/indexer", authMW(http.HandlerFunc(s.getIndexer)))
	mux.Handle("DELETE /api/usenet/indexer", authMW(http.HandlerFunc(s.delIndexer)))
	mux.Handle("GET /api/usenet/indexers", authMW(http.HandlerFunc(s.listIndexers)))
	mux.Handle("POST /api/usenet/indexers", authMW(http.HandlerFunc(s.addIndexer)))
	mux.Handle("POST /api/usenet/indexers/test", authMW(http.HandlerFunc(s.testIndexer)))
	mux.Handle("PUT /api/usenet/indexers/{id}", authMW(http.HandlerFunc(s.editIndexer)))
	mux.Handle("DELETE /api/usenet/indexers/{id}", authMW(http.HandlerFunc(s.deleteIndexerH)))
	mux.Handle("POST /api/usenet/indexers/{id}/toggle", authMW(http.HandlerFunc(s.toggleIndexerH)))
	mux.Handle("GET /api/usenet/providers", authMW(http.HandlerFunc(s.listProviders)))
	mux.Handle("POST /api/usenet/providers", authMW(http.HandlerFunc(s.addProvider)))
	mux.Handle("POST /api/usenet/providers/test", authMW(http.HandlerFunc(s.testProvider)))
	mux.Handle("PUT /api/usenet/providers/{id}", authMW(http.HandlerFunc(s.editProvider)))
	mux.Handle("DELETE /api/usenet/providers/{id}", authMW(http.HandlerFunc(s.deleteProviderH)))
	mux.Handle("POST /api/usenet/providers/{id}/toggle", authMW(http.HandlerFunc(s.toggleProviderH)))
	mux.Handle("GET /api/usenet/system-indexer", authMW(http.HandlerFunc(s.getSystemIndexer)))
	mux.Handle("POST /api/usenet/system-indexer/toggle", authMW(http.HandlerFunc(s.toggleSystemIndexer)))
}

func (s *Server) resolveSources(ctx context.Context, userID string, plan plans.Plan) []indexer.Source {
	return s.Users.IndexerSources(ctx, userID, plan, s.IndexerURL, s.IndexerKey)
}

func (s *Server) usenetSearch(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	if plans.UsenetBlocked(user.ID) {
		web.WriteError(w, 503, "usenet is temporarily disabled, it will be back soon")
		return
	}
	sources := s.resolveSources(r.Context(), user.ID, plan)
	if len(sources) == 0 {
		web.WriteError(w, 400, "configure a usenet indexer first")
		return
	}
	q := r.URL.Query()
	season, _ := strconv.Atoi(q.Get("season"))
	episode, _ := strconv.Atoi(q.Get("ep"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit > usenetMaxPage {
		limit = usenetMaxPage
	}
	p := indexer.Params{IMDB: q.Get("imdb"), Query: q.Get("q"), Title: q.Get("title"), Cat: q.Get("cat"), Season: season, Episode: episode, Offset: offset, Limit: limit, Source: q.Get("source"), NoDedup: q.Get("dedup") == "false"}
	if p.IMDB == "" && p.Query == "" {
		web.WriteError(w, 400, "provide imdb, q, or imdb+season+ep")
		return
	}
	if p.Source != "" && indexer.Find(sources, p.Source) == nil {
		web.WriteError(w, 404, "indexer not found")
		return
	}
	if p.Title == "" && p.IMDB != "" {
		ct := "movie"
		if p.Season > 0 && p.Episode > 0 {
			ct = "series"
		}
		if t, err := usenetMeta.Title(r.Context(), p.IMDB, ct); err == nil && t != "" {
			p.Title = t
		}
	}
	results := s.usenetResults(r.Context(), user.ID, plan.ID, sources, p)
	s.markCachedResults(r.Context(), p.IMDB, results)
	w.Header().Set("X-Offset", strconv.Itoa(offset))
	w.Header().Set("X-Limit", strconv.Itoa(limit))
	w.Header().Set("X-Result-Count", strconv.Itoa(len(results)))
	web.WriteJSON(w, 200, results)
}

// markCachedResults flags search results whose release is already downloaded, so
// clients can show a cached marker instead of listing the same file twice (once
// cached, once as a plain grab). Match is by normalized release name against the
// shared cache for this title -- the same signal the /cached endpoint uses --
// which works for system-indexer results whose nzb_url is redacted.
func (s *Server) markCachedResults(ctx context.Context, imdb string, results []indexer.Result) {
	if s.JobsPG == nil || imdb == "" || len(results) == 0 {
		return
	}
	want := map[string]bool{}
	for i := range results {
		want[normRelease(results[i].Title)] = false
	}
	list, err := s.JobsPG.ListByIMDB(ctx, imdb)
	if err != nil {
		return
	}
	for _, j := range list {
		if j.Source != jobs.SourceUsenet {
			continue
		}
		n := normRelease(j.Name)
		if cached, tracked := want[n]; !tracked || cached {
			continue
		}
		if manifest.Playable(ctx, s.Store, j.InfoHash) {
			want[n] = true
		}
	}
	for i := range results {
		if want[normRelease(results[i].Title)] {
			results[i].Cached = true
		}
	}
}

func normRelease(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type busRequester interface {
	RequestJSON(subject string, payload any, timeout time.Duration) ([]byte, error)
}

func (s *Server) usenetResults(ctx context.Context, userID, planID string, sources []indexer.Source, p indexer.Params) []indexer.Result {
	if rq, ok := s.Bus.(busRequester); ok {
		req := indexer.SearchRequest{UserID: userID, PlanID: planID, Params: p}
		if data, err := rq.RequestJSON(indexer.SearchSubject, req, 22*time.Second); err == nil {
			var resp indexer.SearchResponse
			if json.Unmarshal(data, &resp) == nil && resp.Error == "" {
				if resp.Results == nil {
					return []indexer.Result{}
				}
				return redactSystemNZB(resp.Results)
			}
		}
	}
	return redactSystemNZB(indexer.Search(ctx, sources, p))
}

func redactSystemNZB(results []indexer.Result) []indexer.Result {
	for i := range results {
		if results[i].Source == "system" {
			results[i].NZBURL = ""
		}
	}
	return results
}

func parseCachedTarget(raw string) (imdb string, season, episode int) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(raw), "tt"), ":")
	imdb = parts[0]
	if len(parts) >= 3 {
		season, _ = strconv.Atoi(parts[1])
		episode, _ = strconv.Atoi(parts[2])
	}
	return
}

func cachedStreamResult(job *jobs.Job, stream jobs.Stream) map[string]any {
	return map[string]any{
		"name":       job.Name,
		"file_name":  stream.FileName,
		"size":       stream.Size,
		"info_hash":  job.InfoHash,
		"signed_url": stream.SignedURL,
	}
}

func (s *Server) usenetCached(w http.ResponseWriter, r *http.Request) {
	if plans.UsenetBlocked(middleware.GetUser(r).ID) {
		web.WriteJSON(w, 200, []any{})
		return
	}
	imdb, season, episode := parseCachedTarget(r.URL.Query().Get("imdb"))
	if imdb == "" {
		web.WriteJSON(w, 200, []any{})
		return
	}
	list, err := s.JobsPG.ListByIMDB(r.Context(), imdb)
	if err != nil {
		web.WriteError(w, 500, "cached lookup failed")
		return
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, j := range list {
		if j.Source != jobs.SourceUsenet || seen[j.InfoHash] {
			continue
		}
		seen[j.InfoHash] = true
		for _, st := range s.signStreams(j, r) {
			if season > 0 && episode > 0 && !episodeMatch(j, st.FileName, season, episode) {
				continue
			}
			out = append(out, cachedStreamResult(j, st))
		}
	}
	web.WriteJSON(w, 200, out)
}

func (s *Server) usenetGrab(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	plan := middleware.GetPlan(r)
	if plans.UsenetBlocked(user.ID) {
		web.WriteError(w, 503, "usenet is temporarily disabled, it will be back soon")
		return
	}
	sources := s.resolveSources(r.Context(), user.ID, plan)
	if len(sources) == 0 {
		web.WriteError(w, 400, "configure a usenet indexer first")
		return
	}
	var req struct {
		ID       string `json:"id"`
		Source   string `json:"source"`
		NZBURL   string `json:"nzb_url"`
		Title    string `json:"title"`
		IMDBID   string `json:"imdb_id"`
		Category string `json:"category"`
		Explicit bool   `json:"explicit"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" {
		web.WriteError(w, 400, "id required")
		return
	}
	if req.Source == "system" {
		req.NZBURL = ""
	}
	nzbData, notFound, upstream, err := s.downloadNZB(r.Context(), user.ID, plan.ID, sources, req.Source, req.ID, req.NZBURL, req.Category)
	if notFound {
		web.WriteError(w, 404, "indexer not found")
		return
	}
	if upstream != "" {
		web.WriteError(w, 502, "indexer: "+upstream)
		return
	}
	if err != nil {
		web.WriteError(w, 502, "failed to download NZB")
		return
	}
	imdb, _, _ := parseCachedTarget(req.IMDBID)
	s.ingestNZB(w, r, user, plan, nzbData, req.Title, imdb, req.Explicit, req.NZBURL)
}

// downloadNZB fetches an NZB for a grab/stream. notFound is true when no source
// matched; upstream carries the indexer's own error message when it rejected the
// fetch. The fetch is direct -- the egress proxy already gives one IP, so there's
// no reason to hop through ingest over the bus, and routing a large release's NZB
// over the bus blew the message-size limit and stalled the grab.
func (s *Server) downloadNZB(ctx context.Context, userID, planID string, sources []indexer.Source, source, id, nzbURL, category string) ([]byte, bool, string, error) {
	return indexer.Download(sources, indexer.DownloadRequest{Source: source, ID: id, NZBURL: nzbURL, Category: category})
}

func (s *Server) testIndexerConn(url, apiKey, searchUA, grabUA string) error {
	if rq, ok := s.Bus.(busRequester); ok {
		req := indexer.TestRequest{URL: url, APIKey: apiKey, SearchUA: searchUA, GrabUA: grabUA}
		if data, err := rq.RequestJSON(indexer.TestSubject, req, 20*time.Second); err == nil {
			var resp indexer.TestResponse
			if json.Unmarshal(data, &resp) == nil {
				if resp.Error != "" {
					return errors.New(resp.Error)
				}
				return nil
			}
		}
	}
	_, err := indexer.NewClientUA(url, apiKey, searchUA, grabUA).SearchQuery("test", "2000", 0, 5)
	return err
}

func normalizeIndexerURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	u = strings.TrimSuffix(u, "/api")
	return strings.TrimRight(u, "/")
}
