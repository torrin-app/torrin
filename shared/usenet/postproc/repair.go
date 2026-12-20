package postproc

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrUnrepairable means a par2 set was present but the release is too damaged
// (missing articles) for par2 to repair, so publishing it would ship a corrupt
// file. The job should fail instead.
var ErrUnrepairable = errors.New("postproc: release incomplete, par2 cannot repair")

func repair(dir string) error {
	ensurePar2Ext(dir)
	par2 := findPar2(dir)
	if par2 == "" {
		slog.Info("postproc: no par2 set found, skipping repair", "dir", dir)
		return nil
	}
	if _, err := exec.LookPath("par2"); err != nil {
		slog.Warn("postproc: par2 binary missing, cannot repair/deobfuscate")
		return nil
	}
	cmd := exec.Command("par2", "repair", filepath.Base(par2))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	tail := strings.TrimSpace(string(out))
	if len(tail) > 400 {
		tail = tail[len(tail)-400:]
	}
	code := exitCode(err)
	slog.Info("postproc: par2 repair", "file", filepath.Base(par2), "exit", code, "out", tail)
	return repairVerdict(code)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// repairVerdict maps a par2cmdline exit code to a result. 0 = files complete or
// repaired, 1 = repair was possible; both are fine. 2+ mean the set is damaged
// beyond repair (2 not enough blocks, 4 par files corrupt, 5 repaired-but-still-
// corrupt, etc.) so the release must not be published.
func repairVerdict(code int) error {
	if code == 0 || code == 1 {
		return nil
	}
	return ErrUnrepairable
}

var par2Magic = []byte("PAR2\x00PKT")

func ensurePar2Ext(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(strings.ToLower(e.Name()), ".par2") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if !hasMagic(p, par2Magic) {
			continue
		}
		renamed := p + ".par2"
		if _, err := os.Stat(renamed); err == nil {
			continue
		}
		if err := os.Rename(p, renamed); err != nil {
			slog.Warn("postproc: could not add .par2 extension", "file", e.Name(), "err", err)
		}
	}
}

func findPar2(dir string) string {
	if v := firstGlob(dir, "*.par2"); v != "" {
		return v
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if p := filepath.Join(dir, e.Name()); hasMagic(p, par2Magic) {
			return p
		}
	}
	return ""
}

func hasMagic(path string, magic []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(magic))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return bytes.Equal(buf, magic)
}
