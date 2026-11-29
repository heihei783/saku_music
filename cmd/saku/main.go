// Command saku runs the saku_music gateway.
//
//	saku                      # start, spawning the api-enhanced sidecar
//	SAKU_NETEASE_BASE_URL=… saku   # attach to an already running upstream
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	kuguoadapter "github.com/heihei783/saku_music/internal/adapter/kugou"
	kuwoadapter "github.com/heihei783/saku_music/internal/adapter/kuwo"
	neteaseadapter "github.com/heihei783/saku_music/internal/adapter/netease"
	tencentadapter "github.com/heihei783/saku_music/internal/adapter/tencent"
	"github.com/heihei783/saku_music/internal/auth"
	authkugou "github.com/heihei783/saku_music/internal/auth/kugou"
	authkuwo "github.com/heihei783/saku_music/internal/auth/kuwo"
	authnetease "github.com/heihei783/saku_music/internal/auth/netease"
	authqq "github.com/heihei783/saku_music/internal/auth/qq"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/config"
	"github.com/heihei783/saku_music/internal/httpapi"
	"github.com/heihei783/saku_music/internal/httpx"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/music/netease"
	"github.com/heihei783/saku_music/internal/session"
	"github.com/heihei783/saku_music/internal/upstream"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "saku: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	_ = config.LoadDotEnv(".env")

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log, logCloser := newLogger(cfg.LogLevel, cfg.LogFile)
	if logCloser != nil {
		defer logCloser.Close()
	}
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("starting saku_music gateway",
		"addr", cfg.Addr,
		"dataDir", cfg.DataDir,
		"netease", cfg.Netease.BaseURL,
		"autostart", cfg.Netease.AutoStart,
	)

	store, err := session.NewStore(cfg.SessionStorePath(), cfg.SessionTTL, log)
	if err != nil {
		return fmt.Errorf("load session store: %w", err)
	}
	go store.Run(ctx, 30*time.Second)

	sidecar, err := upstream.New(upstream.Options{
		Name:         "netease",
		Dir:          cfg.Netease.Dir,
		Script:       cfg.Netease.Script,
		NodeBin:      cfg.Netease.NodeBin,
		Port:         cfg.Netease.Port,
		BaseURL:      cfg.Netease.BaseURL,
		AutoStart:    cfg.Netease.AutoStart,
		HealthPath:   "/",
		StartTimeout: cfg.Netease.StartTimeout,
		Log:          log,
	})
	if err != nil {
		return err
	}
	sidecars := []*upstream.Sidecar{sidecar}

	if cfg.Netease.AutoStart {
		startCtx, cancel := context.WithTimeout(ctx, cfg.Netease.StartTimeout+15*time.Second)
		if err := sidecar.Ensure(startCtx); err != nil {
			log.Warn("netease upstream is not ready; the gateway still starts",
				"err", err,
				"hint", "cd deploy/netease && npm install && npm start",
			)
		}
		cancel()
	} else {
		log.Info("netease autostart disabled; expecting an external api-enhanced instance", "base", cfg.Netease.BaseURL)
	}
	defer sidecar.Stop()

	neteaseProvider, err := netease.New(cfg.Netease.BaseURL, cfg.Netease.RequestTimeout, cfg.Netease.RealIP, log)
	if err != nil {
		return err
	}

	registry := music.NewRegistry()
	registry.Add(neteaseProvider)

	// 音乐能力目录：适配器显式装配，服务只认接口。
	httpClient := httpx.NewClient(cfg.Netease.RequestTimeout)
	catalogService := catalog.NewService(
		neteaseadapter.New(httpClient),
		tencentadapter.New(httpClient),
		kuguoadapter.New(httpClient),
		kuwoadapter.New(httpClient),
	).WithLogger(log)

	authService := auth.NewService(
		authnetease.New(cfg.Netease.BaseURL),
		authqq.New(),
		authkugou.New(),
		authkuwo.New(),
	)

	api := httpapi.New(cfg, registry, store, sidecars, catalogService, authService, log)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()
	log.Info("gateway listening",
		"console", "http://"+cfg.Addr+"/",
		"search", "http://"+cfg.Addr+"/api/v1/search?q=七里香",
		"raw", "http://"+cfg.Addr+"/api/netease/song/url/v1?id=347230&level=exhigh",
	)

	select {
	case <-ctx.Done():
		log.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("http shutdown", "err", err)
	}
	sidecar.Stop()
	if err := store.Save(); err != nil {
		log.Warn("persist sessions", "err", err)
	}
	log.Info("bye")
	return nil
}

// newLogger builds the process logger. When logFile is set every line is also
// appended to that file, which is how `scripts/dev.ps1` (and any daemon setup)
// keeps logs without redirecting the child's stdio handles.
func newLogger(level, logFile string) (*slog.Logger, io.Closer) {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	var writers []io.Writer
	writers = append(writers, os.Stdout)
	var closer io.Closer
	if strings.TrimSpace(logFile) != "" {
		if dir := filepath.Dir(logFile); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			fmt.Fprintf(os.Stderr, "saku: cannot open log file %s: %v\n", logFile, err)
		} else {
			writers = append(writers, f)
			closer = f
		}
	}

	handler := slog.NewTextHandler(io.MultiWriter(writers...), &slog.HandlerOptions{Level: lvl})
	return slog.New(handler), closer
}
