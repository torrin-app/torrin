package server

import (
	"context"
	"time"
)

const (
	downloadIdle   = 3 * time.Hour
	downloadMaxAge = 7 * 24 * time.Hour
)

type downloadTokens interface {
	TouchDownloadLink(ctx context.Context, token string, idle, maxAge time.Duration) (bool, error)
}

func (s *Server) SetDownloadTokens(t downloadTokens) { s.dlTokens = t }

// downloadExpired reports whether a direct-download token has gone idle or aged
// out. It fails open: a DB error never blocks a download, since the signed URL's
// own expiry still caps the link at maxAge.
func (s *Server) downloadExpired(ctx context.Context, token string) bool {
	if token == "" || s.dlTokens == nil {
		return false
	}
	ok, err := s.dlTokens.TouchDownloadLink(ctx, token, downloadIdle, downloadMaxAge)
	return err == nil && !ok
}
