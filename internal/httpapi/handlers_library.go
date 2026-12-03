package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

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

// qqLibrary 判断这次请求是否该走 QQ sidecar 的个人库。
func (s *Server) qqLibrary(r *http.Request) bool {
	if s.qq == nil || !s.qq.Enabled() {
		return false
	}
	return strings.TrimSpace(r.URL.Query().Get("provider")) == "tencent"
}

// kugouLibrary 判断这次请求是否该走酷狗 sidecar 的个人库。
func (s *Server) kugouLibrary(r *http.Request) bool {
	if s.kugou == nil || !s.kugou.Enabled() {
		return false
	}
	return strings.TrimSpace(r.URL.Query().Get("provider")) == "kugou"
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
	// QQ 的"我喜欢"在 sidecar 里：公开接口匿名一律 401，只能带登录 cookie 读。
	if s.qqLibrary(r) {
		limit, qerr := queryInt(r, "limit", 50, 1, 500)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		offset, qerr := queryInt(r, "offset", 0, 0, 100000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		cookie := sessionFrom(r.Context()).Cookie("tencent")
		if strings.TrimSpace(cookie) == "" {
			writeError(w, r, music.ErrUnauthorized("尚未登录 tencent").WithProvider("tencent"))
			return
		}
		page, qerr := s.qq.LikedSongs(r.Context(), cookie, limit, offset)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取 QQ 音乐「我喜欢」失败：%v", qerr).WithProvider("tencent"))
			return
		}
		writeJSON(w, http.StatusOK, page)
		return
	}
	// 酷狗没有独立的"我喜欢"接口：它是用户歌单里的内置歌单，先定位再读曲目。
	if s.kugouLibrary(r) {
		cookie := sessionFrom(r.Context()).Cookie("kugou")
		if strings.TrimSpace(cookie) == "" {
			writeError(w, r, music.ErrUnauthorized("尚未登录 kugou").WithProvider("kugou"))
			return
		}
		limit, qerr := queryInt(r, "limit", 100, 1, 500)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		offset, qerr := queryInt(r, "offset", 0, 0, 100000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		page, qerr := s.kugou.LikedTracks(r.Context(), cookie, offset/limit+1, limit)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取酷狗「我喜欢」失败：%v", qerr).WithProvider("kugou"))
			return
		}
		writeJSON(w, http.StatusOK, page)
		return
	}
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
	if s.qqLibrary(r) {
		cookie := sessionFrom(r.Context()).Cookie("tencent")
		if strings.TrimSpace(cookie) == "" {
			writeError(w, r, music.ErrUnauthorized("尚未登录 tencent").WithProvider("tencent"))
			return
		}
		playlists, qerr := s.qq.Playlists(r.Context(), cookie)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取 QQ 音乐歌单失败：%v", qerr).WithProvider("tencent"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": "tencent", "userId": "", "playlists": playlists,
		})
		return
	}
	if s.kugouLibrary(r) {
		cookie := sessionFrom(r.Context()).Cookie("kugou")
		if strings.TrimSpace(cookie) == "" {
			writeError(w, r, music.ErrUnauthorized("尚未登录 kugou").WithProvider("kugou"))
			return
		}
		playlists, qerr := s.kugou.UserPlaylists(r.Context(), cookie)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取酷狗歌单失败：%v", qerr).WithProvider("kugou"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": "kugou", "userId": "", "playlists": playlists,
		})
		return
	}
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
	if s.qqLibrary(r) {
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" {
			writeError(w, r, music.ErrBadRequest("缺少歌单 id"))
			return
		}
		limit, qerr := queryInt(r, "limit", 100, 1, 1000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		offset, qerr := queryInt(r, "offset", 0, 0, 100000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		cookie := sessionFrom(r.Context()).Cookie("tencent")
		if topID, ok := strings.CutPrefix(id, "toplist:"); ok {
			detail, qerr := s.qq.ToplistSongs(r.Context(), topID, limit, offset)
			if qerr != nil {
				writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取 QQ 音乐排行榜失败：%v", qerr).WithProvider("tencent"))
				return
			}
			writeJSON(w, http.StatusOK, detail)
			return
		}
		// 先按"自己的歌单"读（/user/playlist-detail），为空或失败再退回公开歌单读取
		// （搜索出来的或收藏的歌单不是自建的，只有公开接口能读）。
		if strings.TrimSpace(cookie) != "" {
			detail, qerr := s.qq.PlaylistTracks(r.Context(), cookie, id, limit, offset)
			if qerr == nil && len(detail.Tracks) > 0 {
				writeJSON(w, http.StatusOK, detail)
				return
			}
		}
		if s.catalog != nil {
			result, cerr := s.catalog.Fetch(r.Context(), catalog.Tencent, catalog.KindPlaylist, id,
				catalog.Options{Page: offset/limit + 1, Limit: limit})
			if cerr == nil && len(result.Items) > 0 {
				items := result.Items
				total := len(items)
				if offset < len(items) {
					items = items[offset:]
				} else {
					items = nil
				}
				if len(items) > limit {
					items = items[:limit]
				}
				tracks := make([]music.Track, 0, len(items))
				for _, item := range items {
					tracks = append(tracks, itemToTrack(item))
				}
				writeJSON(w, http.StatusOK, music.PlaylistDetail{
					Provider: "tencent", Playlist: music.PlaylistRef{ID: id},
					Tracks: tracks, Total: total, Limit: limit, Offset: offset,
					HasMore: offset+len(tracks) < total,
				})
				return
			}
		}
		detail, qerr := s.qq.PlaylistTracks(r.Context(), cookie, id, limit, offset)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取 QQ 音乐歌单失败：%v", qerr).WithProvider("tencent"))
			return
		}
		writeJSON(w, http.StatusOK, detail)
		return
	}
	if s.kugouLibrary(r) {
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" {
			writeError(w, r, music.ErrBadRequest("缺少歌单 id"))
			return
		}
		limit, qerr := queryInt(r, "limit", 100, 1, 1000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		offset, qerr := queryInt(r, "offset", 0, 0, 100000)
		if qerr != nil {
			writeError(w, r, qerr)
			return
		}
		cookie := sessionFrom(r.Context()).Cookie("kugou")
		if rankID, ok := strings.CutPrefix(id, "rank:"); ok {
			detail, qerr := s.kugou.RankSongs(r.Context(), rankID, offset/limit+1, limit)
			if qerr != nil {
				writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取酷狗排行榜失败：%v", qerr).WithProvider("kugou"))
				return
			}
			writeJSON(w, http.StatusOK, detail)
			return
		}
		page, qerr := s.kugou.PlaylistTracks(r.Context(), cookie, id, offset/limit+1, limit)
		if qerr != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "读取酷狗歌单失败：%v", qerr).WithProvider("kugou"))
			return
		}
		writeJSON(w, http.StatusOK, music.PlaylistDetail{
			Provider: "kugou",
			Playlist: music.PlaylistRef{ID: id},
			Tracks:   page.Tracks,
			Total:    page.Total,
			Limit:    page.Limit,
			Offset:   page.Offset,
			HasMore:  page.HasMore,
		})
		return
	}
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

