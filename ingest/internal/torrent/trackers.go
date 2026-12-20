package torrent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/qbit"
)

const trackersURL = "https://raw.githubusercontent.com/ngosang/trackerslist/master/trackers_best.txt"

const fallbackTrackers = `udp://tracker.opentrackr.org:1337/announce
udp://open.demonii.com:1337/announce
udp://open.stealth.si:80/announce
udp://tracker.torrent.eu.org:451/announce
udp://exodus.desync.com:6969/announce
udp://tracker.openbittorrent.com:6969/announce
udp://explodie.org:6969/announce
udp://tracker.tiny-vps.com:6969/announce
udp://tracker.dler.org:6969/announce
udp://open.tracker.cl:1337/announce
udp://opentracker.i2p.rocks:6969/announce
udp://tracker.moeking.me:6969/announce
udp://p4p.arenabg.com:1337/announce
udp://tracker.cyberia.is:6969/announce
udp://tracker.bittor.pw:1337/announce
udp://tracker.theoks.net:6969/announce
udp://tracker.0x7c0.com:6969/announce
udp://tracker.dump.cl:6969/announce
udp://tracker.srv00.com:6969/announce
udp://ttk2.nbaonlineservice.com:6969/announce
udp://tracker-udp.gbitt.info:80/announce
udp://open.free-tracker.ga:6969/announce
udp://isk.richardsw.club:6969/announce
udp://bt1.archive.org:6969/announce
udp://bt2.archive.org:6969/announce
udp://retracker01-msk-virt.corbina.net:80/announce
https://tracker.tamersunion.org:443/announce
https://tracker.gbitt.info:443/announce
http://tracker.openbittorrent.com:80/announce
http://tracker.gbitt.info/announce`

// StartTrackerRefresh keeps qBittorrent's auto-add-trackers list in sync with the
// ngosang "best" list (curated, updated daily upstream), qBit appends these to
// every new torrent, improving peer discovery for less popular content. Refreshes
// on startup, then daily.
func StartTrackerRefresh(ctx context.Context, qb *qbit.Client) {
	refresh := func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, trackersURL, nil)
		resp, err := http.DefaultClient.Do(req)
		trackers := ""
		if err != nil {
			slog.Warn("tracker refresh: fetch failed, using fallback", "err", err)
		} else {
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			trackers = strings.TrimSpace(string(body))
			if resp.StatusCode != 200 {
				slog.Warn("tracker refresh: bad list, using fallback", "status", resp.StatusCode)
				trackers = ""
			}
		}
		if trackers == "" {
			trackers = fallbackTrackers
		}
		if qb.Login() != nil {
			return
		}
		if err := qb.SetAutoTrackers(trackers); err != nil {
			slog.Warn("tracker refresh: set failed", "err", err)
			return
		}
		slog.Info("qbit auto-trackers updated", "lines", strings.Count(trackers, "\n")+1)
	}
	refresh()
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			refresh()
		}
	}
}
