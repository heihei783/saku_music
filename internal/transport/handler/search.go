package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
)

// handleSearch 是前端唯一的搜索入口，统一委托给 service.Service。
func (h *Handler) HandleSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		query = strings.TrimSpace(r.URL.Query().Get("keywords"))
	}
	if query == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少搜索关键词 q"))
		return
	}

	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	if kind == "" {
		kind = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	}
	if kind == "" {
		kind = domain.KindSong
	}
	if !domain.ValidKind(kind) {
		response.Error(w, r, domain.ErrBadRequest("不支持的搜索类型 %q", kind))
		return
	}

	limit, err := response.QueryInt(r, "limit", 30, 1, 100)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	offset, err := response.QueryInt(r, "offset", 0, 0, 10000)
	if err != nil {
		response.Error(w, r, err)
		return
	}

	platform, ok := resolvePlatformParam(r)
	if !ok {
		providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeProviderNotFound, "未知的平台 %q", providerName))
		return
	}

	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	var onCookie func([]string)
	if sess != nil {
		cookie = sess.Cookie(string(platform))
		sessionID := sess.ID
		onCookie = func(values []string) {
			if merged := cookiesFromSetCookie(values); merged != "" {
				h.Sessions.MergeCookie(sessionID, string(platform), merged)
			}
		}
	}

	res, err := h.Music.Search(r.Context(), platform, cookie, query, kind, limit, offset, onCookie)
	if err != nil {
		var catErr *domain.CatalogError
		if errors.As(err, &catErr) {
			response.Error(w, r, response.CatalogError(err))
			return
		}
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, res)
}

func resolvePlatformParam(r *http.Request) (domain.Platform, bool) {
	providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerName == "" {
		providerName = string(domain.Netease)
	}
	return domain.ParsePlatform(providerName)
}
