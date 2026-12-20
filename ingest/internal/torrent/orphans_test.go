package torrent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/qbit"
)

func reaperServer(t *testing.T, infoJSON string, deleted *sync.Map) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("Ok.")) })
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(infoJSON)) })
	mux.HandleFunc("/api/v2/torrents/delete", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		deleted.Store(strings.ToLower(r.FormValue("hashes")), true)
		w.WriteHeader(200)
	})
	return httptest.NewServer(mux)
}

func TestReapHoldsNewOrphanThenReaps(t *testing.T) {
	var deleted sync.Map
	srv := reaperServer(t, `[{"hash":"abc","name":"x","state":"stalledDL","dlspeed":0}]`, &deleted)
	defer srv.Close()
	r := &Runner{qb: qbit.NewClient(srv.URL, "u", "p"), repo: &fakeRepo{}, allNodes: true}

	r.ReapOrphans(context.Background())
	if _, ok := deleted.Load("abc"); ok {
		t.Fatal("a freshly-orphaned torrent must not be reaped within the grace window")
	}
	if _, tracked := r.orphanSince.Load("abc"); !tracked {
		t.Fatal("orphan should be tracked for grace timing")
	}

	r.orphanSince.Store("abc", time.Now().Add(-orphanGrace-time.Minute))
	r.ReapOrphans(context.Background())
	if _, ok := deleted.Load("abc"); !ok {
		t.Fatal("an orphan past the grace window must be reaped")
	}
}

func TestReapSkipsDownloadingAndLiveJobs(t *testing.T) {
	var deleted sync.Map
	// hash "live" has an active job; hash "dl" is jobless but actively downloading.
	srv := reaperServer(t, `[{"hash":"live","name":"l","state":"downloading","dlspeed":500},{"hash":"dl","name":"d","state":"downloading","dlspeed":500}]`, &deleted)
	defer srv.Close()
	fr := &fakeRepo{byStatus: map[jobs.Status][]*jobs.Job{
		jobs.StatusDownloading: {{InfoHash: "live", Node: "n"}},
	}}
	r := &Runner{qb: qbit.NewClient(srv.URL, "u", "p"), repo: fr, allNodes: true}

	r.orphanSince.Store("dl", time.Now().Add(-orphanGrace-time.Minute))
	r.ReapOrphans(context.Background())

	if _, ok := deleted.Load("live"); ok {
		t.Fatal("a torrent with a live job must never be reaped")
	}
	if _, ok := deleted.Load("dl"); ok {
		t.Fatal("a jobless torrent still pulling bytes must not be reaped mid-transfer")
	}
	if _, tracked := r.orphanSince.Load("dl"); tracked {
		t.Fatal("an actively-downloading orphan should clear its grace timer")
	}
}
