// Package tencent 实现 QQ 音乐（Meting 的 tencent 适配）。
package qq

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

var _ domain.CatalogAdapter = (*Adapter)(nil)

// Adapter 是 QQ 音乐平台实现。
type Adapter struct {
	client *http.Client
	// qq 是 QQ 音乐 sidecar 客户端；非 nil 且可用时播放地址优先走它（带登录态）。
	qq *Client
}

// NewAdapter 构造适配器。
func NewAdapter(client *http.Client, qq *Client) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	return &Adapter{client: client, qq: qq}
}

// Platform 实现 domain.CatalogAdapter。
func (a *Adapter) Platform() domain.Platform { return domain.Tencent }

// Capabilities 全量支持（播放地址需要账号）。
func (a *Adapter) Capabilities() domain.CatalogCapabilities {
	return domain.CatalogCapabilities{
		domain.CatalogSearch: true, domain.CatalogSong: true, domain.CatalogAlbum: true,
		domain.CatalogArtist: true, domain.CatalogPlaylist: true, domain.CatalogURL: true,
		domain.CatalogLyric: true, domain.CatalogPic: true,
	}
}

func (a *Adapter) headers() map[string]string {
	return map[string]string{
		"Referer": "http://y.qq.com",
		"Cookie": "pgv_pvi=22038528; pgv_si=s3156287488; pgv_pvid=5535248600; yplayer_open=1; " +
			"ts_last=y.qq.com/portal/player.html; ts_uid=4847550686; yq_index=0; qqmusic_fromtag=66; player_exist=1",
		"User-Agent": "QQ%E9%9F%B3%E4%B9%90/54409 CFNetwork/901.1 Darwin/17.6.0 (x86_64)",
	}
}

func (a *Adapter) get(ctx context.Context, target string, query url.Values) ([]byte, error) {
	return a.getWithCookie(ctx, target, query, "")
}

// getWithCookie 带调用方登录态发请求（腾讯的 vkey/用户接口认 cookie）。
func (a *Adapter) getWithCookie(ctx context.Context, target string, query url.Values, cookie string) ([]byte, error) {
	headers := a.headers()
	if strings.TrimSpace(cookie) != "" {
		headers["Cookie"] = cookie
	}
	return httpx.Do(ctx, a.client, httpx.Request{
		Method: http.MethodGet, URL: target, Query: query, Headers: headers,
	})
}

// cookieUIN 从 cookie 里取 QQ 号（ptlogin 形如 uin=o12345）。
func cookieUIN(cookie string) string {
	for _, name := range []string{"uin", "qqmusic_uin", "wxuin"} {
		if value := cookieValue(cookie, name); value != "" {
			return normalizeUIN(value)
		}
	}
	return ""
}

// cookieValue 读单个 cookie 值。
func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// normalizeUIN 去掉 ptlogin 的 o 前缀与前导零。
func normalizeUIN(uin string) string {
	uin = strings.TrimSpace(uin)
	uin = strings.TrimPrefix(strings.TrimPrefix(uin, "o"), "O")
	uin = strings.TrimLeft(uin, "0")
	return uin
}

func (a *Adapter) fail(err error, action string) error {
	return domain.WrapCatalogError(domain.CatalogUpstream, domain.Tencent, err, "%s", action)
}

/* ---------------------------------------------------------------- search */

