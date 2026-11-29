// Package tencent 实现 QQ 音乐（Meting 的 tencent 适配）。
package tencent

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

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ catalog.Adapter = (*Adapter)(nil)

// Adapter 是 QQ 音乐平台实现。
type Adapter struct{ client *http.Client }

// New 构造适配器。
func New(client *http.Client) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	return &Adapter{client: client}
}

// Platform 实现 catalog.Adapter。
func (a *Adapter) Platform() catalog.Platform { return catalog.Tencent }

// Capabilities 全量支持（播放地址需要账号）。
func (a *Adapter) Capabilities() catalog.Capabilities {
	return catalog.Capabilities{
		catalog.KindSearch: true, catalog.KindSong: true, catalog.KindAlbum: true,
		catalog.KindArtist: true, catalog.KindPlaylist: true, catalog.KindURL: true,
		catalog.KindLyric: true, catalog.KindPic: true,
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
	return httpx.Do(ctx, a.client, httpx.Request{
		Method: http.MethodGet, URL: target, Query: query, Headers: a.headers(),
	})
}

func (a *Adapter) fail(err error, action string) error {
	return catalog.Wrap(catalog.CodeUpstream, catalog.Tencent, err, "%s", action)
}

/* ---------------------------------------------------------------- search */

// Search 实现 catalog.Adapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt catalog.Options) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://c.y.qq.com/soso/fcgi-bin/search_for_qq_cp", url.Values{
		"format": {"json"}, "p": {fmt.Sprint(opt.Page)}, "n": {fmt.Sprint(opt.Limit)}, "w": {keyword},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "搜索失败")
	}
	var resp struct {
		Data struct {
			Song struct {
				List []map[string]any `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析搜索结果失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Data.Song.List)}, nil
}

/* ----------------------------------------------------------------- fetch */

// Fetch 实现 catalog.Adapter。
func (a *Adapter) Fetch(ctx context.Context, kind catalog.Kind, id string, opt catalog.Options) (catalog.Result, error) {
	switch kind {
	case catalog.KindSong:
		return a.song(ctx, id)
	case catalog.KindAlbum:
		return a.album(ctx, id)
	case catalog.KindArtist:
		return a.artist(ctx, id, opt.Limit)
	case catalog.KindPlaylist:
		return a.playlist(ctx, id)
	case catalog.KindURL:
		return a.mediaURL(ctx, id, opt.BR)
	case catalog.KindLyric:
		return a.lyric(ctx, id)
	case catalog.KindPic:
		return a.pic(ctx, id, opt.Size)
	default:
		return catalog.Result{}, catalog.Unsupported(catalog.Tencent, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg", url.Values{
		"songmid": {id}, "platform": {"yqq"}, "format": {"json"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌曲失败")
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Data)}, nil
}

func (a *Adapter) album(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_detail_cp.fcg", url.Values{
		"albummid": {id}, "platform": {"mac"}, "format": {"json"}, "newsong": {"1"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取专辑失败")
	}
	var resp struct {
		Data struct {
			GetSongInfo []map[string]any `json:"getSongInfo"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析专辑失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Data.GetSongInfo)}, nil
}

func (a *Adapter) artist(ctx context.Context, id string, limit int) (catalog.Result, error) {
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
		return catalog.Result{}, a.fail(err, "构造歌手请求失败")
	}
	raw, err := a.get(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", url.Values{
		"format": {"json"}, "data": {string(payload)},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌手失败")
	}
	var resp struct {
		Req0 struct {
			Data struct {
				SongList []map[string]any `json:"songList"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析歌手失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Req0.Data.SongList)}, nil
}

func (a *Adapter) playlist(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_playlist_cp.fcg", url.Values{
		"id": {id}, "format": {"json"}, "newsong": {"1"}, "platform": {"jqspaframe.json"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌单失败")
	}
	var resp struct {
		Data struct {
			CDList []struct {
				SongList []map[string]any `json:"songlist"`
			} `json:"cdlist"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析歌单失败")
	}
	var list []map[string]any
	if len(resp.Data.CDList) > 0 {
		list = resp.Data.CDList[0].SongList
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(list)}, nil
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

func (a *Adapter) mediaURL(ctx context.Context, id string, br int) (catalog.Result, error) {
	if br <= 0 {
		br = 320
	}
	raw, err := a.get(ctx, "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg", url.Values{
		"songmid": {id}, "platform": {"yqq"}, "format": {"json"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌曲失败")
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
	empty := &catalog.Media{BR: -1}
	if err := httpx.JSON(raw, &songResp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	if len(songResp.Data) == 0 || songResp.Data[0].File.MediaMid == "" {
		return catalog.Result{Raw: raw, Media: empty}, nil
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
				"filename": files, "songtype": types, "uin": "0", "loginflag": 1, "platform": "20",
			},
		},
	})
	if err != nil {
		return catalog.Result{}, a.fail(err, "构造 vkey 请求失败")
	}
	vkeyRaw, err := a.get(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", url.Values{
		"format": {"json"}, "platform": {"yqq.json"}, "needNewCode": {"0"}, "data": {string(payload)},
	})
	if err != nil {
		return catalog.Result{Raw: vkeyRaw}, a.fail(err, "获取播放地址失败")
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
		return catalog.Result{Raw: vkeyRaw, Media: empty}, a.fail(err, "解析 vkey 失败")
	}
	if len(vkey.Req0.Data.SIP) == 0 {
		return catalog.Result{Raw: vkeyRaw, Media: empty}, nil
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
		media = &catalog.Media{URL: vkey.Req0.Data.SIP[0] + info.Purl, Size: sizes[q.field], BR: q.br}
		break
	}
	return catalog.Result{Raw: vkeyRaw, Media: media}, nil
}

func (a *Adapter) lyric(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg", url.Values{
		"songmid": {id}, "g_tk": {"5381"}, "format": {"json"}, "nobase64": {"0"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌词失败")
	}
	var resp struct {
		Lyric string `json:"lyric"`
		Trans string `json:"trans"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw, Lyrics: &catalog.Lyrics{}}, nil
	}
	return catalog.Result{Raw: raw, Lyrics: &catalog.Lyrics{
		Lyric:  decodeLyric(resp.Lyric),
		TLyric: decodeLyric(resp.Trans),
	}}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int) (catalog.Result, error) {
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
	return catalog.Result{Picture: &catalog.Picture{URL: fmt.Sprintf(
		"https://y.gtimg.cn/music/photo_new/T002R%dx%dM000%s.jpg?max_age=2592000",
		px, px, url.PathEscape(albumMid))}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func itemsFrom(list []map[string]any) []catalog.Item {
	out := make([]catalog.Item, 0, len(list))
	for _, entry := range list {
		if item, ok := itemFrom(entry); ok {
			out = append(out, item)
		}
	}
	return out
}

func itemFrom(data map[string]any) (catalog.Item, bool) {
	if nested, ok := data["musicData"].(map[string]any); ok {
		data = nested
	} else if nested, ok := data["songInfo"].(map[string]any); ok {
		data = nested
	}
	id := firstNonEmpty(scalar(data["songmid"]), scalar(data["mid"]))
	if id == "" {
		return catalog.Item{}, false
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
	item := catalog.Item{
		ID: id, Name: firstNonEmpty(scalar(data["songname"]), scalar(data["name"])),
		Artists: []string{}, Album: strings.TrimSpace(album), PicID: picID,
		URLID: id, LyricID: id, Source: catalog.Tencent,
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
