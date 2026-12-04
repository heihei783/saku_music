// Command saku runs the saku_music gateway.
//
//	saku                      # start, spawning the api-enhanced sidecar
//	SAKU_NETEASE_BASE_URL=… saku   # attach to an already running upstream
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/config"
	"github.com/heihei783/saku_music/internal/infra/httpx"
	"github.com/heihei783/saku_music/internal/infra/session"
	"github.com/heihei783/saku_music/internal/infra/upstream"
	"github.com/heihei783/saku_music/internal/platform/kugou"
	"github.com/heihei783/saku_music/internal/platform/netease"
	"github.com/heihei783/saku_music/internal/platform/qq"
	"github.com/heihei783/saku_music/internal/service"
	"github.com/heihei783/saku_music/internal/transport"
	"github.com/heihei783/saku_music/internal/transport/handler"
	"github.com/heihei783/saku_music/web"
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
		"sessions", cfg.SessionStorePath(),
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

	neteaseReady := false
	if cfg.Netease.AutoStart {
		startCtx, cancel := context.WithTimeout(ctx, cfg.Netease.StartTimeout+15*time.Second)
		if err := sidecar.Ensure(startCtx); err != nil {
			log.Warn("netease upstream is not ready; the gateway still starts",
				"err", err,
				"hint", "cd deploy/netease && npm install && npm start",
			)
		} else {
			neteaseReady = true
		}
		cancel()
	} else {
		log.Info("netease autostart disabled; expecting an external api-enhanced instance", "base", cfg.Netease.BaseURL)
		neteaseReady = sidecar.Status(ctx).Healthy
	}
	defer sidecar.Stop()

	neteaseProvider, err := netease.NewProvider(cfg.Netease.BaseURL, cfg.Netease.RequestTimeout, cfg.Netease.RealIP, log)
	if err != nil {
		return err
	}

	registry := domain.NewRegistry()
	registry.Add(neteaseProvider)

	// 酷狗账号走 sidecar（扫码/短信/资料都在里面）；没装也能回退纯 Go。
	kugouSidecar, kugouErr := upstream.New(upstream.Options{
		Name:         "kugou",
		Dir:          cfg.Kugou.Dir,
		Script:       cfg.Kugou.Script,
		NodeBin:      cfg.Kugou.NodeBin,
		Port:         cfg.Kugou.Port,
		BaseURL:      cfg.Kugou.BaseURL,
		AutoStart:    cfg.Kugou.AutoStart,
		HealthPath:   "/",
		StartTimeout: cfg.Kugou.StartTimeout,
		Env:          map[string]string{"platform": "lite"},
		Log:          log,
	})
	kugouReady := false
	if kugouErr != nil {
		log.Warn("kugou sidecar config invalid; falling back to pure Go", "err", kugouErr)
	} else {
		sidecars = append(sidecars, kugouSidecar)
		if cfg.Kugou.AutoStart {
			kugouCtx, kugouCancel := context.WithTimeout(ctx, cfg.Kugou.StartTimeout+15*time.Second)
			if err := kugouSidecar.Ensure(kugouCtx); err != nil {
				log.Warn("kugou sidecar is not ready; kugou login falls back to pure Go",
					"err", err, "hint", "cd deploy/kugou && npm install")
			} else {
				kugouReady = true
			}
			kugouCancel()
		} else {
			kugouReady = kugouSidecar.Status(ctx).Healthy
		}
		defer kugouSidecar.Stop()
	}

	// QQ sidecar 的登录态默认只在内存里，进程一重启就失效（每次都要重新扫码）。
	// 它自带加密落盘的会话仓库，但要求同时给两个环境变量才启用：
	//   QQ_AUTH_SESSION_PATH  加密后的会话文件
	//   QQ_SESSION_SECRET     加密密钥（必须稳定，否则重启后解不开）
	// 密钥我们只生成一次并存在数据目录里（0600），之后每次复用。
	qqEnv := map[string]string{
		"QQ_AUTH_SESSION_PATH": filepath.Join(cfg.DataDir, "qq-auth-session.enc"),
	}
	if secret, keyErr := loadOrCreateSecret(filepath.Join(cfg.DataDir, "qq-session.key")); keyErr != nil {
		log.Warn("qq session secret unavailable; QQ login will not survive restarts", "err", keyErr)
	} else {
		qqEnv["QQ_SESSION_SECRET"] = secret
	}
	// QQ 音乐账号走 sidecar（完整 ptlogin/微信/musicu）；没装就回退 music-lib。
	qqSidecar, qqErr := upstream.New(upstream.Options{
		Name:      "qq",
		Dir:       cfg.QQ.Dir,
		Script:    cfg.QQ.Script,
		Args:      []string{"-r", "ts-node/register/transpile-only"},
		NodeBin:   cfg.QQ.NodeBin,
		Port:      cfg.QQ.Port,
		BaseURL:   cfg.QQ.BaseURL,
		AutoStart: cfg.QQ.AutoStart,
		// 探针必须是幂等端点：/login/qr/key 每次都会生成一个 unikey。
		HealthPath:   "/login/channels",
		StartTimeout: cfg.QQ.StartTimeout,
		Env:          qqEnv,
		Log:          log,
	})
	qqReady := false
	if qqErr != nil {
		log.Warn("qq sidecar config invalid; falling back to music-lib", "err", qqErr)
	} else {
		sidecars = append(sidecars, qqSidecar)
		if cfg.QQ.AutoStart {
			qqCtx, qqCancel := context.WithTimeout(ctx, cfg.QQ.StartTimeout+15*time.Second)
			if err := qqSidecar.Ensure(qqCtx); err != nil {
				log.Warn("qq sidecar is not ready; qq login falls back to music-lib",
					"err", err, "hint", "cd deploy/qq && npm install --ignore-scripts")
			} else {
				qqReady = true
			}
			qqCancel()
		} else {
			qqReady = qqSidecar.Status(ctx).Healthy
		}
		defer qqSidecar.Stop()
	}

	// 只有 sidecar 真的可用时才把登录/播放交给它，否则 capabilities 会谎报 sms。
	neteaseBase, kugouBase, qqBase := "", "", ""
	if neteaseReady {
		neteaseBase = cfg.Netease.BaseURL
	}
	if kugouReady {
		kugouBase = cfg.Kugou.BaseURL
	}
	if !neteaseReady {
		log.Warn("netease sidecar unavailable; login/playback run in pure-Go mode (no sms)")
	}
	if !kugouReady {
		log.Warn("kugou sidecar unavailable; login runs in pure-Go mode (qr only)")
	}
	if qqReady {
		qqBase = cfg.QQ.BaseURL
	} else {
		log.Warn("qq sidecar unavailable; qq login runs on music-lib (qr confirm may fail)")
	}

	// 音乐能力目录：适配器显式装配，服务只认接口。
	httpClient := httpx.NewClient(cfg.Netease.RequestTimeout)
	qqClient := qq.NewClient(qqBase, cfg.QQ.RequestTimeout)
	kgClient := kugou.NewClient(kugouBase, cfg.Kugou.RequestTimeout)
	catalogService := service.NewCatalogService(
		netease.NewAdapter(httpClient, neteaseBase),
		qq.NewAdapter(httpClient, qqClient),
		kugou.NewAdapter(httpClient, kgClient),
	).WithLogger(log)

	authService := service.NewAuthService(
		netease.NewAuth(neteaseBase, cfg.Netease.RequestTimeout),
		qq.NewAuth(qqBase, cfg.QQ.RequestTimeout),
		kugou.NewAuth(kugouBase, cfg.Kugou.RequestTimeout),
	)

	musicService := service.NewMusicService(
		registry,
		catalogService,
		netease.NewBackend(registry),
		qq.NewBackend(qqClient, catalogService),
		kugou.NewBackend(kgClient),
	)

	api := transport.New(handler.Deps{
		Cfg:      cfg,
		Reg:      registry,
		Sessions: store,
		Sidecars: sidecars,
		Catalog:  catalogService,
		Auth:     authService,
		Music:    musicService,
		WebUI:    web.FS,
		Log:      log,
	})
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	studioURL := studioBaseURL(cfg.Addr) + "/studio/"
	log.Info("gateway listening",
		"studio", studioURL,
		"console", studioBaseURL(cfg.Addr)+"/console",
		"search", studioBaseURL(cfg.Addr)+"/api/v1/search?q=七里香",
	)
	if cfg.AutoOpen {
		go openBrowser(studioURL, log)
	}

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

