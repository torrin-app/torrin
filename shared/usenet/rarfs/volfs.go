package rarfs

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"time"
)

type NamedVolume struct {
	Name string
	Volume
}

type volFS struct {
	vols []NamedVolume
}

func newVolFS(vols []NamedVolume) *volFS {
	return &volFS{vols: vols}
}

func (f *volFS) Open(name string) (fs.File, error) {
	base := path.Base(name)
	for i := range f.vols {
		if path.Base(f.vols[i].Name) == base {
			return newVolFile(base, f.vols[i].Volume)
		}
	}
	if idx := volIndex(base); idx >= 0 && idx < len(f.vols) {
		return newVolFile(base, f.vols[idx].Volume)
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func volIndex(name string) int {
	n := len(name)
	start, end := -1, -1
	for i := n - 1; i >= 0; i-- {
		if name[i] >= '0' && name[i] <= '9' {
			if end < 0 {
				end = i + 1
			}
			start = i
		} else if end >= 0 {
			break
		}
	}
	if start < 0 {
		return -1
	}
	num := 0
	for i := start; i < end; i++ {
		num = num*10 + int(name[i]-'0')
	}
	if num > 0 {
		return num - 1
	}
	return 0
}

type volFile struct {
	name string
	vol  Volume
	size int64
	off  int64
}

func newVolFile(name string, vol Volume) (*volFile, error) {
	size, err := vol.Size()
	if err != nil {
		return nil, err
	}
	return &volFile{name: name, vol: vol, size: size}, nil
}

func (f *volFile) Read(p []byte) (int, error) {
	if f.off >= f.size {
		return 0, io.EOF
	}
	n, err := f.vol.ReadAt(p, f.off)
	f.off += int64(n)
	if err != nil && errors.Is(err, io.EOF) && n > 0 {
		err = nil
	}
	return n, err
}

func (f *volFile) ReadAt(p []byte, off int64) (int, error) {
	return f.vol.ReadAt(p, off)
}

func (f *volFile) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = f.off + offset
	case io.SeekEnd:
		abs = f.size + offset
	default:
		return 0, errors.New("rarfs: invalid whence")
	}
	if abs < 0 {
		return 0, errors.New("rarfs: negative seek")
	}
	f.off = abs
	return abs, nil
}

func (f *volFile) Stat() (fs.FileInfo, error) { return volInfo{name: f.name, size: f.size}, nil }

func (f *volFile) Close() error { return nil }

type volInfo struct {
	name string
	size int64
}

func (i volInfo) Name() string       { return i.name }
func (i volInfo) Size() int64        { return i.size }
func (i volInfo) Mode() fs.FileMode  { return 0o444 }
func (i volInfo) ModTime() time.Time { return time.Time{} }
func (i volInfo) IsDir() bool        { return false }
func (i volInfo) Sys() any           { return nil }
