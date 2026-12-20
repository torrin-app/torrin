package video

import (
	"path/filepath"
	"strings"
)

var exts = map[string]bool{
	".mkv": true, ".mp4": true, ".avi": true, ".mov": true,
	".wmv": true, ".ts": true, ".webm": true, ".m4v": true, ".flv": true,
	".m2ts": true, ".mts": true, ".m2t": true,
}

func IsVideo(name string) bool {
	return exts[strings.ToLower(filepath.Ext(name))]
}

// ResolveName gives an obfuscated cairn file (named like a hash, no extension) a
// real name: the matching job file by size, else the release name for a lone file.
// Names that already look like a video are left untouched.
func ResolveName(name string, size int64, realBySize map[int64]string, single bool, release string) string {
	if IsVideo(name) {
		return name
	}
	if real := realBySize[size]; real != "" {
		return real
	}
	if single && release != "" {
		if IsVideo(release) {
			return release
		}
		return release + ".mkv"
	}
	return name
}

func ContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv":
		return "video/x-matroska"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".avi":
		return "video/x-msvideo"
	case ".webm":
		return "video/webm"
	case ".ts", ".m2ts", ".mts", ".m2t":
		return "video/mp2t"
	default:
		return "application/octet-stream"
	}
}