// Search 实现 domain.CatalogAdapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	// sidecar 的 /search 是官方接口，字段比网页版全（含 media_mid / pay），优先用它。
	if a.qq != nil && a.qq.Enabled() {
		if items, _, err := a.qq.Search(ctx, keyword, opt.Page, opt.Limit, opt.Cookie); err == nil && len(items) > 0 {
			return domain.CatalogResult{Items: items}, nil
		}
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/soso/fcgi-bin/search_for_qq_cp", url.Values{
		"format": {"json"}, "p": {fmt.Sprint(opt.Page)}, "n": {fmt.Sprint(opt.Limit)}, "w": {keyword},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "搜索失败")
	}
	var resp struct {
		Data struct {
			Song struct {
				List []map[string]any `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析搜索结果失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Data.Song.List)}, nil
}

/* ----------------------------------------------------------------- fetch */

// Fetch 实现 domain.CatalogAdapter。
func (a *Adapter) Fetch(ctx context.Context, kind domain.CatalogKind, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	switch kind {
	case domain.CatalogSong:
		return a.song(ctx, id)
	case domain.CatalogAlbum:
		return a.album(ctx, id)
	case domain.CatalogArtist:
		return a.artist(ctx, id, opt.Limit)
	case domain.CatalogPlaylist:
		return a.playlist(ctx, id)
	case domain.CatalogURL:
		return a.mediaURL(ctx, id, opt)
	case domain.CatalogLyric:
		return a.lyric(ctx, id)
	case domain.CatalogPic:
		return a.pic(ctx, id, opt.Size)
	default:
		return domain.CatalogResult{}, domain.UnsupportedCatalog(domain.Tencent, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id string) (domain.CatalogResult, error) {
	if a.qq != nil && a.qq.Enabled() {
		if item, ok, err := a.qq.SongDetail(ctx, id, ""); err == nil && ok {
			return domain.CatalogResult{Items: []domain.CatalogItem{item}}, nil
		}
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg", url.Values{
		"songmid": {id}, "platform": {"yqq"}, "format": {"json"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌曲失败")
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Data)}, nil
}

func (a *Adapter) album(ctx context.Context, id string) (domain.CatalogResult, error) {
	if a.qq != nil && a.qq.Enabled() {
		if items, _, err := a.qq.AlbumSongs(ctx, id); err == nil && len(items) > 0 {
			return domain.CatalogResult{Items: items}, nil
		}
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_detail_cp.fcg", url.Values{
		"albummid": {id}, "platform": {"mac"}, "format": {"json"}, "newsong": {"1"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取专辑失败")
	}
	var resp struct {
		Data struct {
			GetSongInfo []map[string]any `json:"getSongInfo"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析专辑失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Data.GetSongInfo)}, nil
}

