package indexer

import "net/url"

var (
	egressProxy  *url.URL
	requireProxy bool
)

// SetHTTPProxy routes external indexer requests through a forward proxy (a VPN
// egress) so a user's indexer only ever sees the proxy's IP, never Torrin's box
// IPs. Empty clears it. The system indexer (a private address) is never proxied.
func SetHTTPProxy(raw string) {
	if raw == "" {
		egressProxy = nil
		return
	}
	if u, err := url.Parse(raw); err == nil {
		egressProxy = u
	}
}

// SetRequireProxy makes external indexer clients refuse to dial when no egress
// proxy is configured, so a dropped proxy surfaces as a visible failure instead
// of silently leaking the box IP. Off by default (self-host without a proxy).
func SetRequireProxy(v bool) { requireProxy = v }
