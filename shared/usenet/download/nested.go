package download

import (
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/torrin-app/torrin/shared/usenet/rarfs"
)

const maxNestDepth = 2

type entryVolume struct {
	mu   sync.Mutex
	rs   io.ReadSeeker
	size int64
}

func (e *entryVolume) ReadAt(p []byte, off int64) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := e.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(e.rs, p)
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n, err
}

func (e *entryVolume) Size() (int64, error) { return e.size, nil }

func innerRarVolumes(a *rarfs.Archive) []rarfs.NamedVolume {
	var inner []rarfs.Entry
	for _, e := range a.Entries {
		if e.Streamable && isRarName(strings.ToLower(e.Name)) {
			inner = append(inner, e)
		}
	}
	if len(inner) == 0 {
		return nil
	}
	sort.Slice(inner, func(i, j int) bool { return rarVolKey(inner[i].Name) < rarVolKey(inner[j].Name) })
	vols := make([]rarfs.NamedVolume, 0, len(inner))
	for _, e := range inner {
		rs, err := a.Open(e.Name)
		if err != nil {
			return nil
		}
		vols = append(vols, rarfs.NamedVolume{
			Name:   path.Base(e.Name),
			Volume: &entryVolume{rs: rs, size: e.Size},
		})
	}
	return vols
}

// rarVolKey orders rar volumes: plain .rar first, then .r00/.r01/.../.s00..., or
// .partNN.rar for the newer naming.
func rarVolKey(name string) int {
	name = strings.ToLower(name)
	if strings.HasSuffix(name, ".rar") {
		base := strings.TrimSuffix(name, ".rar")
		if i := strings.LastIndex(base, ".part"); i >= 0 {
			if n, err := strconv.Atoi(base[i+len(".part"):]); err == nil {
				return n
			}
		}
		return 0
	}
	if n := len(name); n >= 4 && name[n-4] == '.' && name[n-3] >= 'r' && name[n-3] <= 'z' &&
		isDigit(name[n-2]) && isDigit(name[n-1]) {
		return 1 + int(name[n-3]-'r')*100 + int(name[n-2]-'0')*10 + int(name[n-1]-'0')
	}
	return 1 << 30
}
