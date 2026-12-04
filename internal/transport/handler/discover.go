package handler

import (
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
)

// handleDiscover serves GET /api/v1/discover?provider=netease|tencent|kugou
func (h *Handler) HandleDiscover(w http.ResponseWriter, r *http.Request) {
	platform, ok := resolvePlatformParam(r)
	if !ok {
		providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeProviderNotFound, "未知的平台 %q", providerName))
		return
	}

	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}

	res, err := h.Music.Discover(r.Context(), platform, cookie)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, res)
}