// loadOrCreateSecret 读取（或首次生成）一个只有当前用户可读的密钥文件。
// QQ sidecar 用它加密落盘的登录会话；密钥换了旧文件就解不开，所以必须稳定复用。
func loadOrCreateSecret(path string) (string, error) {
	if raw, err := os.ReadFile(path); err == nil {
		if secret := strings.TrimSpace(string(raw)); secret != "" {
			return secret, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return "", err
	}
	return secret, nil
}

func studioBaseURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func openBrowser(target string, log *slog.Logger) {
	time.Sleep(150 * time.Millisecond)
	var cmds []*exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmds = []*exec.Cmd{
			exec.Command("cmd", "/c", "start", "", target),
			exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", "Start-Process", target),
			exec.Command("rundll32", "url.dll,FileProtocolHandler", target),
		}
	case "darwin":
		cmds = []*exec.Cmd{exec.Command("open", target)}
	default:
		cmds = []*exec.Cmd{exec.Command("xdg-open", target)}
	}
	var lastErr error
	for _, cmd := range cmds {
		if err := cmd.Run(); err == nil {
			return
		} else {
			lastErr = err
		}
	}
	if lastErr != nil && log != nil {
		log.Warn("failed to open browser automatically", "url", target, "err", lastErr)
	}
}
