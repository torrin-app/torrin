package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/torrin-app/torrin/api/internal/middleware"
	"github.com/torrin-app/torrin/api/internal/web"
	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/cairn"
	"github.com/torrin-app/torrin/shared/georoute"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

type cairnListItem struct {
	auth.CairnItem
	Cached       bool          `json:"cached"`
	StreamSource string        `json:"stream_source,omitempty"`
	StreamURLs   []jobs.Stream `json:"stream_urls,omitempty"`
}

func (s *Server) cairnList(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	items, err := s.Cairns.ListUserCairns(r.Context(), user.ID)
	if err != nil {
		web.WriteError(w, 500, "failed to list cairns")
		return
	}
	out := make([]cairnListItem, len(items))
	hashes := make([]string, len(items))
	for i := range items {
		hashes[i] = items[i].InfoHash
	}
	warmByHash := s.cairnCachedJobs(r.Context(), hashes)
	for i, item := range items {
		out[i].CairnItem = item
		if streams, ok := s.cachedCairnStreams(r, user.ID, item.InfoHash, warmByHash[item.InfoHash]); ok {
			out[i].Cached, out[i].StreamSource, out[i].StreamURLs = true, "cache", streams
			continue
		}
		if !item.Archived || !s.CairnDirect || len(item.Files) == 0 {
			continue
		}
		out[i].Cached, out[i].StreamSource, out[i].StreamURLs = true, "cairn", s.cairnStreamsFromLayout(r, user.ID, item.InfoHash, item.Files)
	}
	web.WriteJSON(w, 200, map[string]any{"cairns": out})
}

func (s *Server) cairnCachedLookup() jobs.CachedLookup {
	if s.CachedJobs != nil {
		return s.CachedJobs
	}
	if s.JobsPG != nil {
		return s.JobsPG
	}
	return nil
}

func (s *Server) cairnCachedJobs(ctx context.Context, hashes []string) map[string]*jobs.Job {
	lookup := s.cairnCachedLookup()
	if lookup == nil || len(hashes) == 0 {
		return nil
	}
	byHash, err := lookup.CachedByHashes(ctx, hashes)
	if err != nil {
		slog.Warn("cairn: warm cache lookup failed", "count", len(hashes), "err", err)
		return nil
	}
	return byHash
}

func (s *Server) cachedCairnStreams(r *http.Request, userID, hash string, remote *jobs.Job) ([]jobs.Stream, bool) {
	if remote == nil {
		return nil, false
	}
	if remote.Node != "" {
		if streams, ok := s.nodeCairnStreams(r, hash, remote); ok {
			return streams, true
		}
	}
	data, err := s.Store.GetBytes(r.Context(), manifest.Path(hash))
	if err == nil {
		man, parseErr := manifest.Parse(data)
		if parseErr == nil && len(man.Files) > 0 {
			first := man.Files[0]
			key := manifest.ResolveKey(hash, 0, first.DirectURL, first.FileName)
			if playable, _ := s.Store.Has(r.Context(), key); playable {
				files := make([]jobs.File, len(man.Files))
				for i, f := range man.Files {
					files[i] = jobs.File{Index: i, Name: f.FileName, Size: f.FileSize, Key: f.DirectURL, Enc: f.Enc}
				}
				job := &jobs.Job{UserID: userID, InfoHash: hash, Node: remote.Node, Files: files}
				return s.signStreams(job, r), true
			}
		}
	}
	return nil, false
}

func (s *Server) nodeCairnStreams(r *http.Request, hash string, job *jobs.Job) ([]jobs.Stream, bool) {
	if job == nil || job.Node == "" || len(job.Files) == 0 {
		return nil, false
	}
	streams := make([]jobs.Stream, len(job.Files))
	for i, file := range job.Files {
		key := manifest.ResolveKey(hash, i, file.Key, file.Name)
		if _, _, _, direct := cairn.ParseStreamPath(key); direct {
			return nil, false
		}
		u := s.Store.SignURLNode(job.Node, key, 24*time.Hour) + manifest.StreamQuery(hash, file.Enc)
		streams[i] = jobs.Stream{FileName: file.Name, Size: file.Size, SignedURL: georoute.URL(r, u)}
	}
	return streams, true
}

func (s *Server) cairnStreamsFromLayout(r *http.Request, userID, hash string, files []auth.CairnFile) []jobs.Stream {
	enc := s.CairnCipher != nil
	streams := make([]jobs.Stream, len(files))
	for i, f := range files {
		u := s.Store.SignURLNodeUser("", cairn.StreamPath(hash, i, f.Name), userID, 24*time.Hour) + manifest.StreamQuery(hash, enc)
		streams[i] = jobs.Stream{FileName: f.Name, Size: f.Size, SignedURL: georoute.URL(r, u)}
	}
	return streams
}

func (s *Server) cairnLayoutFromNZB(data []byte) ([]auth.CairnFile, error) {
	parsed, err := nzb.ParseBytes(data)
	if err != nil {
		return nil, fmt.Errorf("parse nzb: %w", err)
	}
	if len(parsed.Files) == 0 {
		return nil, fmt.Errorf("parse nzb: no files")
	}
	out := make([]auth.CairnFile, len(parsed.Files))
	for i, file := range parsed.Files {
		name := file.Filename
		if name == "" {
			name = file.Subject
		}
		size := file.Size()
		if s.CairnCipher != nil {
			size, err = s.CairnCipher.PlainSize(size)
			if err != nil {
				return nil, fmt.Errorf("file %d encrypted size: %w", i, err)
			}
		}
		out[i] = auth.CairnFile{Name: name, Size: size}
	}
	return out, nil
}
