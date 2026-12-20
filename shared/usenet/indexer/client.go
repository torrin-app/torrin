package indexer

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/safeurl"
	"github.com/torrin-app/torrin/shared/useragent"
)

// Indexer requests are idempotent GETs, so transient upstream failures
// (connection errors, 429, 5xx) are safely retried with exponential backoff and
// full jitter before giving up. Aggregators like altHUB rate-limit concurrent
// requests, so a momentary denial surfaces as a 502 to the user without this.
const (
	getAttempts  = 3
	getBaseDelay = 500 * time.Millisecond
	getMaxDelay  = 3 * time.Second
)

func retryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code == http.StatusRequestTimeout || code >= 500
}

func getRetryDelay(attempt int) time.Duration {
	window := getBaseDelay << (attempt - 1)
	if window > getMaxDelay {
		window = getMaxDelay
	}
	return time.Duration(rand.Int63n(int64(window) + 1))
}

type Client struct {
	baseURL    string
	apiKey     string
	searchUA   string
	grabUA     string
	system     bool
	noEgress   bool
	httpClient *http.Client
}

type Result struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Size      int64     `json:"size"`
	PubDate   time.Time `json:"pub_date"`
	NZBURL    string    `json:"nzb_url"`
	Category  string    `json:"category"`
	IMDBID    string    `json:"imdb_id,omitempty"`
	IMDBTitle string    `json:"imdb_title,omitempty"`
	IMDBYear  int       `json:"imdb_year,omitempty"`
	Grabs     int       `json:"grabs"`
	Source    string    `json:"source,omitempty"`
	Indexer   string    `json:"indexer,omitempty"`
	Cached    bool      `json:"cached,omitempty"`
	// Streamable is nil when unprobed, else whether the release plays directly.
	Streamable *bool `json:"streamable,omitempty"`
}

func NewClient(baseURL, apiKey string) *Client {
	return newClient(baseURL, apiKey, "", "", false)
}

func NewClientUA(baseURL, apiKey, searchUA, grabUA string) *Client {
	return newClient(baseURL, apiKey, searchUA, grabUA, false)
}

func NewTestClient(baseURL, apiKey string) *Client {
	return newClient(baseURL, apiKey, "", "", true)
}

func NewSystemClient(baseURL, apiKey string) *Client {
	c := newClient(baseURL, apiKey, "", "", true)
	c.system = true
	return c
}

func newClient(baseURL, apiKey, searchUA, grabUA string, allowLocal bool) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	noEgress := false
	if egressProxy != nil && !allowLocal {
		// Dial the trusted proxy (allow its private address); the proxy/VPN then
		// reaches the real indexer, so Torrin's own IP never appears to it.
		transport.Proxy = http.ProxyURL(egressProxy)
		transport.DialContext = safeurl.Dialer(true)
	} else {
		noEgress = !allowLocal && requireProxy
		transport.DialContext = safeurl.Dialer(allowLocal)
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		searchUA:   cmp.Or(searchUA, useragent.Indexer),
		grabUA:     grabUA,
		noEgress:   noEgress,
		httpClient: &http.Client{Timeout: 15 * time.Second, Transport: transport},
	}
}

func (c *Client) BaseURL() string {
	if c == nil {
		return ""
	}
	return c.baseURL
}

func ValidateURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("only http/https allowed")
	}
	ips, err := net.LookupHost(u.Hostname())
	if err != nil {
		return fmt.Errorf("DNS lookup failed: %w", err)
	}
	for _, ipStr := range ips {
		if ip := net.ParseIP(ipStr); ip != nil && safeurl.Blocked(ip) {
			return fmt.Errorf("private/internal addresses not allowed")
		}
	}
	return nil
}

func (c *Client) query(t string, extra url.Values, offset, limit int) ([]Result, error) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 50
	}
	extra.Set("t", t)
	extra.Set("extended", "1")
	extra.Set("offset", strconv.Itoa(offset))
	extra.Set("limit", strconv.Itoa(limit))
	extra.Set("apikey", c.apiKey)
	return c.search(extra)
}

func (c *Client) SearchMovie(imdbID string, offset, limit int) ([]Result, error) {
	return c.query("movie", url.Values{
		"imdbid": {strings.TrimPrefix(imdbID, "tt")},
		"cat":    {"2000,2040,2045,2050"},
	}, offset, limit)
}

func (c *Client) SearchTV(imdbID string, season, episode, offset, limit int) ([]Result, error) {
	return c.query("tvsearch", url.Values{
		"imdbid": {strings.TrimPrefix(imdbID, "tt")},
		"season": {strconv.Itoa(season)},
		"ep":     {strconv.Itoa(episode)},
		"cat":    {"5000,5040,5045,5070"},
	}, offset, limit)
}

