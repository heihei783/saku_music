package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
	"github.com/heihei783/saku_music/internal/infra/session"
)

// ensureAccount returns the signed-in account for a provider, using the cached
// session profile when available and probing upstream once otherwise.
func (h *Handler) ensureAccount(ctx context.Context, sess *session.Session, provider domain.Provider, providerID string) (*domain.Account, error) {
	cookie := sess.Cookie(providerID)
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 %s", providerID).WithProvider(providerID)
	}
	if cached := sess.Account(providerID); cached != nil && cached.UserID != "" {
		return cached, nil
	}
	account, err := provider.Account(ctx, cookie)
	if err != nil {
		return nil, err
	}
	if account != nil && account.UserID != "" {
		h.Sessions.SetAccount(sess.ID, providerID, account)
	}
	return account, nil
}

func (h *Handler) resolveUserID(ctx context.Context, sess *session.Session, platform domain.Platform) (string, error) {
	if sess == nil {
		return "", domain.ErrUnauthorized("尚未登录 %s", platform).WithProvider(string(platform))
	}
	if platform != domain.Netease || h.Reg == nil {
		return "", nil
	}
	provider, err := h.Reg.MustGet(string(platform))
	if err != nil {
		return "", err
	}
	acc, err := h.ensureAccount(ctx, sess, provider, string(platform))
	if err != nil {
		return "", err
	}
	return acc.UserID, nil
}

func (h *Handler) parsePlatform(w http.ResponseWriter, r *http.Request) (domain.Platform, bool) {
	platform, ok := resolvePlatformParam(r)
	if !ok {
		providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
		response.Error(w, r, domain.NewError(http.StatusNotFound, domain.CodeProviderNotFound, "未知的平台 %q", providerName))
		return "", false
	}
	return platform, true
}

// handleMeLiked serves GET /api/v1/me/liked?provider=&limit=&offset=
func (h *Handler) HandleMeLiked(w http.ResponseWriter, r *http.Request) {
	platform, ok := h.parsePlatform(w, r)
	if !ok {
		return
	}
	limit, err := response.QueryInt(r, "limit", 50, 1, 500)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	offset, err := response.QueryInt(r, "offset", 0, 0, 100000)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	sess := middleware.SessionFrom(r.Context())
	userID, err := h.resolveUserID(r.Context(), sess, platform)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	page, err := h.Music.LikedTracks(r.Context(), platform, sess.Cookie(string(platform)), userID, limit, offset)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, page)
}

// handleMePlaylists serves GET /api/v1/me/playlists?provider=
func (h *Handler) HandleMePlaylists(w http.ResponseWriter, r *http.Request) {
	platform, ok := h.parsePlatform(w, r)
	if !ok {
		return
	}
	sess := middleware.SessionFrom(r.Context())
	userID, err := h.resolveUserID(r.Context(), sess, platform)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	playlists, err := h.Music.UserPlaylists(r.Context(), platform, sess.Cookie(string(platform)), userID)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"provider":  string(platform),
		"userId":    userID,
		"playlists": playlists,
	})
}

// handlePlaylist serves GET /api/v1/playlists/{id}?provider=&limit=&offset=
func (h *Handler) HandlePlaylist(w http.ResponseWriter, r *http.Request) {
	platform, ok := h.parsePlatform(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少歌单 id"))
		return
	}
	limit, err := response.QueryInt(r, "limit", 100, 1, 1000)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	offset, err := response.QueryInt(r, "offset", 0, 0, 100000)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	detail, err := h.Music.PlaylistTracks(r.Context(), platform, cookie, id, limit, offset)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, detail)
}

// handleLike serves POST /api/v1/me/like?provider=netease|tencent|kugou
func (h *Handler) HandleLike(w http.ResponseWriter, r *http.Request) {
	platform, ok := h.parsePlatform(w, r)
	if !ok {
		return
	}
	var req struct {
		ID    string `json:"id"`
		Liked *bool  `json:"liked"`
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, r, domain.ErrBadRequest("请求体 JSON 无效"))
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少曲目 id"))
		return
	}
	liked := true
	if req.Liked != nil {
		liked = *req.Liked
	}
	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	if err := h.Music.LikeTrack(r.Context(), platform, cookie, req.ID, req.Title, liked); err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"provider": string(platform),
		"id":       req.ID,
		"liked":    liked,
	})
}

// handleAlbum serves GET /api/v1/albums/{id}?provider=...
func (h *Handler) HandleAlbum(w http.ResponseWriter, r *http.Request) {
	h.HandleCatalogCollection(w, r, "album")
}

// handleArtist serves GET /api/v1/artists/{id}?provider=...
func (h *Handler) HandleArtist(w http.ResponseWriter, r *http.Request) {
	h.HandleCatalogCollection(w, r, "artist")
}

func (h *Handler) HandleCatalogCollection(w http.ResponseWriter, r *http.Request, label string) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少 %s id", label))
		return
	}
	platform, ok := h.parsePlatform(w, r)
	if !ok {
		return
	}
	limit, err := response.QueryInt(r, "limit", 100, 1, 500)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	offset, err := response.QueryInt(r, "offset", 0, 0, 10000)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	var page *domain.TrackPage
	if label == "album" {
		page, err = h.Music.AlbumTracks(r.Context(), platform, cookie, id, limit, offset)
	} else {
		page, err = h.Music.ArtistTracks(r.Context(), platform, cookie, id, limit, offset)
	}
	if err != nil {
		var catErr *domain.CatalogError
		if errors.As(err, &catErr) {
			response.Error(w, r, response.CatalogError(err))
			return
		}
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, page)
}

// handleKugouVIPCheckin serves POST /api/v1/auth/kugou/vip/checkin
func (h *Handler) HandleKugouVIPCheckin(w http.ResponseWriter, r *http.Request) {
	sess := middleware.SessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(domain.Kugou))
	}
	res, err := h.Music.CheckinVIP(r.Context(), domain.Kugou, cookie)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, res)
}
