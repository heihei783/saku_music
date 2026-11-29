package httpapi

import (
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
)

// providerView 是 /api/v1/providers 的单项。
//
// 它同时回答前端的三个问题：
//   - 这个平台现在能不能用（registered / healthy / note）
//   - 它能查什么（types）和能怎么登录（auth）
//   - 当前会话在这个平台是不是已登录（loggedIn）
type providerView struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Homepage     string            `json:"homepage,omitempty"`
	Upstream     string            `json:"upstream,omitempty"`
	Registered   bool              `json:"registered"`
	Healthy      bool              `json:"healthy"`
	Note         string            `json:"note,omitempty"`
	Types        []string          `json:"types"`
	Auth         auth.Capabilities `json:"auth"`
	LoggedIn     bool              `json:"loggedIn"`
	Capabilities []string          `json:"capabilities"`
	RawRoutes    int               `json:"rawRoutes,omitempty"`
}

// providerNames 是展示名（与前端 IDENTITY 表对齐，未知平台回退成 id）。
var providerNames = map[catalog.Platform]string{
	catalog.Netease: "网易云音乐",
	catalog.Tencent: "QQ 音乐",
	catalog.Kugou:   "酷狗音乐",
	catalog.Kuwo:    "酷我音乐",
}

// handleProviders 汇总曲库层（catalog）与账号层（auth），
// 前端据此渲染平台列表、能力标签与登录态。
func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())

	// 以曲库层的注册表为主：没装适配器的平台不该出现在"可用"列表里。
	registered := map[catalog.Platform]catalog.Capabilities{}
	if s.catalog != nil {
		for _, platform := range s.catalog.Platforms() {
			if caps, err := s.catalog.Capabilities(platform); err == nil {
				registered[platform] = caps
			}
		}
	}

	views := make([]providerView, 0, len(catalog.Platforms()))
	for _, platform := range catalog.Platforms() {
		view := providerView{
			ID:         string(platform),
			Name:       providerNames[platform],
			Registered: false,
			Types:      []string{},
		}

		if caps, ok := registered[platform]; ok {
			view.Registered = true
			view.Healthy = true
			for _, kind := range []catalog.Kind{
				catalog.KindSearch, catalog.KindSong, catalog.KindAlbum, catalog.KindArtist,
				catalog.KindPlaylist, catalog.KindURL, catalog.KindLyric, catalog.KindPic,
			} {
				if caps.Supports(kind) {
					view.Types = append(view.Types, string(kind))
				}
			}
		}

		if s.auth != nil {
			if provider, err := s.auth.Get(platform); err == nil {
				view.Auth = provider.Capabilities()
				view.Healthy = view.Registered
			} else if view.Registered {
				view.Note = "账号层未接入"
			}
		}

		// 账号域的额外信息（网易云：api-enhanced 的版本、459 条原始路由）。
		if provider, err := s.reg.MustGet(string(platform)); err == nil {
			info := provider.Info()
			view.Homepage = info.Homepage
			view.Upstream = info.Upstream
			view.Capabilities = info.Capabilities
			if view.Capabilities == nil {
				view.Capabilities = []string{}
			}
			if lister, ok := provider.(music.RouteLister); ok {
				view.RawRoutes = len(lister.Routes())
			}
			if ok, msg := s.healthOf(r.Context(), provider); !ok {
				view.Healthy = false
				view.Note = strings.TrimSpace(msg)
			}
		}

		view.LoggedIn = strings.TrimSpace(sess.Cookie(string(platform))) != ""
		views = append(views, view)
	}

	writeJSON(w, http.StatusOK, map[string]any{"providers": views})
}
