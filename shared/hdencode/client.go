package hdencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/torrin-app/torrin/shared/release"
	"github.com/torrin-app/torrin/shared/safeurl"
)

const base = "https://hdencode.org"

const (
	solverBusyRetries = 6
	solverBusyBackoff = 15 * time.Second
)

var revealGate = make(chan struct{}, 1)

type Result = release.Result

type Client struct {
	http      *http.Client
	solveHTTP *http.Client
	solverURL string
	mu        sync.Mutex
	cache     map[string]entry
	cacheTTL  time.Duration
}

type entry struct {
	results []Result
	at      time.Time
}

func NewClient(solverURL string) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = safeurl.Dialer(false)
	jar, _ := cookiejar.New(nil)
	return &Client{
		http:      &http.Client{Timeout: 20 * time.Second, Transport: tr, Jar: jar},
		solveHTTP: &http.Client{Timeout: 180 * time.Second},
		solverURL: strings.TrimRight(solverURL, "/"),
		cache:     map[string]entry{},
		cacheTTL:  2 * time.Hour,
	}
}

func (c *Client) SearchMovie(ctx context.Context, imdbID string) ([]Result, error) {
	return c.search(ctx, imdbID, 0, 0)
}

func (c *Client) SearchTV(ctx context.Context, imdbID string, season, episode int) ([]Result, error) {
	return c.search(ctx, imdbID, season, episode)
}

func (c *Client) search(ctx context.Context, imdbID string, season, episode int) ([]Result, error) {
	imdbID = "tt" + strings.TrimPrefix(strings.TrimSpace(imdbID), "tt")
	c.mu.Lock()
	if e, ok := c.cache[imdbID]; ok && time.Since(e.at) < c.cacheTTL {
		c.mu.Unlock()
		return filterEp(e.results, season, episode), nil
	}
	c.mu.Unlock()

	doc, err := c.fetchDoc(ctx, base+"/?s="+url.QueryEscape(imdbID))
	if err != nil {
		return nil, err
	}
	var out []Result
	doc.Find("h5 a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		if !isPost(href) {
			return
		}
		title, size := release.SplitTitle(strings.TrimSpace(s.Text()))
		if title != "" {
			out = append(out, Result{Title: title, Size: size, SizeBytes: release.ParseSize(size), PostURL: href})
		}
	})

	c.mu.Lock()
	c.cache[imdbID] = entry{out, time.Now()}
	c.mu.Unlock()
	return filterEp(out, season, episode), nil
}

func (c *Client) Resolve(ctx context.Context, postURL, _, want string) ([][][]string, error) {
	if !isPost(postURL) {
		return nil, fmt.Errorf("not an hdencode post url")
	}
	if c.solverURL == "" {
		return nil, fmt.Errorf("hdencode solver not configured")
	}
	doc, err := c.solve(ctx, postURL)
	if err != nil {
		return nil, err
	}
	return release.BestArchive(doc, want), nil
}

func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (c *Client) solve(ctx context.Context, postURL string) (*goquery.Document, error) {
	select {
	case revealGate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-revealGate }()

	data, err := c.postSolver(ctx, "/resolve", postURL)
	if err != nil {
		return nil, fmt.Errorf("hdencode reveal: %w", err)
	}
	var out struct {
		HTML  string `json:"html"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("hdencode solver decode: %w", err)
	}
	if out.Error != "" {
		return nil, fmt.Errorf("hdencode solver: %s", out.Error)
	}
	return goquery.NewDocumentFromReader(strings.NewReader(out.HTML))
}

func (c *Client) postSolver(ctx context.Context, path, target string) ([]byte, error) {
	body, _ := json.Marshal(map[string]string{"url": target})
	var lastErr error
	for attempt := 0; attempt < solverBusyRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.solverURL+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.solveHTTP.Do(req)
		if err != nil {
			return nil, stripURL(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusServiceUnavailable {
			lastErr = fmt.Errorf("solver busy")
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(solverBusyBackoff):
			}
			continue
		}
		return data, nil
	}
	return nil, lastErr
}

func (c *Client) fetch(ctx context.Context, method, u string, body io.Reader) (*goquery.Document, error) {
	return release.FetchDoc(ctx, c.http, method, u, body)
}

// fetchDoc GETs a page through the Cloudflare-solving browser when a solver is
// configured (hdencode's front edge 403s plain requests), else fetches directly.
func (c *Client) fetchDoc(ctx context.Context, u string) (*goquery.Document, error) {
	if c.solverURL == "" {
		return c.fetch(ctx, http.MethodGet, u, nil)
	}
	html, err := c.FetchRaw(ctx, u)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(strings.NewReader(html))
}

func (c *Client) FetchRaw(ctx context.Context, pageURL string) (string, error) {
	if c.solverURL == "" {
		return "", errors.New("hdencode solver not configured")
	}
	data, err := c.postSolver(ctx, "/fetch", pageURL)
	if err != nil {
		return "", fmt.Errorf("hdencode fetch: %w", err)
	}
	var out struct {
		Body  string `json:"body"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("hdencode solver decode: %w", err)
	}
	if out.Error != "" {
		return "", fmt.Errorf("hdencode solver: %s", out.Error)
	}
	return out.Body, nil
}

func isPost(href string) bool {
	if !strings.HasPrefix(href, base+"/") {
		return false
	}
	slug := strings.Trim(strings.TrimPrefix(href, base+"/"), "/")
	if len(slug) < 8 || strings.Contains(slug, "/") {
		return false
	}
	switch slug {
	case "advanced-search", "watchlist", "request", "dmca", "contact":
		return false
	}
	return !strings.HasPrefix(slug, "category") && !strings.HasPrefix(slug, "tag")
}

func filterEp(results []Result, season, episode int) []Result {
	if season <= 0 {
		return results
	}
	var out []Result
	for _, r := range results {
		if release.MatchesEpisode(r.Title, season, episode) {
			out = append(out, r)
		}
	}
	return out
}
