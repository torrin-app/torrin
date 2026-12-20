package handlers

import (
	"fmt"

	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/keyed"
)

func lockGrab(hash string) func() { return keyed.Lock(hash) }

// lockEpisode serializes concurrent grabs for the same user+episode so a player
// that fires several stream requests from one click can't race past the reuse
// check and start a download per request. Keyed on the same identity
// EpisodeReuseJob dedups on.
func lockEpisode(userID, name string, season, episode int) func() {
	return keyed.Lock(fmt.Sprintf("ep|%s|%s|%d|%d", userID, jobs.TitleNorm(name), season, episode))
}
