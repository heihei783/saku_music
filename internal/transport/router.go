// Package transport exposes the gateway over HTTP using modular middleware,
// response helpers, and endpoint handlers.
package transport

import (
	"net/http"

	"github.com/heihei783/saku_music/internal/transport/handler"
	"github.com/heihei783/saku_music/internal/transport/middleware"
)

// Server wires configuration, services and web assets into an HTTP handler.
type Server struct {
	handler http.Handler
}

// New constructs the HTTP transport server from handler.Deps.
func New(deps handler.Deps) *Server {
	h := handler.New(deps)
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", h.HandleHealth)
	mux.HandleFunc("GET /api/v1/providers", h.HandleProviders)
	mux.HandleFunc("GET /api/v1/search", h.HandleSearch)

	mux.HandleFunc("GET /api/v1/auth/{provider}/capabilities", h.HandleAuthCapabilities)
	mux.HandleFunc("POST /api/v1/auth/{provider}/qr", h.HandleQRLogin)
	mux.HandleFunc("GET /api/v1/auth/{provider}/qr/check", h.HandleQRPoll)
	mux.HandleFunc("GET /api/v1/auth/{provider}/qr/stream", h.HandleQRStream)
	mux.HandleFunc("POST /api/v1/auth/{provider}/login", h.HandlePasswordLogin)
	mux.HandleFunc("GET /api/v1/auth/{provider}/status", h.HandleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/{provider}/logout", h.HandleLogout)
	mux.HandleFunc("POST /api/v1/auth/{provider}/cookie", h.HandleCookieLogin)
	mux.HandleFunc("POST /api/v1/auth/{provider}/sms/send", h.HandleSMSSend)
	mux.HandleFunc("POST /api/v1/auth/{provider}/sms/login", h.HandleSMSLogin)

	// 个人音乐库、曲库详情与发现页
	mux.HandleFunc("GET /api/v1/me/liked", h.HandleMeLiked)
	mux.HandleFunc("POST /api/v1/me/like", h.HandleLike)
	mux.HandleFunc("GET /api/v1/me/playlists", h.HandleMePlaylists)
	mux.HandleFunc("GET /api/v1/playlists/{id}", h.HandlePlaylist)
	mux.HandleFunc("GET /api/v1/albums/{id}", h.HandleAlbum)
	mux.HandleFunc("GET /api/v1/artists/{id}", h.HandleArtist)
	mux.HandleFunc("GET /api/v1/discover", h.HandleDiscover)
	mux.HandleFunc("POST /api/v1/auth/kugou/vip/checkin", h.HandleKugouVIPCheckin)

	// 静态资源代理（二维码 / 封面 / 头像 / 音频）
	mux.HandleFunc("GET /api/v1/qr", h.HandleQRImage)
	mux.HandleFunc("GET /api/v1/image", h.HandleImage)
	mux.HandleFunc("GET /api/v1/audio", h.HandleAudio)
	mux.HandleFunc("GET /api/v1/download", h.HandleDownload)
	mux.HandleFunc("POST /api/v1/download", h.HandleDownload)

	// Meting 兼容层（/api.php 为别名）
	mux.HandleFunc("GET /meting", h.HandleMeting)
	mux.HandleFunc("GET /api.php", h.HandleMeting)

	// 原始路由透传：/api/netease/...
	mux.Handle("/api/", http.HandlerFunc(h.HandleRaw))

	// 前端挂载
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/studio/", http.StatusFound)
	})
	mux.HandleFunc("GET /console", h.HandleIndex)
	mux.HandleFunc("GET /console/{$}", h.HandleIndex)
	mux.HandleFunc("GET /studio", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/studio/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /studio/{$}", h.HandleStudio)
	mux.Handle("GET /studio/{asset...}", h.HandleStudioAsset())

	mux.HandleFunc("/", h.HandleNotFound)

	composed := middleware.Recover(deps.Log)(
		middleware.Log(deps.Log)(
			middleware.CORS(deps.Cfg)(
				middleware.Session(deps.Cfg, deps.Sessions)(mux),
			),
		),
	)
	return &Server{handler: composed}
}

// Handler returns the composed http.Handler.
func (s *Server) Handler() http.Handler { return s.handler }
