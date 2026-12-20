package indexer

import (
	"net/http"
	"testing"
)

func TestHTTPProxyExternalOnly(t *testing.T) {
	SetHTTPProxy("http://proxy:8888")
	defer SetHTTPProxy("")

	req, _ := http.NewRequest("GET", "https://api.althub.co.za/api", nil)

	ext := NewClient("https://api.althub.co.za", "k")
	if p, _ := ext.httpClient.Transport.(*http.Transport).Proxy(req); p == nil || p.Host != "proxy:8888" {
		t.Errorf("external indexer should route through the egress proxy, got %v", p)
	}

	sys := NewSystemClient("http://10.9.0.5:5076", "k")
	if p, _ := sys.httpClient.Transport.(*http.Transport).Proxy(req); p != nil && p.Host == "proxy:8888" {
		t.Error("system indexer must not use the egress proxy")
	}
}

func TestRequireProxyFailsClosed(t *testing.T) {
	SetHTTPProxy("")
	SetRequireProxy(true)
	defer SetRequireProxy(false)

	ext := NewClient("https://api.althub.co.za", "k")
	if !ext.noEgress {
		t.Fatal("external indexer with require-proxy and no proxy must refuse to dial")
	}
	if _, err := ext.get("https://api.althub.co.za/api", "ua"); err == nil {
		t.Fatal("get must fail closed instead of leaking the box IP")
	}

	if NewSystemClient("http://10.9.0.5:5076", "k").noEgress {
		t.Error("system (local) indexer must still dial without a proxy")
	}
}
