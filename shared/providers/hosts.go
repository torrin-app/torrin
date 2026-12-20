package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"time"
)

type Host struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Domains []string `json:"domains"`
	Up      *bool    `json:"up"`
}

// ipv4Client forces IPv4 for RealDebrid calls. RD binds the account to a single
// IP and rejects an unexpected one (ip_not_allowed); its API sometimes resolves
// to IPv6, so pin to IPv4 to stay on the authorized IP.
func ipv4Client(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: timeout}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return d.DialContext(ctx, "tcp4", addr)
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

// FetchHostsRD returns the supported-hoster list from RealDebrid's status
// endpoint, mapped to our own Host shape (no provider branding leaks out).
func FetchHostsRD(ctx context.Context, rdKey string) ([]Host, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.real-debrid.com/rest/1.0/hosts/status", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+rdKey)
	resp, err := ipv4Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("realdebrid hosts (%d)", resp.StatusCode)
	}
	var m map[string]struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("realdebrid hosts: %w", err)
	}
	out := make([]Host, 0, len(m))
	for domain, h := range m {
		up := h.Status == "up"
		name := h.Name
		if name == "" {
			name = domain
		}
		out = append(out, Host{Name: name, Type: "premium", Domains: []string{domain}, Up: &up})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func FetchHosts(ctx context.Context) ([]Host, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adBase+"/v4/hosts?agent=torrin", nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var r struct {
		Status string `json:"status"`
		Data   struct {
			Hosts map[string]struct {
				Name    string   `json:"name"`
				Type    string   `json:"type"`
				Domains []string `json:"domains"`
				Status  *bool    `json:"status"`
			} `json:"hosts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("alldebrid hosts: %s", body)
	}
	out := make([]Host, 0, len(r.Data.Hosts))
	for _, h := range r.Data.Hosts {
		out = append(out, Host{Name: h.Name, Type: h.Type, Domains: h.Domains, Up: h.Status})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