// handleLike serves POST /api/v1/me/like?provider=netease|tencent|kugou
// Body: {"id": "<trackId>", "liked": true|false, "title": "..."}
func (s *Server) handleLike(w http.ResponseWriter, r *http.Request) {
	providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerName == "" {
		providerName = string(catalog.Netease)
	}
	platform, ok := catalog.ParsePlatform(providerName)
	if !ok {
		writeError(w, r, music.NewError(http.StatusNotFound, music.CodeProviderNotFound, "未知的平台 %q", providerName))
		return
	}
	var req struct {
		ID    string `json:"id"`
		Liked *bool  `json:"liked"`
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, music.ErrBadRequest("请求体 JSON 无效"))
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if req.ID == "" {
		writeError(w, r, music.ErrBadRequest("缺少曲目 id"))
		return
	}
	liked := true
	if req.Liked != nil {
		liked = *req.Liked
	}
	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	if strings.TrimSpace(cookie) == "" {
		writeError(w, r, music.ErrUnauthorized("尚未登录 %s", platform).WithProvider(string(platform)))
		return
	}

	var err error
	switch platform {
	case catalog.Netease:
		provider, regErr := s.reg.MustGet(string(catalog.Netease))
		if regErr != nil {
			writeError(w, r, regErr)
			return
		}
		lp, ok := provider.(music.LikeProvider)
		if !ok {
			writeError(w, r, music.ErrNotSupported("netease 暂不支持收藏操作"))
			return
		}
		err = lp.LikeTrack(r.Context(), cookie, req.ID, liked)
	case catalog.Tencent:
		if s.qq == nil || !s.qq.Enabled() {
			writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeUpstreamError, "QQ 音乐服务未启动").WithProvider("tencent"))
			return
		}
		err = s.qq.LikeSong(r.Context(), cookie, req.ID, liked)
	case catalog.Kugou:
		if s.kugou == nil || !s.kugou.Enabled() {
			writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeUpstreamError, "酷狗音乐服务未启动").WithProvider("kugou"))
			return
		}
		err = s.kugou.LikeSong(r.Context(), cookie, req.ID, req.Title, liked)
	default:
		writeError(w, r, music.ErrNotSupported("%s 暂不支持收藏操作", platform))
		return
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"provider": string(platform),
		"id":       req.ID,
		"liked":    liked,
	})
}

