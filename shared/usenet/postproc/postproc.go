package postproc

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"github.com/torrin-app/torrin/shared/video"
)

type File struct {
	Name string
	Path string
	Size int64
}

func Process(dir string, passwords []string, release string) ([]File, error) {
	deobfuscateByPar2(dir)
	if err := repair(dir); err != nil {
		return nil, err
	}
	extractErr := extract(dir, passwords)
	logDir(dir)
	vids := collectVideos(dir)
	// Scene releases often bundle a corrupt/decoy file (e.g. a .bin) next to the
	// real video, so unrar exits non-zero even though the named video extracted
	// cleanly. When a properly-named video is present, trust it and drop the junk.
	if ext := extVideos(vids); len(ext) > 0 {
		return nameVideos(ext, release), nil
	}
	if extractErr != nil {
		return nil, extractErr
	}
	if len(vids) == 0 {
		// Obfuscated posts name the video like a hash with no extension, and some
		// containers (mp4 with moov-at-end) don't sniff as video. If nothing was
		// detected, fall back to the largest real file -- the video is almost
		// always the biggest thing in a release (SABnzbd/NZBGet do the same).
		vids = largestFallback(dir)
	}
	return nameVideos(vids, release), nil
}

func extVideos(files []File) []File {
	var out []File
	for _, f := range files {
		if video.IsVideo(f.Name) {
			out = append(out, f)
		}
	}
	return out
}

func largestFallback(dir string) []File {
	const minVideoBytes = 50 << 20
	var best File
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || isSample(path, d.Name()) || isJunkFile(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() <= best.Size {
			return nil
		}
		best = File{Name: d.Name(), Path: path, Size: info.Size()}
		return nil
	})
	if best.Size < minVideoBytes {
		return nil
	}
	slog.Info("postproc: no detectable video, using largest file", "name", best.Name, "size", best.Size)
	return []File{best}
}

func isJunkFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".par2", ".nfo", ".sfv", ".txt", ".jpg", ".jpeg", ".png", ".srr", ".nzb", ".srt", ".sub", ".idx":
		return true
	}
	return false
}

func nameVideos(files []File, release string) []File {
	release = filepath.Base(strings.TrimSpace(release))
	single := len(files) == 1
	for i, f := range files {
		ext := videoExt(f.Path, f.Name)
		var newName string
		switch {
		case single && release != "" && release != ".":
			newName = release + ext
		case !video.IsVideo(f.Name):
			newName = strings.TrimSuffix(f.Name, filepath.Ext(f.Name)) + ext
		default:
			continue
		}
		if newName == "" || newName == f.Name {
			continue
		}
		newPath := filepath.Join(filepath.Dir(f.Path), newName)
		if err := os.Rename(f.Path, newPath); err != nil {
			slog.Warn("postproc: rename failed", "from", f.Name, "to", newName, "err", err)
			continue
		}
		slog.Info("postproc: named video", "from", f.Name, "to", newName)
		files[i].Name, files[i].Path = newName, newPath
	}
	return files
}

func videoExt(path, name string) string {
	if video.IsVideo(name) {
		return strings.ToLower(filepath.Ext(name))
	}
	if mtype, err := mimetype.DetectFile(path); err == nil {
		if e := mtype.Extension(); e != "" {
			return e
		}
	}
	if e := filepath.Ext(name); e != "" {
		return e
	}
	return ".mkv" // undetectable (e.g. encrypted-then-decrypted obfuscated video): default to the most lenient container
}

func logDir(dir string) {
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		size := int64(0)
		if info, e := d.Info(); e == nil {
			size = info.Size()
		}
		slog.Info("postproc: scratch file", "name", d.Name(), "size", size, "is_video", video.IsVideo(d.Name()))
		return nil
	})
}

func collectVideos(dir string) []File {
	var out []File
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isVideoFile(path, d.Name()) {
			return nil
		}
		if isSample(path, d.Name()) {
			slog.Info("postproc: skipping sample", "name", d.Name())
			return nil
		}
		size := int64(0)
		if info, err := d.Info(); err == nil {
			size = info.Size()
		}
		out = append(out, File{Name: d.Name(), Path: path, Size: size})
		return nil
	})
	return out
}

const minCompleteRatio = 0.5

func Undersized(files []File, expected int64) bool {
	if expected <= 0 {
		return false
	}
	var got int64
	for _, f := range files {
		got += f.Size
	}
	if float64(got) >= float64(expected)*minCompleteRatio {
		return false
	}
	slog.Warn("postproc: assembled result far smaller than nzb", "got_mb", got/1e6, "expected_mb", expected/1e6)
	return true
}

func isSample(path, name string) bool {
	l := strings.ToLower(name)
	l = strings.TrimSuffix(l, filepath.Ext(l))
	if hasToken(l, "sample") || hasToken(l, "proof") {
		return true
	}
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Dir(path)), "/") {
		if strings.EqualFold(seg, "sample") || strings.EqualFold(seg, "proof") {
			return true
		}
	}
	return false
}

func hasToken(s, tok string) bool {
	for i := 0; i+len(tok) <= len(s); {
		j := strings.Index(s[i:], tok)
		if j < 0 {
			return false
		}
		j += i
		beforeOK := j == 0 || !isAlnum(s[j-1])
		after := j + len(tok)
		afterOK := after == len(s) || !isAlnum(s[after])
		if beforeOK && afterOK {
			return true
		}
		i = j + 1
	}
	return false
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}

func isVideoFile(path, name string) bool {
	if video.IsVideo(name) {
		return true
	}
	mtype, err := mimetype.DetectFile(path)
	if err != nil {
		return false
	}
	return strings.HasPrefix(mtype.String(), "video/")
}

func PasswordCandidates(metaPassword string, names ...string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p = strings.TrimSpace(p); p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(metaPassword)
	for _, n := range names {
		add(passwordFromName(n))
	}
	return out
}

func passwordFromName(name string) string {
	if i := strings.Index(name, "{{"); i >= 0 {
		if j := strings.Index(name[i+2:], "}}"); j >= 0 {
			if pw := strings.TrimSpace(name[i+2 : i+2+j]); pw != "" {
				return pw
			}
		}
	}
	if i := strings.Index(strings.ToLower(name), "password="); i >= 0 {
		v := name[i+len("password="):]
		if end := strings.IndexAny(v, " \t\r\n&}"); end >= 0 {
			v = v[:end]
		}
		return strings.TrimSpace(v)
	}
	return ""
}
