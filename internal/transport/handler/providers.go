package handler

import (
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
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
	Auth         domain.AuthCapabilities `json:"auth"`
	LoggedIn     bool              `json:"loggedIn"`
	Capabilities []string          `json:"capabilities"`
	RawRoutes    int               `json:"rawRoutes,omitempty"`
}

// providerNames 是展示名（与前端 IDENTITY 表对齐，未知平台回退成 id）。
var providerNames = map[domain.Platform]string{
	domain.Netease: "网易云音乐",
	domain.Tencent: "QQ 音乐",
	domain.Kugou:   "酷狗音乐",
}

// handleProviders 汇总曲库层（catalog）与账号层（auth），
// 前端据此渲染平台列表、能力标签与登录态。
func (h *Handler) HandleProviders(w http.ResponseWriter, r *http.Request) {
	sess := middleware.SessionFrom(r.Context())

	// 以曲库层的注册表为主：没装适配器的平台不该出现在"可用"列表里。
	registered := map[domain.Platform]domain.CatalogCapabilities{}
	if h.Catalog != nil {
		for _, platform := range h.Auth.Platforms() {
			if caps, err := h.Catalog.Capabilities(platform); err == nil {
				registered[platform] = caps
			}
		}
	}

	views := make([]providerView, 0, len(domain.Platforms()))
	for _, platform := range domain.Platforms() {
		view := providerView{
			ID:         string(platform),
			Name:       providerNames[platform],
			Registered: false,
			Types:      []string{},
		}

		if caps, ok := registered[platform]; ok {
			view.Registered = true
			view.Healthy = true
			for _, kind := range []domain.CatalogKind{
				domain.CatalogSearch, domain.CatalogSong, domain.CatalogAlbum, domain.CatalogArtist,
				domain.CatalogPlaylist, domain.CatalogURL, domain.CatalogLyric, domain.CatalogPic,
			} {
				if caps.Supports(kind) {
					view.Types = append(view.Types, string(kind))
				}
			}
		}

		if h.Auth != nil {
			if provider, err := h.Auth.Get(platform); err == nil {
				view.Auth = provider.Capabilities()
				view.Healthy = view.Registered
			} else if view.Registered {
				view.Note = "账号层未接入"
			}
		}

		// 账号域的额外信息（网易云：api-enhanced 的版本、459 条原始路由）。
		if provider, err := h.Reg.MustGet(string(platform)); err == nil {
			info := provider.Info()
			view.Homepage = info.Homepage
			view.Upstream = info.Upstream
			view.Capabilities = info.Capabilities
			if view.Capabilities == nil {
				view.Capabilities = []string{}
			}
			if lister, ok := provider.(domain.RouteLister); ok {
				view.RawRoutes = len(lister.Routes())
			}
			if ok, msg := h.healthOf(r.Context(), provider); !ok {
				view.Healthy = false
				view.Note = strings.TrimSpace(msg)
			}
		}

		if sess != nil {
			view.LoggedIn = strings.TrimSpace(sess.Cookie(string(platform))) != ""
		}
		views = append(views, view)
	}

	response.JSON(w, http.StatusOK, map[string]any{"providers": views})
}