// handleAlbum serves GET /api/v1/albums/{id}?provider=...
func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	s.handleCatalogCollection(w, r, catalog.KindAlbum, "album")
}

// handleArtist serves GET /api/v1/artists/{id}?provider=...
func (s *Server) handleArtist(w http.ResponseWriter, r *http.Request) {
	s.handleCatalogCollection(w, r, catalog.KindArtist, "artist")
}

func (s *Server) handleCatalogCollection(w http.ResponseWriter, r *http.Request, kind catalog.Kind, label string) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, r, music.ErrBadRequest("缺少 %s id", label))
		return
	}
	providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerName == "" {
		providerName = string(catalog.Netease)
	}
	platform, ok := catalog.ParsePlatform(providerName)
	if !ok {
		writeError(w, r, music.NewError(http.StatusNotFound, music.CodeProviderNotFound, "未知的平台 %q", providerName))
		return
	}
	if s.catalog == nil {
		writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeInternal, "曲库服务未初始化"))
		return
	}
	limit, err := queryInt(r, "limit", 100, 1, 500)
	if err != nil {
		writeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 10000)
	if err != nil {
		writeError(w, r, err)
		return
	}
	sess := sessionFrom(r.Context())
	opt := catalog.Options{Page: offset/limit + 1, Limit: limit}
	if sess != nil {
		opt.Cookie = sess.Cookie(string(platform))
	}
	result, err := s.catalog.Fetch(r.Context(), platform, kind, id, opt)
	if err != nil {
		writeError(w, r, catalogError(err))
		return
	}
	tracks := make([]music.Track, 0, len(result.Items))
	for _, item := range result.Items {
		tracks = append(tracks, itemToTrack(item))
	}
	writeJSON(w, http.StatusOK, music.TrackPage{
		Provider:  string(platform),
		Kind:      label,
		Playlist:  id,
		Total:     len(tracks),
		Limit:     limit,
		Offset:    offset,
		HasMore:   false,
		Tracks:    tracks,
		FetchedAt: time.Now(),
	})
}

// handleKugouVIPCheckin serves POST /api/v1/auth/kugou/vip/checkin
func (s *Server) handleKugouVIPCheckin(w http.ResponseWriter, r *http.Request) {
	if s.kugou == nil || !s.kugou.Enabled() {
		writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeUpstreamError, "酷狗音乐服务未启动").WithProvider("kugou"))
		return
	}
	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie("kugou")
	}
	if strings.TrimSpace(cookie) == "" {
		writeError(w, r, music.ErrUnauthorized("尚未登录 kugou").WithProvider("kugou"))
		return
	}
	res, err := s.kugou.CheckinVIP(r.Context(), cookie)
	if err != nil {
		writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "酷狗 VIP 签到失败：%v", err).WithProvider("kugou"))
		return
	}
	writeJSON(w, http.StatusOK, res)
}
