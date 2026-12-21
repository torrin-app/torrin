package hoster

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/torrin-app/torrin/ingest/internal/jobrun"
	"github.com/torrin-app/torrin/ingest/internal/publish"
	"github.com/torrin-app/torrin/ingest/internal/screen"
	"github.com/torrin-app/torrin/shared/bus"
	"github.com/torrin-app/torrin/shared/events"
	"github.com/torrin-app/torrin/shared/failure"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/onefichier"
	"github.com/torrin-app/torrin/shared/providers"
	"github.com/torrin-app/torrin/shared/rapidgator"
	"github.com/torrin-app/torrin/shared/usenet/postproc"
	"github.com/torrin-app/torrin/shared/video"
)

type ADKeyFor func(context.Context, *jobs.Job) string

type Runner struct {
	adKeyFor ADKeyFor
	repo     jobs.Repository
	pub      *publish.Publisher
	bus      *bus.Bus
	ban      screen.BanFunc
	scratch  string
	conns    int
	http     *http.Client
	adHTTP   *http.Client
	rg       *rapidgator.Client
	of       *onefichier.Client
	rdKey    string
}

func NewRunner(adKeyFor ADKeyFor, repo jobs.Repository, pub *publish.Publisher, b *bus.Bus, ban screen.BanFunc, scratch string, conns int, rg *rapidgator.Client, of *onefichier.Client, rdKey string) *Runner {
	if conns < 1 {
		conns = 1
	}
	return &Runner{adKeyFor: adKeyFor, repo: repo, pub: pub, bus: b, ban: ban, scratch: scratch, conns: conns, http: providers.DownloadClient(), adHTTP: providers.ADDownloadClient(), rg: rg, of: of, rdKey: rdKey}
}

// unlock resolves a hoster link to a direct download. Order: RealDebrid (serves
// most hosts direct from our IP), then our own 1fichier / Rapidgator accounts for
// their links (handles files RD refuses, e.g. DMCA 451), then AllDebrid last
// (blocks servers, so slow/proxied).
func (r *Runner) unlock(ctx context.Context, adKey, link, password string) (string, string, int64, *http.Client, error) {
	if r.rdKey != "" && !providers.RDHostCapped(ctx, r.rdKey, link) {
		if n, d, s, e := providers.RDUnlock(ctx, r.rdKey, link, password); e == nil {
			return n, d, s, r.http, nil
		} else {
			slog.Info("hoster: realdebrid failed, trying next", "err", e)
		}
	}
	if r.of != nil && onefichier.IsURL(link) {
		if n, d, s, e := r.of.DirectLink(ctx, link, password); e == nil {
			return n, d, s, r.http, nil
		} else {
			slog.Info("hoster: 1fichier direct failed, trying next", "err", e)
		}
	}
	if r.rg != nil && rapidgator.IsURL(link) {
		if n, d, s, e := r.rg.DirectLink(ctx, link); e == nil {
			return n, d, s, r.http, nil
		} else {
			slog.Info("hoster: rapidgator direct failed, trying alldebrid", "err", e)
		}
	}
	n, d, s, e := providers.HosterUnlock(ctx, adKey, link, password)
	return n, d, s, r.adHTTP, e
}

func (r *Runner) Run(ctx context.Context, job *jobs.Job, done func()) {
	go func() {
		defer done()
		if err := r.process(ctx, job); err != nil {
			job.Status = jobs.StatusFailed
			job.Error = err.Error()
			r.repo.Update(ctx, job)
			jobrun.FailActiveSiblings(ctx, r.repo, job, err.Error())
			r.bus.Publish(events.JobFailed, events.Failed{JobID: job.ID, Reason: err.Error()})
		}
	}()
}

func (r *Runner) process(ctx context.Context, job *jobs.Job) error {
	adKey := r.adKeyFor(ctx, job)
	if adKey == "" {
		return fmt.Errorf("no AllDebrid key configured")
	}
	name, link, size, dlClient, err := r.unlock(ctx, adKey, job.Magnet, job.Password)
	if err != nil {
		return fmt.Errorf("unlock: %w", err)
	}
	arch := isArchive(name)
	if !video.IsVideo(name) && !arch {
		return fmt.Errorf("unsupported file type (video only)")
	}
	if screen.Blocked(ctx, r.ban, job, name) {
		return fmt.Errorf("content blocked by safety policy")
	}
	if job.MaxBytes > 0 && size > job.MaxBytes {
		return fmt.Errorf("file too large (%dMB, max %dMB)", size/1e6, job.MaxBytes/1e6)
	}

	if job.Name == "" || job.Name == job.Magnet {
		job.Name = name
	}
	job.FileSize = size
	r.repo.Update(ctx, job)

	dir := filepath.Join(r.scratch, job.InfoHash)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, filepath.Base(name))
	if !providers.OnDisk(path, size) {
		if err := providers.FetchFileStalled(ctx, dlClient, link, path, jobs.ProgressReporter(ctx, r.repo, job.ID), r.conns); err != nil {
			return fmt.Errorf("download: %w", err)
		}
	}
	var pubFiles []publish.File
	if arch {
		files, err := postproc.Process(dir, postproc.PasswordCandidates("", job.Name), job.Name)
		if err != nil {
			return fmt.Errorf("extract: %w", err)
		}
		if len(files) == 0 {
			return failure.NoVideo
		}
		names := make([]string, len(files))
		pubFiles = make([]publish.File, len(files))
		for i, f := range files {
			names[i] = f.Name
			pubFiles[i] = publish.File{Name: f.Name, Path: f.Path, Size: f.Size}
		}
		if screen.Blocked(ctx, r.ban, job, names...) {
			return fmt.Errorf("content blocked by safety policy")
		}
	} else {
		sz := size
		if info, e := os.Stat(path); e == nil {
			sz = info.Size()
		}
		pubFiles = []publish.File{{Name: filepath.Base(name), Path: path, Size: sz}}
	}

	if err := r.pub.Publish(ctx, job, pubFiles); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	r.bus.Publish(events.JobComplete, events.Complete{JobID: job.ID, InfoHash: job.InfoHash, Node: job.Node})
	slog.Info("hoster complete", "job", job.ID, "name", name, "files", len(pubFiles))
	return nil
}

func isArchive(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".rar") || strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".7z")
}
