package download

import (
	"bytes"
	"context"
	"io"
	"time"

	"github.com/Tensai75/nntpPool"
)

// opDeadline is the idle read timeout for one NNTP read, reset on every chunk so
// a slow-but-progressing download keeps going while a genuinely stalled provider
// trips it. The library reads with no deadline otherwise, so a stuck read would
// hold its pool connection forever and eventually wedge every fetch.
var opDeadline = 15 * time.Second

// readBody fetches and reads an article body. SetReadDeadline (safe to call
// concurrently with the read, unlike Close) bounds a stall; ctx cancel (a client
// seeking away) is picked up between chunks so the pool connection frees promptly.
func readBody(ctx context.Context, conn *nntpPool.NNTPConn, msgID string) ([]byte, error) {
	conn.SetReadDeadline(time.Now().Add(opDeadline))
	body, err := conn.Body("<" + msgID + ">")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(1 << 20)
	chunk := make([]byte, 256*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn.SetReadDeadline(time.Now().Add(opDeadline))
		n, rerr := body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
		}
		if rerr != nil {
			if rerr == io.EOF {
				conn.SetReadDeadline(time.Time{}) // clear before the conn returns to the pool
				return buf.Bytes(), nil
			}
			return nil, rerr
		}
	}
}
