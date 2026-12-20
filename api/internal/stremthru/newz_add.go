package stremthru

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/keyed"
	"github.com/torrin-app/torrin/shared/manifest"
	"github.com/torrin-app/torrin/shared/plans"
	"github.com/torrin-app/torrin/shared/release"
	"github.com/torrin-app/torrin/shared/safety"
	"github.com/torrin-app/torrin/shared/safeurl"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/nzburl"
)

const maxNewzBytes = 20 * 1024 * 1024

const newzVerifyTimeout = 20 * time.Second

var newzVerifyClient = &http.Client{Timeout: newzVerifyTimeout}

// usenetReleasePlayable HEADs the signed stream link so the stream service (which
// holds the provider pools) verifies the release's header is retrievable. AIOS
// only reads the magnet status to decide failover and never checks the link
// itself, so a dead release must be marked failed at add time, before its one
// status check, or the player stalls on a link that never delivers. A transient
// failure (anything but a 409) lets the download proceed; only a definitive
// missing-article 409 fails it. Disable with USENET_VERIFY_ON_ADD=false.
func (h *Handler) usenetReleasePlayable(ctx context.Context, userID, contentHash string) bool {
	if os.Getenv("USENET_VERIFY_ON_ADD") == "false" {
		return true
	}
	link := h.Store.SignURLNodeUser("", nzb.StorageKey(contentHash), userID, 10*time.Minute) + "&usenet=1"
	cctx, cancel := context.WithTimeout(ctx, newzVerifyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodHead, link, nil)
	if err != nil {
		return true
	}
	resp, err := newzVerifyClient.Do(req)
	if err != nil {
		return true
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	resp.Body.Close()
	return resp.StatusCode != http.StatusConflict
}

func (h *Handler) addNewz(w http.ResponseWriter, r *http.Request, user *auth.User) {
	if !h.usenetOK(r.Context(), user) {
		stError(w, 403, "your plan does not include usenet")
		return
	}
	link, nameHint, body, ok := h.readNewz(w, r)
	if !ok {
		return
	}

	parsed, err := nzb.ParseBytes(body)
	if err != nil || len(parsed.Files) == 0 {
		stError(w, 400, "invalid nzb file")
		return
	}

	contentHash := nzb.Hash(parsed)

	texts := []string{parsed.Name()}
	for _, f := range parsed.Files {
		texts = append(texts, f.Subject, f.Filename)
	}
	if v := safety.Screen(texts...); v.Blocked {
		// A soft flag (not a ban) is overridden when the release hash is allowlisted.
		if v.Ban || !h.Users.IsHashAllowlisted(r.Context(), contentHash) {
			if v.Ban {
				h.Users.BanUser(r.Context(), user.ID, v.Reason)
				h.Users.AuditLog(r.Context(), user.ID, "banned", v.Reason, newzIP(r))
			}
			stError(w, 403, "content blocked by safety policy")
			return
		}
	}

	plan, _ := plans.Get(user.PlanID)
	size := parsed.TotalSize()
	if plan.MaxTorrentBytes > 0 && size > plan.MaxTorrentBytes {
		stError(w, 422, "nzb too large")
		return
	}

	id := contentHash
	if link != "" {
		id = nzburl.Hash(link)
	}
	defer keyed.Lock(id)()
	if link != "" {
		// Obfuscated indexers return a freshly re-obfuscated NZB (new message-ids,
		// so a new content hash) on every fetch. Players re-resolve on buffering, so
		// dedup on the stable link, not the content hash, or each retry starts a new
		// download of the same release.
		if prior, err := h.Jobs.ContentHashByURL(r.Context(), id); err == nil && prior != "" {
			if existing, err := h.Jobs.GetByUserInfoHash(r.Context(), user.ID, prior); err == nil && existing != nil {
				stJSON(w, 201, map[string]any{"data": map[string]any{"id": id, "hash": id, "status": stStatus(existing.Status)}})
				return
			}
		}
		h.Jobs.MapNzbURL(r.Context(), id, contentHash)
	}

	name := cleanNzbName(nameHint)
	if name == "" {
		name = parsed.Name()
	}
	if name == "" {
		name = "usenet download"
	}

	season, episode, hasEpisode := release.ParseSeasonEpisode(name)
	if hasEpisode && link != "" {
		// A player that rotates candidates while an episode buffers (or retries the
		// moment one finishes) would start a fresh full download per release; point
		// this link at the copy the user already has -- live or cached -- so it
		// streams that instead of piling up duplicates.
		if existing, err := h.Jobs.EpisodeReuseJob(r.Context(), user.ID, name, season, episode); err == nil && existing != nil && !strings.EqualFold(existing.InfoHash, contentHash) {
			h.Jobs.MapNzbURL(r.Context(), id, existing.InfoHash)
			stJSON(w, 201, map[string]any{"data": map[string]any{"id": id, "hash": id, "status": stStatus(existing.Status)}})
			return
		}
	}

	status, code, msg := h.ensureNewzJob(r.Context(), user, plan, contentHash, name, size, body, season, episode)
	if code != 0 {
		stError(w, code, msg)
		return
	}
	stJSON(w, 201, map[string]any{"data": map[string]any{"id": id, "hash": id, "status": status}})
}

func (h *Handler) readNewz(w http.ResponseWriter, r *http.Request) (link, nameHint string, body []byte, ok bool) {
	if fh, fname, err := formFile(r); err == nil {
		defer fh.Close()
		data, err := io.ReadAll(io.LimitReader(fh, maxNewzBytes))
		if err != nil {
			stError(w, 400, "could not read nzb")
			return "", "", nil, false
		}
		return "", fname, data, true
	}

	var req struct {
		Link string `json:"link"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.Link == "" {
		stError(w, 400, "link required")
		return "", "", nil, false
	}
	resp, err := safeurl.Client(30 * time.Second).Get(req.Link)
	if err != nil {
		stError(w, 502, "could not fetch nzb")
		return "", "", nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		stError(w, 502, "could not fetch nzb")
		return "", "", nil, false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxNewzBytes))
	if err != nil {
		stError(w, 502, "could not fetch nzb")
		return "", "", nil, false
	}
	return req.Link, dispositionName(resp.Header.Get("Content-Disposition")), data, true
}

func dispositionName(cd string) string {
	if cd == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		return ""
	}
	return params["filename"]
}

func cleanNzbName(s string) string {
	return strings.TrimSuffix(strings.TrimSpace(s), ".nzb")
}

func (h *Handler) ensureNewzJob(ctx context.Context, user *auth.User, plan plans.Plan, contentHash, name string, size int64, body []byte, season, episode int) (string, int, string) {
	if existing, err := h.Jobs.GetByUserInfoHash(ctx, user.ID, contentHash); err == nil && existing != nil {
		return stStatus(existing.Status), 0, ""
	}

	if manifest.Playable(ctx, h.Store, contentHash) {
		mName, mSize, files := h.manifestMeta(ctx, contentHash)
		if mName != "" {
			name = mName
		}
		job := &jobs.Job{UserID: user.ID, InfoHash: contentHash, Name: name, FileSize: mSize, Source: jobs.SourceUsenet, Status: jobs.StatusComplete, Files: files, Season: season, Episode: episode}
		if _, err := h.Jobs.CreateOnce(ctx, job); err != nil {
			return "", 500, "could not start this download"
		}
		return stStatus(job.Status), 0, ""
	}

	if existing, err := h.Jobs.GetReusableByInfoHash(ctx, contentHash); err == nil && existing != nil {
		linked := &jobs.Job{UserID: user.ID, InfoHash: contentHash, Name: existing.Name, Source: jobs.SourceUsenet, Status: existing.Status, Files: existing.Files, FileSize: existing.FileSize, Node: existing.Node, Season: season, Episode: episode}
		active := existing.Status.Active()
		if active {
			disposition, err := h.Slots.Admit(ctx, linked, plan, false)
			if err != nil {
				if errors.Is(err, jobs.ErrQueueFull) {
					return "", 429, "download queue full"
				}
				return "", 500, "could not queue this download"
			}
			if disposition == jobs.AdmissionAdmitted {
				h.assign(linked)
			}
		} else if err := h.Jobs.Create(ctx, linked); err != nil {
			return "", 500, "could not start this download"
		}
		return stStatus(linked.Status), 0, ""
	}

	if over, _ := h.Users.MonthlyQuotaExceeded(ctx, user.ID, plan.MonthlyIngestBytes); over {
		return "", 429, "monthly download limit reached, resets on the 1st"
	}
	if ok, _ := h.Jobs.ColdPullAllowed(ctx, user.ID, plan.ColdPullsPerHour); !ok {
		return "", 429, "hourly download limit reached, try later or upgrade"
	}
	if err := h.Store.Put(ctx, nzb.StorageKey(contentHash), bytes.NewReader(body), "application/x-nzb"); err != nil {
		return "", 500, "failed to store nzb"
	}
	h.Users.SetJobNZB(ctx, contentHash, body)

	if !h.usenetReleasePlayable(ctx, user.ID, contentHash) {
		failed := &jobs.Job{UserID: user.ID, InfoHash: contentHash, Name: name, FileSize: size, Source: jobs.SourceUsenet, Status: jobs.StatusFailed, Season: season, Episode: episode}
		h.Jobs.CreateOnce(ctx, failed)
		return stStatus(failed.Status), 0, ""
	}

	job := &jobs.Job{UserID: user.ID, InfoHash: contentHash, Name: name, FileSize: size, Source: jobs.SourceUsenet, Status: jobs.StatusPending, MaxBytes: plan.MaxTorrentBytes, Priority: plan.Priority, Season: season, Episode: episode}
	disposition, err := h.Slots.Admit(ctx, job, plan, false)
	if err != nil {
		if errors.Is(err, jobs.ErrQueueFull) {
			return "", 429, "download queue full"
		}
		return "", 500, "could not queue this download"
	}
	if disposition == jobs.AdmissionAdmitted {
		h.assign(job)
	}
	return stStatus(job.Status), 0, ""
}

func formFile(r *http.Request) (io.ReadCloser, string, error) {
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return nil, "", err
	}
	return f, hdr.Filename, nil
}

func newzIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	return r.RemoteAddr
}
