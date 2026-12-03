package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
)

// handleDiscover serves GET /api/v1/discover?provider=netease|tencent|kugou
// 汇总每日推荐（已登录时）、推荐歌单与排行榜。
func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	providerName := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerName == "" {
		providerName = string(catalog.Netease)
	}
	platform, ok := catalog.ParsePlatform(providerName)
	if !ok {
		writeError(w, r, music.NewError(http.StatusNotFound, music.CodeProviderNotFound, "未知的平台 %q", providerName))
		return
	}

	sess := sessionFrom(r.Context())
	cookie := ""
	if sess != nil {
		cookie = sess.Cookie(string(platform))
	}

	var (
		daily     []music.Track
		playlists []music.PlaylistRef
		toplists  []music.PlaylistRef
		err       error
	)

	switch platform {
	case catalog.Netease:
		provider, regErr := s.reg.MustGet(string(catalog.Netease))
		if regErr != nil {
			writeError(w, r, regErr)
			return
		}
		disc, ok := provider.(music.DiscoverProvider)
		if !ok {
			writeError(w, r, music.ErrNotSupported("netease 暂不支持发现页"))
			return
		}
		daily, playlists, toplists, err = disc.Discover(r.Context(), cookie)
	case catalog.Tencent:
		if s.qq == nil || !s.qq.Enabled() {
			writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeUpstreamError, "QQ 音乐服务未启动").WithProvider("tencent"))
			return
		}
		daily, playlists, toplists, err = s.qq.Discover(r.Context(), cookie)
	case catalog.Kugou:
		if s.kugou == nil || !s.kugou.Enabled() {
			writeError(w, r, music.NewError(http.StatusServiceUnavailable, music.CodeUpstreamError, "酷狗音乐服务未启动").WithProvider("kugou"))
			return
		}
		daily, playlists, toplists, err = s.kugou.Discover(r.Context(), cookie)
	default:
		writeError(w, r, music.ErrNotSupported("%s 暂不支持发现页", platform))
		return
	}

	if err != nil {
		writeError(w, r, err)
		return
	}
	if daily == nil {
		daily = []music.Track{}
	}
	if playlists == nil {
		playlists = []music.PlaylistRef{}
	}
	if toplists == nil {
		toplists = []music.PlaylistRef{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"provider":    string(platform),
		"dailyTracks": daily,
		"playlists":   playlists,
		"toplists":    toplists,
		"fetchedAt":   time.Now(),
	})
}
