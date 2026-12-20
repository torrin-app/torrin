package usenet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/torrin-app/torrin/ingest/internal/jobrun"
	"github.com/torrin-app/torrin/ingest/internal/publish"
	"github.com/torrin-app/torrin/ingest/internal/screen"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/bus"
	"github.com/torrin-app/torrin/shared/crypto"
	"github.com/torrin-app/torrin/shared/failure"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/providers"
	"github.com/torrin-app/torrin/shared/storage"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/postproc"
)

type Runner struct {
	repo       jobs.Repository
	store      *storage.Client
	cairnStore *storage.Client
	users      *auth.Store
	pub        *publish.Publisher
	bus        *bus.Bus
	ban        screen.BanFunc
	scratch    string
	sysCreds   []download.Credentials
	cipher     *crypto.Stream
}

func NewRunner(repo jobs.Repository, store, cairnStore *storage.Client, users *auth.Store, pub *publish.Publisher, b *bus.Bus, ban screen.BanFunc, scratch string, sysCreds []download.Credentials, cipher *crypto.Stream) *Runner {
	return &Runner{repo: repo, store: store, cairnStore: cairnStore, users: users, pub: pub, bus: b, ban: ban, scratch: scratch, sysCreds: sysCreds, cipher: cipher}
}

func (r *Runner) Run(ctx context.Context, job *jobs.Job, done func()) {
	go func() {
		defer done()
		if err := r.process(ctx, job); err != nil {
			jobrun.Fail(ctx, r.repo, r.bus, job, r.reason(job, err))
		}
	}()
}

func (r *Runner) reason(job *jobs.Job, err error) error {
	var f *failure.Failure
	if errors.As(err, &f) {
		return err
	}
	msg := strings.ReplaceAll(err.Error(), filepath.Join(r.scratch, job.InfoHash)+"/", "")
	return failure.Newf("usenet", "%s", msg)
}

func (r *Runner) process(ctx context.Context, job *jobs.Job) error {
	slog.Info("usenet job started", "job", job.ID)
	if id, ok := torboxUsenetRef(job.Magnet); ok {
		return r.runTorBoxImport(ctx, job, id)
	}
	data, err := r.store.GetBytes(ctx, nzb.StorageKey(job.InfoHash))
	if err != nil {
		data, err = r.recoverNZB(ctx, job)
		if err != nil {
			return fmt.Errorf("fetch nzb: %w", err)
		}
	}
	if err := r.RunNZB(ctx, job, data); err != nil {
		return err
	}
	r.users.ClearJobNZB(ctx, job.InfoHash)
	return nil
}

func (r *Runner) recoverNZB(ctx context.Context, job *jobs.Job) ([]byte, error) {
	key := nzb.StorageKey(job.InfoHash)
	var data []byte
	if r.cairnStore != nil {
		if b, err := r.cairnStore.GetBytes(ctx, key); err == nil && len(b) > 0 {
			data = b
		}
	}
	if data == nil {
		if b, ok := r.users.GetJobNZB(ctx, job.InfoHash); ok {
			data = b
		}
	}
	if data == nil {
		if b, ok := r.users.GetCairnNZB(ctx, job.InfoHash); ok {
			data = b
		}
	}
	if data == nil {
		return nil, fmt.Errorf("nzb missing")
	}
	if err := r.store.Put(ctx, key, bytes.NewReader(data), "application/x-nzb"); err != nil {
		slog.Warn("nzb: repopulate local cache", "hash", job.InfoHash, "err", err)
	}
	return data, nil
}

