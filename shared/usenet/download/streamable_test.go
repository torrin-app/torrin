package download

import (
	"context"
	"testing"

	"github.com/torrin-app/torrin/shared/usenet/nzb"
)

func TestProbeStreamableNoFetch(t *testing.T) {
	cases := []struct {
		name  string
		files []nzb.File
		want  StreamVerdict
	}{
		{"single mkv", []nzb.File{vidFile("movie.mkv")}, StreamVerdict{true, ReasonSingleFile}},
		{"single mkv with par2", []nzb.File{vidFile("movie.mkv"), vidFile("movie.par2")}, StreamVerdict{true, ReasonSingleFile}},
		{"no video", []nzb.File{vidFile("readme.nfo")}, StreamVerdict{false, ReasonNoVideo}},
	}
	for _, c := range cases {
		// nil pools is safe: single-file and no-video are decided from the NZB.
		got := ProbeStreamable(context.Background(), nil, &nzb.NZB{Files: c.files})
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