func (c *Client) SearchQuery(query, categories string, offset, limit int) ([]Result, error) {
	if categories == "" {
		categories = "2000,5000,5070"
	}
	return c.query("search", url.Values{
		"q":   {query},
		"cat": {categories},
	}, offset, limit)
}

func (c *Client) DownloadNZB(result *Result) ([]byte, error) {
	nzbURL := result.NZBURL
	if nzbURL == "" {
		nzbURL = fmt.Sprintf("%s/api?t=get&id=%s&apikey=%s", c.baseURL, result.ID, c.apiKey)
	}
	resp, err := c.get(nzbURL, c.resolveGrabUA(result.Category))
	if err != nil {
		return nil, fmt.Errorf("download nzb: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	// Indexers report rejections (daily/slot limits, bad key) either as a non-200
	// or, annoyingly, as a 200 with an error document in place of the NZB. Surface
	// the indexer's own message so it isn't mistaken for a Torrin failure.
	if msg := parseIndexerError(body); msg != "" {
		return nil, &UpstreamError{Message: msg}
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("download nzb: status %d", resp.StatusCode)
	}
	return body, nil
}

func (c *Client) resolveGrabUA(category string) string {
	if c.grabUA != "" {
		return c.grabUA
	}
	return useragent.GrabUAForCategory(category)
}

func (c *Client) get(rawURL, userAgent string) (*http.Response, error) {
	if c.noEgress {
		return nil, fmt.Errorf("indexer egress proxy required but not configured")
	}
	defer c.acquire()()
	var lastErr error
	for attempt := 1; attempt <= getAttempts; attempt++ {
		if attempt > 1 {
			time.Sleep(getRetryDelay(attempt - 1))
		}
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if retryableStatus(resp.StatusCode) && attempt < getAttempts {
			lastErr = fmt.Errorf("upstream status %d", resp.StatusCode)
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, lastErr
}

func (c *Client) search(params url.Values) ([]Result, error) {
	resp, err := c.get(fmt.Sprintf("%s/api?%s", c.baseURL, params.Encode()), c.searchUA)
	if err != nil {
		return nil, fmt.Errorf("indexer request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("indexer error (%d): %s", resp.StatusCode, body)
	}

	var apiErr apiError
	if xml.Unmarshal(body, &apiErr) == nil && apiErr.Code != 0 {
		return nil, fmt.Errorf("indexer api error %d: %s", apiErr.Code, apiErr.Description)
	}
	var rss rssResponse
	if err := xml.Unmarshal(body, &rss); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	var results []Result
	for _, item := range rss.Channel.Items {
		r := Result{Title: item.Title, NZBURL: item.Link, PubDate: parseDate(item.PubDate)}
		if item.Enclosure.URL != "" {
			r.NZBURL = item.Enclosure.URL
			r.Size = item.Enclosure.Length
		}
		for _, attr := range item.Attrs {
			switch attr.Name {
			case "guid":
				r.ID = attr.Value
			case "size":
				if s, e := strconv.ParseInt(attr.Value, 10, 64); e == nil {
					r.Size = s
				}
			case "category":
				r.Category = attr.Value
			case "imdb":
				r.IMDBID = attr.Value
			case "imdbtitle":
				r.IMDBTitle = attr.Value
			case "imdbyear":
				if y, e := strconv.Atoi(attr.Value); e == nil {
					r.IMDBYear = y
				}
			case "grabs":
				if g, e := strconv.Atoi(attr.Value); e == nil {
					r.Grabs = g
				}
			}
		}
		if r.ID == "" {
			r.ID = extractGUID(item.GUID.Value)
		}
		results = append(results, r)
	}
	return results, nil
}

func parseDate(s string) time.Time {
	for _, f := range []string{time.RFC1123Z, time.RFC1123, "Mon, 02 Jan 2006 15:04:05 -0700", "Mon, 02 Jan 2006 15:04:05 MST"} {
		if t, err := time.Parse(f, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func extractGUID(link string) string {
	parts := strings.Split(strings.TrimRight(link, "/"), "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return link
}

type apiError struct {
	XMLName     xml.Name `xml:"error"`
	Code        int      `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

type rssResponse struct {
	XMLName xml.Name   `xml:"rss"`
	Channel rssChannel `xml:"channel"`
}
type rssChannel struct {
	Items []rssItem `xml:"item"`
}
type rssItem struct {
	Title     string       `xml:"title"`
	Link      string       `xml:"link"`
	GUID      rssGUID      `xml:"guid"`
	PubDate   string       `xml:"pubDate"`
	Enclosure rssEnclosure `xml:"enclosure"`
	Attrs     []nzbAttr    `xml:"http://www.newznab.com/DTD/2010/feeds/attributes/ attr"`
}
type rssGUID struct {
	Value string `xml:",chardata"`
}
type rssEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}
type nzbAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}