func (r *Runner) RunNZB(ctx context.Context, job *jobs.Job, data []byte) error {
	parsed, err := nzb.ParseBytes(data)
	if err != nil {
		return fmt.Errorf("parse nzb: %w", err)
	}
	if job.MaxBytes > 0 && parsed.TotalSize() > job.MaxBytes {
		return failure.Newf("too_large", "this nzb is %dGB, over your plan limit of %dGB", parsed.TotalSize()/1e9, job.MaxBytes/1e9)
	}
	slog.Info("usenet nzb ok", "job", job.ID, "name", parsed.Name(), "files", len(parsed.Files), "size_gb", parsed.TotalSize()/1e9)

	if kind, _ := download.Classify(parsed); kind == download.KindNone {
		return failure.NoVideo // par2-only / no content: nothing to assemble
	}

	if job.Name == "" {
		job.Name = parsed.Name()
	}
	job.FileSize = parsed.TotalSize()
	r.repo.Update(ctx, job)

	outDir := filepath.Join(r.scratch, job.InfoHash)
	defer os.RemoveAll(outDir)

	files, err := r.fetchToFiles(ctx, job, parsed, outDir, jobs.ProgressReporter(ctx, r.repo, job.ID))
	if err != nil {
		return err
	}
	r.restoreNames(ctx, job.InfoHash, parsed, files)
	return jobrun.Complete(ctx, r.repo, r.bus, r.pub, job, files)
}

func (r *Runner) AssemblePack(ctx context.Context, job *jobs.Job, parts [][]byte) error {
	parsedAll := make([]*nzb.NZB, 0, len(parts))
	var total int64
	for _, p := range parts {
		pn, err := nzb.ParseBytes(p)
		if err != nil {
			return fmt.Errorf("parse episode nzb: %w", err)
		}
		parsedAll = append(parsedAll, pn)
		total += pn.TotalSize()
	}
	if job.MaxBytes > 0 && total > job.MaxBytes {
		return failure.Newf("too_large", "this season pack is %dGB, over your plan limit of %dGB", total/1e9, job.MaxBytes/1e9)
	}
	job.FileSize = total
	r.repo.Update(ctx, job)

	baseDir := filepath.Join(r.scratch, job.InfoHash)
	defer os.RemoveAll(baseDir)

	var all []publish.File
	rep := jobs.ProgressReporter(ctx, r.repo, job.ID)
	var doneBytes int64
	for i, pn := range parsedAll {
		epDir := filepath.Join(baseDir, fmt.Sprintf("ep%02d", i+1))
		if err := os.MkdirAll(epDir, 0o755); err != nil {
			return err
		}
		slog.Info("usenet pack episode", "job", job.ID, "ep", i+1, "of", len(parsedAll), "name", pn.Name())
		base := doneBytes
		files, err := r.fetchToFiles(ctx, job, pn, epDir, func(done, _ int64) { rep(base+done, total) })
		if err != nil {
			return fmt.Errorf("episode %d/%d: %w", i+1, len(parsedAll), err)
		}
		doneBytes += pn.TotalSize()
		all = append(all, files...)
	}
	return jobrun.Complete(ctx, r.repo, r.bus, r.pub, job, all)
}

