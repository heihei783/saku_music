// Package httpapi exposes the gateway over HTTP.
//
// Three surfaces exist side by side:
//
//	/api/v1/...          normalised, provider-agnostic (search, login, library)
//	/meting?…           Meting-compatible four-platform API (see handlers_meting)
//	/api/<provider>/...  raw passthrough to that provider's upstream service
//
// The raw surface is what makes api-enhanced's 459 NetEase routes usable on day
// one; the normalised surface is what the app, the playlist logic and the agent
// are supposed to use so a second provider is a drop-in.
package httpapi

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/config"
	"github.com/heihei783/saku_music/internal/kugouapi"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/qqapi"
	"github.com/heihei783/saku_music/internal/session"
	"github.com/heihei783/saku_music/internal/upstream"
)

//go:embed webui
var webui embed.FS

// Server wires configuration, providers, sessions and sidecars into a handler.
type Server struct {
	cfg      config.Config
	reg      *music.Registry
	sessions *session.Store
	sidecars []*upstream.Sidecar
	catalog  *catalog.Service
	auth     *auth.Service
	// qq 是 QQ 音乐 sidecar 的客户端：个人库与播放地址都靠它（公开接口匿名拿不到）。
	qq *qqapi.Client
	// kugou 同理：个人歌单与"我喜欢"都要登录 cookie。
	kugou   *kugouapi.Client
	log     *slog.Logger
	started time.Time
	handler http.Handler
}

// New builds the HTTP layer. Handler() must be called after all sidecars are
// registered; the returned *Server is immutable afterwards.
func New(cfg config.Config, reg *music.Registry, sessions *session.Store, sidecars []*upstream.Sidecar, cat *catalog.Service, authSvc *auth.Service, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		cfg:      cfg,
		reg:      reg,
		sessions: sessions,
		sidecars: sidecars,
		qq:       qqapi.New(cfg.QQ.BaseURL, cfg.QQ.RequestTimeout),
		kugou:    kugouapi.New(cfg.Kugou.BaseURL, cfg.Kugou.RequestTimeout),
		catalog:  cat,
		auth:     authSvc,
		log:      log,
		started:  time.Now(),
	}
	s.handler = s.routes()
	return s
}

// Handler returns the composed HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/providers", s.handleProviders)
	mux.HandleFunc("GET /api/v1/search", s.handleSearch)

	mux.HandleFunc("GET /api/v1/auth/{provider}/capabilities", s.handleAuthCapabilities)
	mux.HandleFunc("POST /api/v1/auth/{provider}/qr", s.handleQRLogin)
	mux.HandleFunc("GET /api/v1/auth/{provider}/qr/check", s.handleQRPoll)
	mux.HandleFunc("GET /api/v1/auth/{provider}/qr/stream", s.handleQRStream)
	mux.HandleFunc("POST /api/v1/auth/{provider}/login", s.handlePasswordLogin)
	mux.HandleFunc("GET /api/v1/auth/{provider}/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/{provider}/logout", s.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/{provider}/cookie", s.handleCookieLogin)
	mux.HandleFunc("POST /api/v1/auth/{provider}/sms/send", s.handleSMSSend)
	mux.HandleFunc("POST /api/v1/auth/{provider}/sms/login", s.handleSMSLogin)

	// 个人音乐库与曲库详情
	mux.HandleFunc("GET /api/v1/me/liked", s.handleMeLiked)
	mux.HandleFunc("POST /api/v1/me/like", s.handleLike)
	mux.HandleFunc("GET /api/v1/me/playlists", s.handleMePlaylists)
	mux.HandleFunc("GET /api/v1/playlists/{id}", s.handlePlaylist)
	mux.HandleFunc("GET /api/v1/albums/{id}", s.handleAlbum)
	mux.HandleFunc("GET /api/v1/artists/{id}", s.handleArtist)
	mux.HandleFunc("GET /api/v1/discover", s.handleDiscover)
	mux.HandleFunc("POST /api/v1/auth/kugou/vip/checkin", s.handleKugouVIPCheckin)

	// 静态资源代理（封面 / 头像 / 音频，绕过防盗链与混合内容）
	mux.HandleFunc("GET /api/v1/qr", s.handleQRImage)
	mux.HandleFunc("GET /api/v1/image", s.handleImage)
	mux.HandleFunc("GET /api/v1/audio", s.handleAudio)

	// Meting 兼容层：四平台统一入口（/api.php 为别名）
	mux.HandleFunc("GET /meting", s.handleMeting)
	mux.HandleFunc("GET /api.php", s.handleMeting)

	// Raw passthrough: /api/netease/song/url/v1, /api/netease/lyric, ...
	mux.Handle("/api/", http.HandlerFunc(s.handleRaw))

	// 根路径直接进新界面；旧的调试控制台留在 /console（不删，联调时还要用）。
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/studio/", http.StatusFound)
	})
	mux.HandleFunc("GET /console", s.handleIndex)
	mux.HandleFunc("GET /console/{$}", s.handleIndex)

	// saku studio：前端主界面（浅蓝毛玻璃 + 可收起边框 + 跨平台聚合）。
	// 静态资源从内嵌 FS 出，保持零构建、零外部请求。
	mux.HandleFunc("GET /studio", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/studio/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /studio/{$}", s.handleStudio)
	mux.Handle("GET /studio/{asset...}", s.handleStudioAsset())

	mux.HandleFunc("/", s.handleNotFound)

	return s.recoverMW(s.logMW(s.corsMW(s.sessionMiddleware(mux))))
}

