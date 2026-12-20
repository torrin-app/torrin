package par2repair

import (
	"context"
	"fmt"
	"sync"
)

// Store persists reconstructed article bytes so a repaired segment survives
// across reads and connections. Keys are opaque; PatchKey builds them.
type Store interface {
	GetPatch(ctx context.Context, key string) ([]byte, bool)
	PutPatch(ctx context.Context, key string, data []byte) error
}

// PatchKey names the reconstructed bytes of one segment of one release.
func PatchKey(releaseHash string, segment int) string {
	return fmt.Sprintf("par2patch/%s/%d", releaseHash, segment)
}

// MemStore is a concurrency-safe in-memory Store bounded by a total byte cap.
// Repaired segments live here for the length of a viewing session; durable
// persistence of a fixed release is covered by cache-time par2 repair. When the
// cap is exceeded the whole store is dropped (repairs simply rerun on demand).
type MemStore struct {
	mu    sync.Mutex
	m     map[string][]byte
	bytes int
	cap   int
}

// NewMemStore builds a store holding up to capBytes of patches (0 = 256 MiB).
func NewMemStore(capBytes int) *MemStore {
	if capBytes <= 0 {
		capBytes = 256 << 20
	}
	return &MemStore{m: map[string][]byte{}, cap: capBytes}
}

func (s *MemStore) GetPatch(_ context.Context, key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.m[key]
	return b, ok
}

func (s *MemStore) PutPatch(_ context.Context, key string, data []byte) error {
	cp := make([]byte, len(data))
	copy(cp, data)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bytes+len(cp) > s.cap {
		s.m = map[string][]byte{}
		s.bytes = 0
	}
	if _, ok := s.m[key]; !ok {
		s.bytes += len(cp)
	}
	s.m[key] = cp
	return nil
}
