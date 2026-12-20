package download

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/sevenzip"
	"github.com/torrin-app/torrin/shared/video"
)

func is7zName(name string) bool {
	if strings.HasSuffix(name, ".7z") {
		return true
	}
	if i := strings.LastIndex(name, ".7z."); i >= 0 {
		rest := name[i+4:]
		return len(rest) > 0 && allDigits(rest)
	}
	return false
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func sevenZPartNum(name string) int {
	n := strings.ToLower(name)
	if i := strings.LastIndex(n, ".7z."); i >= 0 {
		return digitsAt(n, i+4)
	}
	return 0
}

func open7z(ctx context.Context, pools []nntpPool.ConnectionPool, n *nzb.NZB) (io.ReaderAt, int64, error) {
	var parts []nzb.File
	for _, f := range n.Files {
		if is7zName(strings.ToLower(FileName(f))) {
			parts = append(parts, f)
		}
	}
	if len(parts) == 0 {
		return nil, 0, ErrNotDirectStreamable
	}
	sort.SliceStable(parts, func(i, j int) bool {
		return sevenZPartNum(FileName(parts[i])) < sevenZPartNum(FileName(parts[j]))
	})
	ras := make([]*FileReaderAt, len(parts))
	for i, f := range parts {
		ras[i] = NewFileReaderAt(ctx, pools, f, groupOf(f))
	}
	ra, err := newConcat(ras)
	if err != nil {
		return nil, 0, err
	}
	arc, err := sevenzip.Open(ra, ra.total)
	if err != nil {
		return nil, 0, err
	}
	e := pick7z(arc)
	if e == nil {
		return nil, 0, errors.New("usenet: no streamable video in 7z")
	}
	return io.NewSectionReader(ra, e.Offset, e.Size), e.Size, nil
}

func pick7z(a *sevenzip.Archive) *sevenzip.Entry {
	var best *sevenzip.Entry
	for i := range a.Entries {
		e := &a.Entries[i]
		if !e.Copy || !video.IsVideo(e.Name) {
			continue
		}
		if best == nil || e.Size > best.Size {
			best = e
		}
	}
	return best
}

// concatReaderAt presents a set of usenet-backed part files as one contiguous
// byte range -- a split .7z (.7z.001/.002) is just one archive sliced across posts.
type concatReaderAt struct {
	parts  []*FileReaderAt
	starts []int64
	total  int64
}

func newConcat(parts []*FileReaderAt) (*concatReaderAt, error) {
	c := &concatReaderAt{parts: parts}
	var off int64
	for _, p := range parts {
		sz, err := p.Size()
		if err != nil {
			return nil, err
		}
		c.starts = append(c.starts, off)
		off += sz
	}
	c.total = off
	return c, nil
}

func (c *concatReaderAt) ReadAt(p []byte, off int64) (int, error) {
	total := 0
	for total < len(p) {
		pos := off + int64(total)
		if pos >= c.total {
			return total, io.EOF
		}
		idx := sort.Search(len(c.starts), func(i int) bool { return c.starts[i] > pos }) - 1
		if idx < 0 {
			idx = 0
		}
		partEnd := c.total
		if idx+1 < len(c.starts) {
			partEnd = c.starts[idx+1]
		}
		want := len(p) - total
		if int64(want) > partEnd-pos {
			want = int(partEnd - pos)
		}
		n, err := c.parts[idx].ReadAt(p[total:total+want], pos-c.starts[idx])
		total += n
		if n < want {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return total, err
		}
	}
	return total, nil
}
