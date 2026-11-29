package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/music"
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
func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/")
	providerID, route, found := strings.Cut(rest, "/")
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		writeError(w, r, music.ErrBadRequest("URL 形如 /api/<provider>/<route>"))
		return
	}

	// /api/v1/* 是归一化面，未命中的路由应该 404，而不是被当作 provider "v1"。
	if providerID == "v1" {
		writeError(w, r, music.NewError(http.StatusNotFound, music.CodeNotFound, "没有这个接口：%s %s", r.Method, r.URL.Path))
		return
	}

	provider, err := s.reg.MustGet(providerID)
	if err != nil {
		writeError(w, r, err)
		return
	}

	route = strings.Trim(route, "/")
	if route == "_routes" {
		lister, ok := provider.(music.RouteLister)
		if !ok {
			writeError(w, r, music.ErrNotSupported("%s 没有公开路由表", providerID))
			return
		}
		routes := lister.Routes()
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": providerID,
			"count":    len(routes),
			"routes":   routes,
		})
		return
	}
	if route == "" || !found {
		writeError(w, r, music.ErrBadRequest("缺少上游路由，例如 /api/%s/search?keywords=xxx", providerID))
		return
	}

	sess := sessionFrom(r.Context())
	cookie := sess.Cookie(providerID)

	query := r.URL.Query()
	// The upstream would accept ?cookie=…; the session owns that value.
	query.Del("cookie")

	body, err := readBody(r, s.cfg.MaxRawBody)
	if err != nil {
		writeError(w, r, err)
		return
	}

	resp, err := provider.Raw(r.Context(), cookie, music.RawRequest{
		Method:      r.Method,
		Route:       route,
		Query:       query,
		Body:        body,
		ContentType: r.Header.Get("Content-Type"),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if resp.Cookie != "" && resp.Cookie != cookie {
		s.sessions.SetCookie(sess.ID, providerID, resp.Cookie)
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
			return nil, music.ErrBadRequest("请求体读取不完整")
		}
		return nil, music.WrapError(http.StatusBadRequest, music.CodeBadRequest, err, "读取请求体失败")
	}
	if int64(len(buf)) > limit {
		return nil, music.NewError(http.StatusRequestEntityTooLarge, music.CodeBadRequest,
			"请求体超过 %d 字节上限", limit)
	}
	return buf, nil
}
