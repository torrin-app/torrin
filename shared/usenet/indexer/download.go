package indexer

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
)

// Download and indexer-test run on the ingest node so a user's own indexer is
// only ever contacted from one Torrin IP. Services that already hit indexers
// elsewhere (the api) route through these subjects instead of dialing directly,
// which matters for indexers like althub that limit to a single source IP.
const (
	DownloadSubject = "usenet.download"
	TestSubject     = "usenet.indexer.test"
)

type DownloadRequest struct {
	UserID   string
	PlanID   string
	Source   string
	ID       string
	NZBURL   string
	Category string
}

type DownloadResponse struct {
	Body     []byte
	NotFound bool
	Upstream string
	Error    string
}

// UpstreamError is an error returned by the indexer itself (rate/slot/daily
// limit, bad key, ...) rather than a transport failure, so callers can surface
// the indexer's own message instead of a generic download failure.
type UpstreamError struct{ Message string }

func (e *UpstreamError) Error() string { return e.Message }

type TestRequest struct {
	URL      string
	APIKey   string
	SearchUA string
	GrabUA   string
}

type TestResponse struct {
	Error string
}

// PickSource resolves the indexer client for a grab/stream: by source id, then
// by the nzb url's host, then the sole configured source.
func PickSource(sources []Source, sourceID, nzbURL string) *Client {
	if c := Find(sources, sourceID); c != nil {
		return c
	}
	if host := urlHost(nzbURL); host != "" {
		for i := range sources {
			if urlHost(sources[i].Client.BaseURL()) == host {
				return sources[i].Client
			}
		}
	}
	if len(sources) == 1 {
		return sources[0].Client
	}
	return nil
}

// Download picks the source and fetches the NZB. notFound is true when no source
// matched (distinct from a fetch failure). upstream carries the indexer's own
// error message when the fetch failed because the indexer rejected it.
func Download(sources []Source, req DownloadRequest) (body []byte, notFound bool, upstream string, err error) {
	client := PickSource(sources, req.Source, req.NZBURL)
	if client == nil {
		return nil, true, "", fmt.Errorf("indexer not found")
	}
	body, err = client.DownloadNZB(&Result{ID: req.ID, NZBURL: req.NZBURL, Category: req.Category})
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return nil, false, ue.Message, err
	}
	return body, false, "", err
}

func urlHost(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// parseIndexerError returns the indexer's own error message from a response body
// that is a newznab error document or a JSON {"error":{...}} payload, or "" if
// the body is neither (e.g. an actual NZB).
func parseIndexerError(body []byte) string {
	var ax apiError
	if xml.Unmarshal(body, &ax) == nil && ax.Description != "" {
		return ax.Description
	}
	var jx struct {
		Error struct {
			Message     string `json:"message"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &jx) == nil {
		if jx.Error.Message != "" {
			return jx.Error.Message
		}
		if jx.Error.Description != "" {
			return jx.Error.Description
		}
	}
	return ""
}
