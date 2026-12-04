package handler

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
)

// handleRaw serves the escape hatch: /api/<provider>/<upstream route>.
//
//	GET  /api/netease/lyric?id=347230
//	GET  /api/netease/song/url/v1?id=347230&level=exhigh
//	GET  /api/netease/playlist/detail?id=24381616
//	GET  /api/netease/_routes            → the full upstream route table
//
// The gateway injects the session's provider cookie, so the client never has to
// know what a MUSIC_U is, and captures rotated cookies back into the session.
func (h *Handler) HandleRaw(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/")
	providerID, route, found := strings.Cut(rest, "/")
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		response.Error(w, r, domain.ErrBadRequest("URL 形如 /api/<provider>/<route>"))
		return
	}

	// /api/v1/* 是归一化面，未命中的路由应该 404，而不是被当作 provider "v1"。
	if providerID == "v1" {
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeNotFound, "没有这个接口：%s %s", r.Method, r.URL.Path))
		return
	}

	provider, err := h.Reg.MustGet(providerID)
	if err != nil {
		response.Error(w, r, err)
		return
	}

	route = strings.Trim(route, "/")
	if route == "_routes" {
		lister, ok := provider.(domain.RouteLister)
		if !ok {
			response.Error(w, r, domain.ErrNotSupported("%s 没有公开路由表", providerID))
			return
		}
		routes := lister.Routes()
		response.JSON(w, http.StatusOK, map[string]any{
			"provider": providerID,
			"count":    len(routes),
			"routes":   routes,
		})
		return
	}
	if route == "" || !found {
		response.Error(w, r, domain.ErrBadRequest("缺少上游路由，例如 /api/%s/search?keywords=xxx", providerID))
		return
	}

	sess := middleware.SessionFrom(r.Context())
	cookie := sess.Cookie(providerID)

	query := r.URL.Query()
	// The upstream would accept ?cookie=…; the session owns that value.
	query.Del("cookie")

	body, err := readBody(r, h.Cfg.MaxRawBody)
	if err != nil {
		response.Error(w, r, err)
		return
	}

	resp, err := provider.Raw(r.Context(), cookie, domain.RawRequest{
		Method:      r.Method,
		Route:       route,
		Query:       query,
		Body:        body,
		ContentType: r.Header.Get("Content-Type"),
	})
	if err != nil {
		response.Error(w, r, err)
		return
	}
	if resp.Cookie != "" && resp.Cookie != cookie {
		h.Sessions.SetCookie(sess.ID, providerID, resp.Cookie)
	}

	contentType := resp.ContentType
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

// readBody reads a bounded request body. Empty bodies stay nil.
func readBody(r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 16 << 20
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, domain.ErrBadRequest("请求体读取不完整")
		}
		return nil, domain.WrapError(http.StatusBadRequest, domain.CodeBadRequest, err, "读取请求体失败")
	}
	if int64(len(buf)) > limit {
		return nil, domain.NewError(http.StatusRequestEntityTooLarge, domain.CodeBadRequest,
			"请求体超过 %d 字节上限", limit)
	}
	return buf, nil
}
