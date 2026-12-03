package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
)

// handleSearch 是前端唯一的搜索入口。
//
//   - netease：继续走 music.Provider（api-enhanced），保留 album/artist/playlist
//     四类搜索与登录态；
//   - 其它平台：走 catalog（Meting 四平台适配器），目前只有单曲。
//
// 这样前端只需一个 URL，平台差异由网关吸收。
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		query = strings.TrimSpace(r.URL.Query().Get("keywords"))
	}
	if query == "" {
		writeError(w, r, music.ErrBadRequest("缺少搜索关键词 q"))
		return
	}

	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	if kind == "" {
		kind = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	}
	if kind == "" {
		kind = music.KindSong
	}
	if !music.ValidKind(kind) {
		writeError(w, r, music.ErrBadRequest("不支持的搜索类型 %q", kind))
		return
	}

	limit, err := queryInt(r, "limit", 30, 1, 100)
	if err != nil {
		writeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 10000)
	if err != nil {
		writeError(w, r, err)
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

	if platform == catalog.Netease {
		s.searchNetease(w, r, query, kind, limit, offset)
		return
	}
	// QQ / 酷狗的 sidecar 都支持按类型搜（QQ: singer/album/playlist，酷狗: author/album/special）。
	if kind != music.KindSong {
		if s.searchTyped(w, r, platform, query, kind, limit, offset) {
			return
		}
		writeError(w, r, music.ErrNotSupported("%s 的 %s 搜索还没接（目前支持 song/album/artist/playlist 中已实现的类型）", platform, kind))
		return
	}
	if s.catalog == nil {
		writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeInternal, "曲库服务未初始化"))
		return
	}
	sess := sessionFrom(r.Context())
	opt := catalog.Options{Page: 1, Limit: limit}
	if sess != nil {
		opt.Cookie = sess.Cookie(string(platform))
		sessionID := sess.ID
		opt.OnCookie = func(values []string) {
			if merged := cookiesFromSetCookie(values); merged != "" {
				s.sessions.MergeCookie(sessionID, string(platform), merged)
			}
		}
	}
	result, err := s.catalog.Search(r.Context(), platform, query, opt)
	if err != nil {
		writeError(w, r, catalogError(err))
		return
	}
	tracks := make([]music.Track, 0, len(result.Items))
	for _, item := range result.Items {
		tracks = append(tracks, itemToTrack(item))
	}
	writeJSON(w, http.StatusOK, music.SearchResult{
		Provider:  string(platform),
		Query:     query,
		Kind:      kind,
		Total:     len(tracks),
		Limit:     limit,
		Offset:    offset,
		HasMore:   false,
		Tracks:    tracks,
		FetchedAt: time.Now(),
	})
}

// searchNetease 保留原有的四类搜索（走 api-enhanced，带登录态）。
func (s *Server) searchNetease(w http.ResponseWriter, r *http.Request, query, kind string, limit, offset int) {
	provider, err := s.reg.MustGet(string(catalog.Netease))
	if err != nil {
		writeError(w, r, err)
		return
	}
	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(catalog.Netease))
	}
	result, err := provider.Search(r.Context(), cookie, music.SearchRequest{
		Query: query, Kind: kind, Limit: limit, Offset: offset,
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// itemToTrack 把曲库层的 Item 转成前端使用的 Track。
func itemToTrack(item catalog.Item) music.Track {
	track := music.Track{
		Provider:   string(item.Source),
		ID:         item.ID,
		Title:      item.Name,
		Album:      music.AlbumRef{Name: item.Album, CoverURL: item.Pic},
		DurationMS: item.DurationMS,
		Playable:   true,
	}
	for _, name := range item.Artists {
		track.Artists = append(track.Artists, music.Artist{Name: name})
	}
	if len(track.Artists) == 0 {
		track.Artists = []music.Artist{{Name: "未知艺术家"}}
	}
	return track
}

// searchTyped 处理专辑 / 歌手 / 歌单三种类型的搜索。
//
// QQ 与酷狗的字段完全不同，但两边 sidecar 都能匿名搜，所以这里按平台分派；
// 返回 true 表示已经写过响应（成功或失败），调用方不要再兜底。
func (s *Server) searchTyped(w http.ResponseWriter, r *http.Request, platform catalog.Platform, query, kind string, limit, offset int) bool {
	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}
	result := music.SearchResult{
		Provider: string(platform), Query: query, Kind: kind,
		Limit: limit, Offset: offset, FetchedAt: time.Now(),
	}

	switch platform {
	case catalog.Tencent:
		if s.qq == nil || !s.qq.Enabled() {
			return false
		}
		var err error
		switch kind {
		case music.KindAlbum:
			result.Albums, result.Total, err = s.qq.SearchAlbums(r.Context(), query, cookie, limit, offset)
		case music.KindArtist:
			result.Artists, result.Total, err = s.qq.SearchArtists(r.Context(), query, cookie, limit, offset)
		case music.KindPlaylist:
			result.Playlists, result.Total, err = s.qq.SearchPlaylists(r.Context(), query, cookie, limit, offset)
		default:
			return false
		}
		if err != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "QQ 音乐搜索失败：%v", err).WithProvider("tencent"))
			return true
		}
	case catalog.Kugou:
		if s.kugou == nil || !s.kugou.Enabled() {
			return false
		}
		var err error
		switch kind {
		case music.KindAlbum:
			result.Albums, result.Total, err = s.kugou.SearchAlbums(r.Context(), query, cookie, limit, offset)
		case music.KindArtist:
			result.Artists, result.Total, err = s.kugou.SearchArtists(r.Context(), query, cookie, limit, offset)
		case music.KindPlaylist:
			result.Playlists, result.Total, err = s.kugou.SearchPlaylists(r.Context(), query, cookie, limit, offset)
		default:
			return false
		}
		if err != nil {
			writeError(w, r, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "酷狗搜索失败：%v", err).WithProvider("kugou"))
			return true
		}
	default:
		return false
	}

	result.HasMore = offset+limit < result.Total
	writeJSON(w, http.StatusOK, result)
	return true
}
