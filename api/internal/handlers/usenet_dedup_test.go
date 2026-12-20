package handlers

import (
	"testing"

	"github.com/torrin-app/torrin/shared/release"
)

// The native usenet ingest path dedups a buffering player's rotated candidates
// by (title, season, episode). These are the real release names from the
// pile-up reports (multiple different NZBs of one episode); each must resolve to
// the same episode coordinates so the second candidate attaches to the first
// job instead of starting another download.
func TestUsenetEpisodeDedupKey(t *testing.T) {
	cases := []struct {
		name       string
		season, ep int
	}{
		{"Futurama.S01E02.The.Series.Has.Landed.1080p.DSNP.WEB-DL.AAC2.0.H.264-OldT", 1, 2},
		{"Futurama.S01E02.The.Series.Has.Landed.720p.WEB-DL", 1, 2},
		{"Gold.Rush.S17E08.Carrying.Parkers.Water.1080p", 17, 8},
		{"That.'90s.Show.S03E02.Doll.Parts.1080p.NF.WEB", 3, 2},
		{"3rd.Rock.from.the.Sun.1996.-.S01E05.-.Dick.Smart", 1, 5},
		{"Spider-Man.The.Animated.Series.S01E03.DSNP.WEB-DL.AAC2.0.H.264", 1, 3},
	}
	for _, c := range cases {
		s, e, ok := release.ParseSeasonEpisode(c.name)
		if !ok || s != c.season || e != c.ep {
			t.Errorf("%q -> (%d,%d,%v), want (%d,%d,true)", c.name, s, e, ok, c.season, c.ep)
		}
	}

	// A movie has no episode coordinates, so it must not collapse into the
	// episode dedup path.
	if _, _, ok := release.ParseSeasonEpisode("The.Imitation.Game.2014.1080p.AMZN.WEB-DL"); ok {
		t.Error("a movie must not parse as an episode")
	}
}
