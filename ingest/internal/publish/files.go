package publish

import (
	"log/slog"
	"os"

	"github.com/torrin-app/torrin/shared/jobs"
)

func usableFiles(job *jobs.Job, files []File) []File {
	var kept []File
	for _, f := range files {
		if f.Size < minVideoFileSize {
			slog.Warn("publish: dropping undersized file", "name", f.Name, "bytes", f.Size)
			if !job.Seed {
				os.Remove(f.Path)
			}
			continue
		}
		kept = append(kept, f)
	}
	return kept
}
