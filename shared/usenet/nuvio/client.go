package nuvio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type Client struct {
	base  string
	token string
	hc    *http.Client
}

func NewClient(base, token string) *Client {
	return &Client{base: base, token: token, hc: &http.Client{}}
}

func (c *Client) Base() string { return c.base }

type Config struct {
	Profile               string
	MaxConnections        int
	ReadAhead             int
	HoleFilling           bool
	MaxMissingArticles    int
	MaxConsecutiveMissing int
	FastMKVStartup        bool
	CacheNZB              bool
	AllowPrivateNetwork   bool
}

func DefaultConfig() Config {
	return Config{
		Profile:               "throughput",
		MaxConnections:        40,
		ReadAhead:             16,
		HoleFilling:           true,
		MaxMissingArticles:    40,
		MaxConsecutiveMissing: 6,
		FastMKVStartup:        true,
		CacheNZB:              true,
		AllowPrivateNetwork:   true,
	}
}

type Selection struct {
	FileIdx     *int
	MustInclude string
	Season      int
	Episode     int
}

type Session struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
}

type wireConfig struct {
	Profile               string `json:"profile"`
	ReadAhead             int    `json:"readAhead"`
	MaxConnections        int    `json:"maxConnections"`
	FastMKVStartup        bool   `json:"fastMkvStartup"`
	CacheNZB              bool   `json:"cacheNzb"`
	HoleFilling           bool   `json:"holeFilling"`
	MaxMissingArticles    int    `json:"maxMissingArticles"`
	MaxConsecutiveMissing int    `json:"maxConsecutiveMissing"`
	AllowPrivateNetwork   bool   `json:"allowPrivateNetwork"`
}

type openRequest struct {
	NZBURL          string     `json:"nzbUrl"`
	Servers         []string   `json:"servers"`
	Config          wireConfig `json:"config"`
	CacheScope      string     `json:"cacheScope,omitempty"`
	FileIdx         *int       `json:"fileIdx"`
	FileMustInclude string     `json:"fileMustInclude,omitempty"`
	Season          int        `json:"season,omitempty"`
	Episode         int        `json:"episode,omitempty"`
}

func (c *Client) Open(ctx context.Context, nzbURL string, servers []string, cfg Config, sel Selection, scope string) (*Session, error) {
	body := openRequest{
		NZBURL:  nzbURL,
		Servers: servers,
		Config: wireConfig{
			Profile:               cfg.Profile,
			ReadAhead:             cfg.ReadAhead,
			MaxConnections:        cfg.MaxConnections,
			FastMKVStartup:        cfg.FastMKVStartup,
			CacheNZB:              cfg.CacheNZB,
			HoleFilling:           cfg.HoleFilling,
			MaxMissingArticles:    cfg.MaxMissingArticles,
			MaxConsecutiveMissing: cfg.MaxConsecutiveMissing,
			AllowPrivateNetwork:   cfg.AllowPrivateNetwork,
		},
		CacheScope:      scope,
		FileIdx:         sel.FileIdx,
		FileMustInclude: sel.MustInclude,
		Season:          sel.Season,
		Episode:         sel.Episode,
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/sessions", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nuvio open: status %d", resp.StatusCode)
	}
	var s Session
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return nil, err
	}
	if s.Path == "" {
		return nil, fmt.Errorf("nuvio open: empty stream path")
	}
	return &s, nil
}

func (c *Client) StreamURL(s *Session) string {
	return c.base + s.Path
}

func (c *Client) Delete(ctx context.Context, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.base+"/sessions/"+id, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/health", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("nuvio health: status %d", resp.StatusCode)
	}
	return nil
}