/* --------------------------------------------------------------- middleware */

func (s *Server) recoverMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				s.log.Error("panic in handler",
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				writeError(w, r, music.NewError(http.StatusInternalServerError, music.CodeInternal, "服务内部错误"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := randomID(8)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, requestID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-Id", requestID)

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		level := slog.LevelInfo
		if rec.status >= 500 {
			level = slog.LevelError
		} else if rec.status >= 400 {
			level = slog.LevelWarn
		}
		s.log.Log(ctx, level, "http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"ms", time.Since(start).Milliseconds(),
			"req", requestID,
		)
	})
}

func (s *Server) corsMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allowed := origin != "" && s.originAllowed(origin)
		if allowed {
			// 只对白名单回显，且只在白名单内才允许携带凭据；
			// 否则任意站点都能带着 saku_sid 发起跨源请求读响应。
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Expose-Headers", SessionHeader+", X-Request-Id")
		}
		if origin != "" {
			w.Header().Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			if allowed {
				w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization,"+SessionHeader+",X-Requested-With")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// originAllowed 判断跨源来源是否在白名单内。
//
// 默认只放行本机回环地址（studio 是同源打开，不需要 CORS）；
// 额外来源用 SAKU_ALLOWED_ORIGINS 逗号分隔配置。
func (s *Server) originAllowed(origin string) bool {
	normalized := strings.TrimRight(strings.ToLower(origin), "/")
	for _, allowed := range s.cfg.AllowedOrigins {
		if strings.TrimRight(strings.ToLower(allowed), "/") == normalized {
			return true
		}
	}
	// 本机回环：http(s)://127.0.0.1[:port] / localhost[:port]
	rest, ok := strings.CutPrefix(normalized, "http://")
	if !ok {
		rest, ok = strings.CutPrefix(normalized, "https://")
	}
	if !ok {
		return false
	}
	host := rest
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	if h, _, found := strings.Cut(host, ":"); found {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

/* ----------------------------------------------------------------- helpers */

// providerFor resolves the {provider} path value.
func (s *Server) providerFor(r *http.Request) (music.Provider, string, error) {
	id := strings.TrimSpace(r.PathValue("provider"))
	if id == "" {
		return nil, "", music.ErrBadRequest("缺少 provider")
	}
	p, err := s.reg.MustGet(id)
	if err != nil {
		return nil, id, err
	}
	return p, id, nil
}

// providerOrSingle resolves an optional ?provider=, defaulting to the only
// registered provider (the common case while 网易云 is the sole backend).
func (s *Server) providerOrSingle(r *http.Request) (music.Provider, string, error) {
	id := strings.TrimSpace(r.URL.Query().Get("provider"))
	if id != "" {
		p, err := s.reg.MustGet(id)
		if err != nil {
			return nil, id, err
		}
		return p, id, nil
	}
	all := s.reg.All()
	switch len(all) {
	case 0:
		return nil, "", music.NewError(http.StatusServiceUnavailable, music.CodeProviderNotFound, "没有已注册的音乐提供方")
	case 1:
		return all[0], all[0].Info().ID, nil
	default:
		return nil, "", music.ErrBadRequest("已注册多个提供方，请用 ?provider= 指定其一：%s", strings.Join(s.reg.IDs(), ", "))
	}
}

func (s *Server) healthOf(ctx context.Context, p music.Provider) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := p.Health(ctx); err != nil {
		return false, music.MessageOf(err)
	}
	return true, ""
}

/* ------------------------------------------------------------------ index */

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	page, err := webui.ReadFile("webui/index.html")
	if err != nil {
		writeError(w, r, music.NewError(http.StatusInternalServerError, music.CodeInternal, "控制台页面缺失"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, music.NewError(http.StatusNotFound, music.CodeNotFound, "没有这个接口：%s %s", r.Method, r.URL.Path))
}

/* ---------------------------------------------------------------- studio */

// handleStudio serves the redesigned interface shell at /studio/.
//
// It stays a single embedded HTML file so the gateway keeps its "no build step"
// property: open the URL, the interface is there. Assets come from
// handleStudioAsset, so nothing is fetched from a CDN.
func (s *Server) handleStudio(w http.ResponseWriter, r *http.Request) {
	page, err := webui.ReadFile("webui/studio.html")
	if err != nil {
		writeError(w, r, music.NewError(http.StatusInternalServerError, music.CodeInternal, "studio 页面缺失"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

// handleStudioAsset serves webui/studio/* (app.css, api.js, theme.js, app.js).
// Path mapping: /studio/studio/app.css → webui/studio/app.css.
func (s *Server) handleStudioAsset() http.Handler {
	sub, err := fs.Sub(webui, "webui")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, music.NewError(http.StatusInternalServerError, music.CodeInternal, "studio 资源不可用"))
		})
	}
	files := http.FileServer(http.FS(sub))
	return http.StripPrefix("/studio/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 内嵌 FS 没有 ETag，开发期直接不缓存，改完页面刷新就见效
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	}))
}

/* ------------------------------------------------------------------ health */

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	type providerHealth struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Healthy bool   `json:"healthy"`
		Error   string `json:"error,omitempty"`
	}
	payload := struct {
		Status    string            `json:"status"`
		UptimeSec int64             `json:"uptimeSec"`
		Providers []providerHealth  `json:"providers"`
		Sidecars  []upstream.Status `json:"sidecars"`
	}{
		Status:    "ok",
		UptimeSec: int64(time.Since(s.started).Seconds()),
	}
	ready := false
	for _, p := range s.reg.All() {
		ok, msg := s.healthOf(r.Context(), p)
		info := p.Info()
		payload.Providers = append(payload.Providers, providerHealth{ID: info.ID, Name: info.Name, Healthy: ok, Error: msg})
		if ok {
			ready = true
		}
	}
	for _, sc := range s.sidecars {
		payload.Sidecars = append(payload.Sidecars, sc.Status(r.Context()))
	}
	if !ready {
		payload.Status = "degraded"
	}
	writeJSON(w, http.StatusOK, payload)
}