func (r *Runner) fetchToFiles(ctx context.Context, job *jobs.Job, parsed *nzb.NZB, dir string, onProgress func(int64, int64)) ([]publish.File, error) {
	var names []string
	for _, f := range parsed.Files {
		names = append(names, f.Filename, f.Subject)
	}
	if screen.BlockedAllow(ctx, r.ban, r.users.IsHashAllowlisted, job, names...) {
		return nil, fmt.Errorf("content blocked by safety policy")
	}

	if key, _ := r.users.GetTBKey(ctx, job.UserID); key != "" {
		files, err := r.fetchViaTorBox(ctx, job, parsed, dir, key, onProgress)
		if err == nil {
			return files, nil
		}
		if !errors.Is(err, providers.ErrTorBoxUsenetUnavailable) {
			return nil, err
		}
		slog.Info("torbox usenet unavailable, using native", "job", job.ID)
	}

	credsList, system := r.credsList(ctx, job.UserID)
	if len(credsList) == 0 {
		if len(r.sysCreds) > 0 && r.sysCreds[0].Host != "" && r.users.HasUserCairn(ctx, job.UserID, job.InfoHash) {
			credsList, system = r.sysCreds, true
		} else {
			return nil, failure.UsenetNotSetup
		}
	}
	conns := credsList[0].MaxConns
	slog.Info("usenet connecting", "job", job.ID, "host", credsList[0].Host, "providers", len(credsList), "conns", conns, "shared", system)
	pools, release, err := download.AcquireSharedMulti(credsList)
	if err != nil {
		return nil, fmt.Errorf("connect usenet: %w", err)
	}
	defer release()

	pcCtx, pcCancel := context.WithTimeout(ctx, 30*time.Second)
	h := download.PrecheckHealth(pcCtx, pools, parsed)
	pcCancel()
	if !h.OK {
		slog.Warn("usenet: release incomplete on backbone, skipping download",
			"job", job.ID, "missing_pct", int(h.MissingPct*100), "repair_pct", int(h.RepairPct*100), "sampled", h.Sampled)
		return nil, failure.Incomplete
	}

	vCtx, vCancel := context.WithTimeout(ctx, 30*time.Second)
	playable := download.VerifyPlayable(vCtx, pools, parsed)
	vCancel()
	if !playable {
		slog.Warn("usenet: video header missing on backbone, skipping download", "job", job.ID)
		return nil, failure.Incomplete
	}

	dlCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var lastAt atomic.Int64
	lastAt.Store(time.Now().UnixNano())
	prog := func(doneB, totalB int64) {
		lastAt.Store(time.Now().UnixNano())
		if onProgress != nil {
			onProgress(doneB, totalB)
		}
	}
	go stallWatch(dlCtx, cancel, &lastAt, job.ID)

	slog.Info("usenet downloading", "job", job.ID, "name", parsed.Name())
	_, missing, dlErr := download.Download(dlCtx, pools, parsed, dir, conns, prog)
	stalled := dlCtx.Err() != nil && ctx.Err() == nil
	if dlErr != nil && !stalled {
		return nil, fmt.Errorf("download: %w", dlErr)
	}

	job.Status = jobs.StatusProcessing
	r.repo.Update(ctx, job)

	if r.cipher != nil {
		if _, _, ok := r.users.GetCairnArchive(ctx, job.InfoHash); ok {
			if err := r.decryptCairn(dir); err != nil {
				return nil, err
			}
		}
	}

	pwds := postproc.PasswordCandidates(parsed.Meta["password"], job.Name, parsed.Name())
	files, err := postproc.Process(dir, pwds, job.Name)
	if err != nil {
		if errors.Is(err, postproc.ErrUnrepairable) {
			return nil, failure.Incomplete
		}
		return nil, fmt.Errorf("postproc: %w", err)
	}
	if len(files) == 0 {
		return nil, emptyResultFailure(stalled, missing)
	}
	if postproc.Undersized(files, parsed.TotalSize()) {
		return nil, failure.Incomplete
	}
	pubFiles := make([]publish.File, len(files))
	for i, f := range files {
		pubFiles[i] = publish.File{Name: f.Name, Path: f.Path, Size: f.Size}
	}
	return pubFiles, nil
}

func (r *Runner) decryptCairn(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := decryptInPlace(filepath.Join(dir, e.Name()), r.cipher); err != nil {
			slog.Warn("cairn: decrypt failed", "file", e.Name(), "err", err)
			return failure.Newf("cairn_incomplete", "this archived copy is incomplete and can't be restored")
		}
	}
	return nil
}

func decryptInPlace(path string, cipher *crypto.Stream) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	tmp := path + ".dec"
	out, err := os.Create(tmp)
	if err != nil {
		in.Close()
		return err
	}
	err = cipher.DecryptAll(out, in)
	out.Close()
	in.Close()
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func emptyResultFailure(stalled bool, missing int64) *failure.Failure {
	switch {
	case stalled:
		return failure.Stalled
	case missing > 0:
		return failure.Incomplete
	default:
		return failure.NoVideo
	}
}

func stallWatch(ctx context.Context, cancel context.CancelFunc, lastAt *atomic.Int64, jobID string) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if time.Since(time.Unix(0, lastAt.Load())) > 30*time.Minute {
				slog.Warn("usenet download stalled, cancelling", "job", jobID)
				cancel()
				return
			}
		}
	}
}
