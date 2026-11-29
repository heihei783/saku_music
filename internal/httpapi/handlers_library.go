package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/session"
)

// ensureAccount returns the signed-in account for a provider, using the cached
// session profile when available (login stores it) and probing upstream once
// otherwise. The result is cached back into the session.
func (s *Server) ensureAccount(ctx context.Context, sess *session.Session, provider music.Provider, providerID string) (*music.Account, error) {
	cookie := sess.Cookie(providerID)
	if strings.TrimSpace(cookie) == "" {
		return nil, music.ErrUnauthorized("尚未登录 %s", providerID).WithProvider(providerID)
	}
	if cached := sess.Account(providerID); cached != nil && cached.UserID != "" {
		return cached, nil
	}
	account, err := provider.Account(ctx, cookie)
	if err != nil {
		return nil, err
	}
	if account != nil && account.UserID != "" {
		s.sessions.SetAccount(sess.ID, providerID, account)
	}
	return account, nil
}

// libraryProvider 只接受"有个人库能力"的平台。
//
// netease 走 api-enhanced；其它三家目前还没有个人库适配器，这里返回 501
// 而不是 404，前端可以据此显示"未接入"而不是报错。
func (s *Server) libraryProvider(r *http.Request) (music.LibraryProvider, string, error) {
	id := strings.TrimSpace(r.URL.Query().Get("provider"))
	if id != "" {
		if _, regErr := s.reg.MustGet(id); regErr != nil {
			if _, known := catalog.ParsePlatform(id); known {
				return nil, id, music.ErrNotSupported("%s 的个人音乐库尚未接入（当前仅网易云）", id)
			}
		}
	}
	provider, providerID, err := s.providerOrSingle(r)
	if err != nil {
		return nil, providerID, err
	}
	lib, ok := provider.(music.LibraryProvider)
	if !ok {
		return nil, providerID, music.ErrNotSupported("%s 不支持读取个人音乐库", providerID)
	}
	return lib, providerID, nil
}

// handleMeLiked serves GET /api/v1/me/liked?limit=&offset=
// 我喜欢的音乐：id 列表分页后批量取详情。
func (s *Server) handleMeLiked(w http.ResponseWriter, r *http.Request) {
	lib, providerID, err := s.libraryProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	limit, err := queryInt(r, "limit", 50, 1, 500)
	if err != nil {
		writeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 100000)
	if err != nil {
		writeError(w, r, err)
		return
	}

	sess := sessionFrom(r.Context())
	provider, _ := s.reg.MustGet(providerID)
	account, err := s.ensureAccount(r.Context(), sess, provider, providerID)
	if err != nil {
		writeError(w, r, err)
		return
	}

	page, err := lib.LikedTracks(r.Context(), sess.Cookie(providerID), account.UserID, limit, offset)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleMePlaylists serves GET /api/v1/me/playlists
// 我创建 + 我收藏的歌单（含"我喜欢的音乐"这个 system playlist）。
func (s *Server) handleMePlaylists(w http.ResponseWriter, r *http.Request) {
	lib, providerID, err := s.libraryProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}

	sess := sessionFrom(r.Context())
	provider, _ := s.reg.MustGet(providerID)
	account, err := s.ensureAccount(r.Context(), sess, provider, providerID)
	if err != nil {
		writeError(w, r, err)
		return
	}

	playlists, err := lib.UserPlaylists(r.Context(), sess.Cookie(providerID), account.UserID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":  providerID,
		"userId":    account.UserID,
		"playlists": playlists,
	})
}

// handlePlaylist serves GET /api/v1/playlists/{id}?limit=&offset=
func (s *Server) handlePlaylist(w http.ResponseWriter, r *http.Request) {
	lib, providerID, err := s.libraryProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, r, music.ErrBadRequest("缺少歌单 id"))
		return
	}
	limit, err := queryInt(r, "limit", 100, 1, 1000)
	if err != nil {
		writeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 100000)
	if err != nil {
		writeError(w, r, err)
		return
	}

	sess := sessionFrom(r.Context())
	detail, err := lib.PlaylistTracks(r.Context(), sess.Cookie(providerID), id, limit, offset)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
