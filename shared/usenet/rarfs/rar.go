package rarfs

import (
	"errors"
	"fmt"
	"io"

	"github.com/nwaples/rardecode/v2"
)

type Volume interface {
	io.ReaderAt
	Size() (int64, error)
}

type Entry struct {
	Name       string
	Size       int64
	Streamable bool
}

type Archive struct {
	Entries []Entry
	rfs     *rardecode.RarFS
}

func Open(vols []NamedVolume) (*Archive, error) {
	if len(vols) == 0 {
		return nil, errors.New("rarfs: no volumes")
	}
	fsys := newVolFS(vols)
	first := vols[0].Name
	files, err := rardecode.List(first, rardecode.FileSystem(fsys), rardecode.SkipCheck)
	if err != nil {
		return nil, fmt.Errorf("rarfs: list: %w", err)
	}
	rfs, err := rardecode.OpenFS(first, rardecode.FileSystem(fsys), rardecode.SkipCheck)
	if err != nil {
		return nil, fmt.Errorf("rarfs: openfs: %w", err)
	}
	a := &Archive{rfs: rfs}
	for _, f := range files {
		if f.Mode().IsDir() {
			continue
		}
		e := Entry{Name: f.Name, Size: f.UnPackedSize}
		if !f.UnKnownSize {
			e.Size = f.UnPackedSize
		}
		if size, seekable, ok := entrySize(rfs, f.Name); ok {
			e.Streamable = seekable
			if seekable {
				e.Size = size
			}
		}
		a.Entries = append(a.Entries, e)
	}
	return a, nil
}

func entrySize(rfs *rardecode.RarFS, name string) (int64, bool, bool) {
	f, err := rfs.Open(name)
	if err != nil {
		return 0, false, false
	}
	defer f.Close()
	s, ok := f.(io.Seeker)
	if !ok {
		return 0, false, true
	}
	size, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, true, true
	}
	return size, true, true
}

func (a *Archive) Open(name string) (io.ReadSeekCloser, error) {
	f, size, err := openEntry(a.rfs, name)
	if err != nil {
		return nil, err
	}
	return &readSeekCloser{rfs: a.rfs, name: name, f: f, size: size}, nil
}

func openEntry(rfs *rardecode.RarFS, name string) (io.ReadSeekCloser, int64, error) {
	f, err := rfs.Open(name)
	if err != nil {
		return nil, 0, fmt.Errorf("rarfs: open %q: %w", name, err)
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		f.Close()
		return nil, 0, fmt.Errorf("rarfs: entry %q not seekable", name)
	}
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		f.Close()
		return nil, 0, fmt.Errorf("rarfs: size %q: %w", name, err)
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, 0, fmt.Errorf("rarfs: rewind %q: %w", name, err)
	}
	return struct {
		io.ReadSeeker
		io.Closer
	}{rs, f}, size, nil
}

type readSeekCloser struct {
	rfs  *rardecode.RarFS
	name string
	f    io.ReadSeekCloser
	size int64
	pos  int64
}

func (r *readSeekCloser) Read(p []byte) (int, error) {
	n, err := r.f.Read(p)
	r.pos += int64(n)
	if errors.Is(err, rardecode.ErrShortFile) {
		err = io.EOF
	}
	return n, err
}

func (r *readSeekCloser) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.pos + offset
	case io.SeekEnd:
		abs = r.size + offset
	default:
		return 0, errors.New("rarfs: invalid whence")
	}
	if abs < 0 {
		return 0, errors.New("rarfs: negative seek")
	}
	if err := r.reopen(abs); err != nil {
		return 0, err
	}
	r.pos = abs
	return abs, nil
}

func (r *readSeekCloser) reopen(off int64) error {
	f, _, err := openEntry(r.rfs, r.name)
	if err != nil {
		return err
	}
	if off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			f.Close()
			return err
		}
	}
	r.f.Close()
	r.f = f
	return nil
}

func (r *readSeekCloser) Close() error { return r.f.Close() }