func (a *Adapter) artist(ctx context.Context, id string, limit int) (domain.CatalogResult, error) {
	if limit <= 0 {
		limit = 50
	}
	payload, err := httpx.MarshalNoEscape(map[string]any{
		"req_0": map[string]any{
			"module": "musichall.song_list_server",
			"method": "GetSingerSongList",
			"param":  map[string]any{"singerMid": id, "begin": 0, "num": limit, "order": 1},
		},
	})
	if err != nil {
		return domain.CatalogResult{}, a.fail(err, "构造歌手请求失败")
	}
	raw, err := a.get(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", url.Values{
		"format": {"json"}, "data": {string(payload)},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌手失败")
	}
	var resp struct {
		Req0 struct {
			Data struct {
				SongList []map[string]any `json:"songList"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析歌手失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Req0.Data.SongList)}, nil
}

func (a *Adapter) playlist(ctx context.Context, id string) (domain.CatalogResult, error) {
	if a.qq != nil && a.qq.Enabled() {
		if items, _, err := a.qq.PlaylistSongs(ctx, id, ""); err == nil && len(items) > 0 {
			return domain.CatalogResult{Items: items}, nil
		}
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_playlist_cp.fcg", url.Values{
		"id": {id}, "format": {"json"}, "newsong": {"1"}, "platform": {"jqspaframe.json"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌单失败")
	}
	var resp struct {
		Data struct {
			CDList []struct {
				SongList []map[string]any `json:"songlist"`
			} `json:"cdlist"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析歌单失败")
	}
	var list []map[string]any
	if len(resp.Data.CDList) > 0 {
		list = resp.Data.CDList[0].SongList
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(list)}, nil
}

// quality 是 QQ 音乐的档位表（Meting 里的 size_* → 文件名前缀）。
var quality = []struct {
	field string
	br    int
	code  string
	ext   string
}{
	{"size_flac", 999, "F000", "flac"},
	{"size_320mp3", 320, "M800", "mp3"},
	{"size_192aac", 192, "C600", "m4a"},
	{"size_128mp3", 128, "M500", "mp3"},
	{"size_96aac", 96, "C400", "m4a"},
	{"size_48aac", 48, "C200", "m4a"},
	{"size_24aac", 24, "C100", "m4a"},
}

func (a *Adapter) mediaURL(ctx context.Context, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	br := opt.BR
	// sidecar 的 /getMusicPlay 带着完整登录态，比匿名 vkey 可靠得多（后者必回 invalidq）。
	if a.qq != nil && a.qq.Enabled() {
		if link, qerr := a.qq.SongURL(ctx, opt.Cookie, id); qerr == nil && link != "" {
			return domain.CatalogResult{Media: &domain.CatalogMedia{URL: link, BR: br}}, nil
		}
	}

	if br <= 0 {
		br = 320
	}
	// 匿名 vkey 会返回 104009 invalidq（purl 为空），所以登录态必须进请求：
	// uin 去 ptlogin 的 "o" 前缀，loginflag=2 表示"已登录"。
	uin := cookieUIN(opt.Cookie)
	loginFlag := 1
	if uin != "" && uin != "0" {
		loginFlag = 2
	} else {
		uin = "0"
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg", url.Values{
		"songmid": {id}, "platform": {"yqq"}, "format": {"json"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌曲失败")
	}
	var songResp struct {
		Data []struct {
			Mid  string `json:"mid"`
			Type int    `json:"type"`
			File struct {
				MediaMid string `json:"media_mid"`
				SizeFLAC int64  `json:"size_flac"`
				Size320  int64  `json:"size_320mp3"`
				Size192  int64  `json:"size_192aac"`
				Size128  int64  `json:"size_128mp3"`
				Size96   int64  `json:"size_96aac"`
				Size48   int64  `json:"size_48aac"`
				Size24   int64  `json:"size_24aac"`
			} `json:"file"`
		} `json:"data"`
	}
	empty := &domain.CatalogMedia{BR: -1}
	if err := httpx.JSON(raw, &songResp); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	if len(songResp.Data) == 0 || songResp.Data[0].File.MediaMid == "" {
		return domain.CatalogResult{Raw: raw, Media: empty}, nil
	}
	song := songResp.Data[0]
	files := make([]string, 0, len(quality))
	songmids := make([]string, 0, len(quality))
	types := make([]int, 0, len(quality))
	for _, q := range quality {
		files = append(files, q.code+song.File.MediaMid+"."+q.ext)
		songmids = append(songmids, song.Mid)
		types = append(types, song.Type)
	}
	payload, err := httpx.MarshalNoEscape(map[string]any{
		"req_0": map[string]any{
			"module": "vkey.GetVkeyServer",
			"method": "CgiGetVkey",
			"param": map[string]any{
				"guid": fmt.Sprint(rand.Int63n(10000000000)), "songmid": songmids,
				"filename": files, "songtype": types, "uin": uin, "loginflag": loginFlag, "platform": "20",
			},
		},
	})
	if err != nil {
		return domain.CatalogResult{}, a.fail(err, "构造 vkey 请求失败")
	}
	vkeyRaw, err := a.getWithCookie(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", url.Values{
		"format": {"json"}, "platform": {"yqq.json"}, "needNewCode": {"0"}, "data": {string(payload)},
	}, opt.Cookie)
	if err != nil {
		return domain.CatalogResult{Raw: vkeyRaw}, a.fail(err, "获取播放地址失败")
	}
	var vkey struct {
		Req0 struct {
			Data struct {
				MidURLInfo []struct {
					Vkey string `json:"vkey"`
					Purl string `json:"purl"`
				} `json:"midurlinfo"`
				SIP []string `json:"sip"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := httpx.JSON(vkeyRaw, &vkey); err != nil {
		return domain.CatalogResult{Raw: vkeyRaw, Media: empty}, a.fail(err, "解析 vkey 失败")
	}
	if len(vkey.Req0.Data.SIP) == 0 {
		// 上游明确拒绝（匿名 invalidq / 版权）；给出可读原因，别让调用方以为是"没这首歌"。
		return domain.CatalogResult{Raw: vkeyRaw}, domain.NewCatalogError(domain.CatalogUnsupported, domain.Tencent,
			"腾讯没有返回播放地址：需要登录或该曲目版权受限")
	}
	sizes := map[string]int64{
		"size_flac": song.File.SizeFLAC, "size_320mp3": song.File.Size320,
		"size_192aac": song.File.Size192, "size_128mp3": song.File.Size128,
		"size_96aac": song.File.Size96, "size_48aac": song.File.Size48,
		"size_24aac": song.File.Size24,
	}
	media := empty
	for i, q := range quality {
		if i >= len(vkey.Req0.Data.MidURLInfo) || sizes[q.field] == 0 || q.br > br {
			continue
		}
		info := vkey.Req0.Data.MidURLInfo[i]
		if info.Vkey == "" || info.Purl == "" {
			continue
		}
		media = &domain.CatalogMedia{URL: vkey.Req0.Data.SIP[0] + info.Purl, Size: sizes[q.field], BR: q.br}
		break
	}
	if media == empty {
		// purl 全空 = 上游没给播放地址（匿名 invalidq / 无版权 / 需要会员）。
		return domain.CatalogResult{Raw: vkeyRaw}, domain.NewCatalogError(domain.CatalogUnsupported, domain.Tencent,
			"腾讯没有返回播放地址：需要登录 QQ 音乐，或该曲目版权受限")
	}
	return domain.CatalogResult{Raw: vkeyRaw, Media: media}, nil
}

func (a *Adapter) lyric(ctx context.Context, id string) (domain.CatalogResult, error) {
	if a.qq != nil && a.qq.Enabled() {
		if text, trans, ok, err := a.qq.Lyric(ctx, id); err == nil && ok {
			return domain.CatalogResult{Lyrics: &domain.CatalogLyrics{
				Lyric:  decodeLyric(text),
				TLyric: decodeLyric(trans),
			}}, nil
		}
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg", url.Values{
		"songmid": {id}, "g_tk": {"5381"}, "format": {"json"}, "nobase64": {"0"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌词失败")
	}
	var resp struct {
		Lyric string `json:"lyric"`
		Trans string `json:"trans"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw, Lyrics: &domain.CatalogLyrics{}}, nil
	}
	return domain.CatalogResult{Raw: raw, Lyrics: &domain.CatalogLyrics{
		Lyric:  decodeLyric(resp.Lyric),
		TLyric: decodeLyric(resp.Trans),
	}}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int) (domain.CatalogResult, error) {
	if size <= 0 {
		size = 400
	}
	albumMid := id
	if detail, err := a.song(ctx, id); err == nil && len(detail.Items) > 0 && detail.Items[0].PicID != "" {
		albumMid = detail.Items[0].PicID
	}
	px := size
	if size == 400 {
		px = 500
	}
	return domain.CatalogResult{Picture: &domain.CatalogPicture{URL: fmt.Sprintf(
		"https://y.gtimg.cn/music/photo_new/T002R%dx%dM000%s.jpg?max_age=2592000",
		px, px, url.PathEscape(albumMid))}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func itemsFrom(list []map[string]any) []domain.CatalogItem {
	out := make([]domain.CatalogItem, 0, len(list))
	for _, entry := range list {
		if item, ok := itemFrom(entry); ok {
			out = append(out, item)
		}
	}
	return out
}

func itemFrom(data map[string]any) (domain.CatalogItem, bool) {
	if nested, ok := data["musicData"].(map[string]any); ok {
		data = nested
	} else if nested, ok := data["songInfo"].(map[string]any); ok {
		data = nested
	}
	id := firstNonEmpty(scalar(data["songmid"]), scalar(data["mid"]))
	if id == "" {
		return domain.CatalogItem{}, false
	}
	album, picID := "", ""
	if al, ok := data["album"].(map[string]any); ok {
		album, picID = scalar(al["title"]), scalar(al["mid"])
	}
	if album == "" {
		album = scalar(data["albumname"])
	}
	if picID == "" {
		picID = scalar(data["albummid"])
	}
	item := domain.CatalogItem{
		ID: id, Name: firstNonEmpty(scalar(data["songname"]), scalar(data["name"])),
		Artists: []string{}, Album: strings.TrimSpace(album), PicID: picID,
		URLID: id, LyricID: id, Source: domain.Tencent,
		DurationMS: secondsAt(data, "interval"),
	}
	if singers, ok := data["singer"].([]any); ok {
		for _, s := range singers {
			if m, ok := s.(map[string]any); ok {
				if name := scalar(m["name"]); name != "" {
					item.Artists = append(item.Artists, name)
				}
			}
		}
	}
	if picID != "" {
		item.Pic = fmt.Sprintf("https://y.gtimg.cn/music/photo_new/T002R300x300M000%s.jpg", url.PathEscape(picID))
	}
	return item, true
}

func decodeLyric(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return html.UnescapeString(strings.ReplaceAll(text, "\u00a0", " "))
	}
	return html.UnescapeString(strings.ReplaceAll(string(decoded), "\u00a0", " "))
}

func scalar(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case json.Number:
		return value.String()
	case float64:
		if value == float64(int64(value)) {
			return fmt.Sprintf("%d", int64(value))
		}
		return fmt.Sprintf("%v", value)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// secondsAt 把"秒"字段换算成毫秒。
func secondsAt(data map[string]any, key string) int64 {
	switch v := data[key].(type) {
	case float64:
		return int64(v * 1000)
	case string:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n * 1000
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
