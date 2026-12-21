package cairn

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	gopar "github.com/javi11/gopar-turbo/par2"
	"github.com/torrin-app/torrin/shared/usenet/post"
)

// par2Set builds a single-file PAR2 recovery set for a cairn's lone video file
// and returns it as post inputs to be posted alongside the content. The named
// *.par2 files let the stream-side repairer find and reconstruct an article
// that rots or goes missing. Caller must invoke cleanup once posting is done.
func (a *Archiver) par2Set(ctx context.Context, key, name string, sliceSize int) (files []post.FileInput, cleanup func(), err error) {
	dir, err := os.MkdirTemp(a.par2Tmp, "cairn-par2-")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { os.RemoveAll(dir) }

	srcPath := filepath.Join(dir, filepath.Base(name))
	if err := a.copyToFile(ctx, key, srcPath); err != nil {
		cleanup()
		return nil, nil, err
	}

	parPath := srcPath + ".par2"
	opts := gopar.CreateOptions{SliceByteCount: sliceSize, NumParityShards: a.par2Shards}
	if err := gopar.Create(parPath, []string{srcPath}, opts); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("par2 create: %w", err)
	}

	entries, err := filepath.Glob(filepath.Join(dir, "*.par2"))
	if err != nil || len(entries) == 0 {
		cleanup()
		return nil, nil, fmt.Errorf("par2 output missing")
	}
	for _, p := range entries {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		path := p
		files = append(files, post.FileInput{
			Name: filepath.Base(path), Size: info.Size(),
			Open: func() (io.ReadCloser, error) { return os.Open(path) },
		})
	}
	return files, cleanup, nil
}

func (a *Archiver) copyToFile(ctx context.Context, key, dst string) error {
	rc, err := a.store.GetReader(ctx, key)
	if err != nil {
		return err
	}
	defer rc.Close()
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, rc); err != nil {
		return err
	}
	return nil
}