// sidecarFor 按 provider 名找它的 sidecar（名字沿用 upstream.Options.Name）。
func (s *Server) sidecarFor(provider string) *upstream.Sidecar {
	// provider 名和 sidecar 名不完全一样：tencent 的 sidecar 叫 qq
	aliases := map[string]string{"tencent": "qq"}
	name := provider
	if alias, ok := aliases[provider]; ok {
		name = alias
	}
	for _, sc := range s.sidecars {
		if sc.Name() == name || sc.Name() == provider {
			return sc
		}
	}
	return nil
}

// kickSidecar 在后台把 sidecar 拉起来。QQ 的 ts-node 冷启动要几十秒，
// 这里不阻塞请求：先返回 503 让前端自动重试，进程起来了下一次就成了。
func (s *Server) kickSidecar(provider string) {
	sc := s.sidecarFor(provider)
	if sc == nil {
		return
	}
	go func() {
		// 注意：不能给这个 ctx 加超时/取消。upstream.Start 用 exec.CommandContext
		// 绑定 ctx，ctx 一取消子进程就被杀 —— 之前 sidecar "启动成功后立刻消失"
		// 就是这么来的。等待上限由 Sidecar.StartTimeout 自己兜。
		if err := sc.Ensure(context.Background()); err != nil {
			s.log.Warn("sidecar ensure failed", "sidecar", provider, "err", err)
			return
		}
		s.log.Info("sidecar ready", "sidecar", provider)
	}()
}
