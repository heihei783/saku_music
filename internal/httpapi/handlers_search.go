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
	if kind != music.KindSong {
		writeError(w, r, music.ErrNotSupported("%s 的归一化搜索目前只支持单曲（type=song）", platform))
		return
	}
	if s.catalog == nil {
		writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeInternal, "曲库服务未初始化"))
		return
	}
	result, err := s.catalog.Search(r.Context(), platform, query, catalog.Options{Page: 1, Limit: limit})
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
	result, err := provider.Search(r.Context(), sess.Cookie(string(catalog.Netease)), music.SearchRequest{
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
