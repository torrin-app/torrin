package release

import (
	"slices"
	"strings"

	tnp "github.com/torrin-app/torrent-name-parser"
)

func ParseSeasonEpisode(title string) (season, episode int, ok bool) {
	info, err := tnp.ParseName(strings.ReplaceAll(title, ".", " "))
	if err != nil || len(info.Episodes) != 1 {
		return 0, 0, false
	}
	switch len(info.Seasons) {
	case 0:
		season = 1
	case 1:
		season = info.Seasons[0]
	default:
		return 0, 0, false
	}
	return season, info.Episodes[0], true
}

func MatchesEpisode(title string, season, episode int) bool {
	if season < 0 || episode <= 0 {
		return false
	}
	info, err := tnp.ParseName(strings.ReplaceAll(title, ".", " "))
	if err != nil {
		return false
	}
	if len(info.Episodes) > 0 {
		if !slices.Contains(info.Episodes, episode) {
			return false
		}
		if len(info.Seasons) == 0 {
			return season == 1
		}
		return slices.Contains(info.Seasons, season)
	}
	return slices.Contains(info.Seasons, season)
}
