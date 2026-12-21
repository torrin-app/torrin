package onefichier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

var apiBase = "https://api.1fichier.com/v1"

var ErrNotAvailable = errors.New("1fichier: file not available")

type Client struct {
	key  string
	http *http.Client
}

func New(apiKey string) *Client {
	if apiKey == "" {
		return nil
	}
	return &Client{key: apiKey, http: &http.Client{Timeout: 45 * time.Second}}
}

func IsURL(link string) bool {
	return strings.Contains(strings.ToLower(link), "1fichier.com")
}

func (c *Client) DirectLink(ctx context.Context, fileURL, password string) (string, string, int64, error) {
	name, size, err := c.info(ctx, fileURL, password)
	if err != nil {
		return "", "", 0, err
	}
	dl, err := c.token(ctx, fileURL, password)
	if err != nil {
		return "", "", 0, err
	}
	return name, dl, size, nil
}

func (c *Client) info(ctx context.Context, fileURL, password string) (string, int64, error) {
	var r struct {
		Status   string `json:"status"`
		Filename string `json:"filename"`
		Size     int64  `json:"size"`
	}
	if err := c.post(ctx, "/file/info.cgi", fileURL, password, &r); err != nil {
		return "", 0, err
	}
	if r.Status == "KO" || r.Filename == "" {
		return "", 0, ErrNotAvailable
	}
	return r.Filename, r.Size, nil
}

func (c *Client) token(ctx context.Context, fileURL, password string) (string, error) {
	var r struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		URL     string `json:"url"`
	}
	if err := c.post(ctx, "/download/get_token.cgi", fileURL, password, &r); err != nil {
		return "", err
	}
	if r.Status != "OK" || r.URL == "" {
		if r.Message != "" {
			return "", errors.New("1fichier: " + r.Message)
		}
		return "", ErrNotAvailable
	}
	return r.URL, nil
}

func (c *Client) post(ctx context.Context, endpoint, fileURL, password string, out any) error {
	payload := map[string]string{"url": fileURL}
	if password != "" {
		payload["pass"] = password
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}
