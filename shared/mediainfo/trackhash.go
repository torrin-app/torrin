package mediainfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
)

const (
	fpSliceDur    = 2.0
	fpMinForMulti = 30.0
)

// VideoFingerprint returns a container-independent content hash of a file's main
// video track by hashing a few short slices sampled across its runtime (start,
// middle, end). Two releases carrying the same untouched video share a
// fingerprint even with different container, tags or audio. ffmpeg seeks to each
// slice, so it reads only ~tens of MB regardless of file size - cheap enough to
// run over an existing cache. input may be a local path or an HTTP URL.
func VideoFingerprint(ctx context.Context, input string, durationSec float64) (string, error) {
	positions := []float64{0}
	if durationSec >= fpMinForMulti {
		positions = []float64{durationSec * 0.05, durationSec * 0.5, durationSec - fpSliceDur - 2}
	}
	h := sha256.New()
	hashed := false
	for _, pos := range positions {
		if pos < 0 {
			pos = 0
		}
		slice, err := videoSliceHash(ctx, input, pos, fpSliceDur)
		if err != nil || slice == "" {
			continue
		}
		fmt.Fprintf(h, "%s|", slice)
		hashed = true
	}
	if !hashed {
		return "", fmt.Errorf("mediainfo: no video slices hashed for %q", input)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func videoSliceHash(ctx context.Context, input string, start, dur float64) (string, error) {
	out, err := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", start), "-i", input, "-t", fmt.Sprintf("%.3f", dur),
		"-map", "0:v:0", "-c", "copy", "-f", "md5", "-").Output()
	if err != nil {
		return "", err
	}
	return parseFFmpegHash(out), nil
}

func parseFFmpegHash(out []byte) string {
	s := strings.TrimSpace(string(out))
	if i := strings.IndexByte(s, '='); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}
