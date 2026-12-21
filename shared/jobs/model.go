package jobs

import (
	"time"

	"github.com/torrin-app/torrin/shared/mediainfo"
)

type Status string

const (
	StatusPending     Status = "pending"
	StatusQueued      Status = "queued"
	StatusDownloading Status = "downloading"
	StatusProcessing  Status = "processing"
	StatusPublishing  Status = "publishing"
	StatusSeeding     Status = "seeding"
	StatusComplete    Status = "complete"
	StatusFailed      Status = "failed"
	StatusEvicted     Status = "evicted"
	// StatusRegistered is a parked stub: the *arr added the release but nothing
	// is downloaded until a viewer plays it. It consumes no download slot, disk
	// budget, or quota, and transitions to StatusPending on first read.
	StatusRegistered Status = "registered"
)

var activeStatuses = []Status{StatusPending, StatusQueued, StatusDownloading, StatusProcessing, StatusPublishing, StatusSeeding}

func (s Status) Active() bool {
	for _, a := range activeStatuses {
		if s == a {
			return true
		}
	}
	return false
}

var activeStates = sqlInList(activeStatuses)

var concurrencyStatuses = []Status{StatusPending, StatusDownloading, StatusProcessing, StatusPublishing}
var concurrencyStates = sqlInList(concurrencyStatuses)

var downloadingStatuses = []Status{StatusPending, StatusDownloading, StatusProcessing, StatusPublishing}
var downloadingStates = sqlInList(downloadingStatuses)

var budgetStatuses = []Status{StatusPending, StatusDownloading, StatusProcessing, StatusPublishing, StatusSeeding}
var budgetStates = sqlInList(budgetStatuses)

var viewableStatuses = []Status{StatusPending, StatusQueued, StatusDownloading, StatusProcessing, StatusPublishing, StatusSeeding, StatusComplete}
var viewableStates = sqlInList(viewableStatuses)

func sqlInList(ss []Status) string {
	out := "("
	for i, s := range ss {
		if i > 0 {
			out += ","
		}
		out += "'" + string(s) + "'"
	}
	return out + ")"
}

type Source string

const (
	SourceTorrent   Source = "torrent"
	SourceUsenet    Source = "usenet"
	SourceHoster    Source = "hoster"
	SourceHDEncode  Source = "hdencode"
	SourceScenerls  Source = "scenerls"
	SourceTelegram  Source = "telegram"
	SourceCrossSeed Source = "crossseed"
	SourceYtdlp     Source = "ytdlp"
)

type Job struct {
	ID              string    `json:"id"`
	UserID          string    `json:"user_id,omitempty"`
	InfoHash        string    `json:"info_hash"`
	Name            string    `json:"name"`
	Magnet          string    `json:"magnet,omitempty"`
	Source          Source    `json:"source"`
	Status          Status    `json:"status"`
	Seed            bool      `json:"seed,omitempty"`
	BudgetGated     bool      `json:"-"`
	InputKey        string    `json:"-"`
	Password        string    `json:"-"`
	Error           string    `json:"error,omitempty"`
	FailCode        string    `json:"fail_code,omitempty"`
	Files           []File    `json:"files,omitempty"`
	SelectedIdxs    []int     `json:"selected_indexes,omitempty"`
	IMDBID          string    `json:"imdb_id,omitempty"`
	Season          int       `json:"season,omitempty"`
	Episode         int       `json:"episode,omitempty"`
	FileSize        int64     `json:"file_size"`
	MaxBytes        int64     `json:"max_bytes"`
	Priority        int       `json:"priority"`
	Progress        float64   `json:"progress,omitempty"`
	Speed           int64     `json:"speed,omitempty"`
	RecoverAttempts int       `json:"-"`
	Node            string    `json:"node,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	StreamURLs      []Stream  `json:"stream_urls,omitempty"`
	Providers       []string  `json:"providers,omitempty"` // computed at read-time: the user's own backbones (BYOK) on a failed usenet job
}

// ConsumesDownloadSlot reports whether a job reserves one of the user's
// normal download slots. Queued work and private-seed work are deliberately
// excluded: private torrents are governed by the separate seed-slot limit.
func (j *Job) ConsumesDownloadSlot() bool {
	if j == nil || j.Seed {
		return false
	}
	switch j.Status {
	case StatusPending, StatusDownloading, StatusProcessing, StatusPublishing:
		return true
	default:
		return false
	}
}

type File struct {
	Index     int             `json:"index"`
	Name      string          `json:"name"`
	Size      int64           `json:"size"`
	Key       string          `json:"key,omitempty"`
	Enc       bool            `json:"enc,omitempty"`
	MediaInfo *mediainfo.Info `json:"media_info,omitempty"`
	// Dir is the file's original sub-directory within the torrent (empty for a
	// root file), kept so the webdav mount can rebuild the folder structure.
	Dir string `json:"dir,omitempty"`
}

func (j *Job) FileSizes() []int64 {
	out := make([]int64, len(j.Files))
	for i, f := range j.Files {
		out[i] = f.Size
	}
	return out
}

type Stream struct {
	FileName  string `json:"file_name"`
	Size      int64  `json:"size,omitempty"`
	SignedURL string `json:"signed_url,omitempty"`
}
