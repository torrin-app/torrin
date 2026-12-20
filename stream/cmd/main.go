//go:debug tlsmlkem=0

package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
	"github.com/torrin-app/torrin/shared/crypto"
	"github.com/torrin-app/torrin/shared/env"
	"github.com/torrin-app/torrin/shared/jobs"
	"github.com/torrin-app/torrin/shared/rclonerc"
	"github.com/torrin-app/torrin/shared/service"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nuvio"
	"github.com/torrin-app/torrin/stream/internal/server"
)

func main() {
	store := service.StoreFromEnv()
	if u := env.Get("RCLONE_CACHE_URL", ""); u != "" {
		store.SetRcloneCache(u)
		slog.Info("stream reading through rclone cache", "url", u)
	}
	if nd := env.Get("RCLONE_CACHE_NODE_DIRS", ""); nd != "" {
		dirs := map[string]string{}
		for _, pair := range strings.Split(nd, ",") {
			k, v, _ := strings.Cut(pair, "=")
			dirs[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		store.SetRcloneCacheNodeDirs(dirs)
		slog.Info("stream per-node cache routing", "dirs", dirs)
	}

	cipher, err := crypto.NewStream(env.Get("STORAGE_KEY", ""))
	if err != nil {
		slog.Error("storage key", "err", err)
	}
	srv := server.New(store, env.Get("CORS_ORIGIN", "*"), env.Get("API_URL", ""), cipher)
	srv.SetWarmSecret(env.Get("STREAM_INTERNAL_SECRET", ""))
	srv.SetUsenetDisabled(env.Get("USENET_DISABLED", "false") == "true", strings.Split(env.Get("USENET_ALLOW_USERS", ""), ","))
	srv.SetCairnDisabled(env.Get("CAIRN_DISABLED", "false") == "true")
	cairnStore := service.CairnStore()
	if cairnStore == nil {
		cairnStore = store
	}
	srv.SetCairn(cairnStore, nil)
	if creds := systemUsenetCreds(); len(creds) > 0 {
		maxConns := int(env.Int("USENET_MAXCONNS", 20))
		if maxConns < 1 {
			maxConns = 20
		}
		maxPerUser := int(env.Int("CAIRN_STREAM_MAX_PER_USER", 2))
		if maxPerUser < 1 {
			maxPerUser = 2
		}
		if maxPerUser > maxConns {
			maxPerUser = maxConns
		}
		srv.SetCairnLimits(maxConns, maxPerUser)
		pools, release, poolErr := download.AcquireSharedMulti(creds)
		if poolErr != nil {
			slog.Warn("stream: cairn usenet disabled", "err", poolErr)
		} else {
			defer release()
			srv.SetCairn(cairnStore, download.NewArticleFetcher(pools))
			slog.Info("stream serving cairn archives from usenet", "providers", len(creds),
				"max_streams", maxConns, "max_per_user", maxPerUser)
		}
	}

	if dsn, rcURL := env.Get("DATABASE_URL", ""), env.Get("RCLONE_RC_URL", ""); dsn != "" && rcURL != "" {
		users, uErr := auth.NewPostgres(context.Background(), dsn)
		jobsRepo, jErr := jobs.NewPostgres(context.Background(), dsn)
		if uErr == nil && jErr == nil {
			srv.SetBYOS(users, jobsRepo, rclonerc.New(rcURL), rcURL)
			srv.SetNodeResolver(jobsRepo.NodeForInfoHash)
			srv.SetDownloadTokens(jobsRepo)
			slog.Info("stream serving bring-your-own-storage via rclone", "url", rcURL)
			if creds := systemUsenetCreds(); len(creds) > 0 {
				srv.SetUsenet(users, creds)
				slog.Info("stream serving usenet direct streams", "providers", len(creds))
			}
		} else {
			slog.Warn("stream: byos disabled, db unavailable", "users_err", uErr, "jobs_err", jErr)
		}
	}

	if env.Get("USENET_ENGINE", "native") == "nuvio" && env.Get("USENET_HOST", "") != "" {
		startNuvio(srv)
	}

	startPprof()
	slog.Info("stream server started")
	service.Run("stream", "8084", srv.Handler(), service.WithWriteTimeout(0))
}

func startNuvio(srv *server.Server) {
	token := env.Get("NUVIO_TOKEN", "")
	if token == "" {
		slog.Warn("stream: USENET_ENGINE=nuvio but NUVIO_TOKEN unset, using native")
		return
	}
	url := env.Get("NUVIO_URL", "http://127.0.0.1:8099")
	client := nuvio.NewClient(url, token)
	if err := srv.SetNuvio(client); err != nil {
		slog.Warn("stream: nuvio feed setup failed, using native", "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Health(ctx); err != nil {
		slog.Warn("stream: nuvio sidecar not reachable yet, falling back per-request until it is up", "url", url, "err", err)
		return
	}
	slog.Info("stream: nuvio usenet engine active", "url", url)
}

func systemUsenetCreds() []download.Credentials {
	return download.CredentialsFromEnv()
}
