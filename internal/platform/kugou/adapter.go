// Package kugou 实现酷狗音乐（Meting 的 kugou 适配）。
package kugou

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

var _ domain.CatalogAdapter = (*Adapter)(nil)

// Adapter 是酷狗平台实现。
type Adapter struct {
	client *http.Client
	// kg 是 KuGouMusicApi sidecar 客户端；可用时搜索/专辑/歌词/播放地址优先走它。
	kg *Client
}

// NewAdapter 构造适配器。
func NewAdapter(client *http.Client, kg *Client) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	return &Adapter{client: client, kg: kg}
}

// Platform 实现 domain.CatalogAdapter。
func (a *Adapter) Platform() domain.Platform { return domain.Kugou }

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
		"User-Agent":    "IPhone-8990-searchSong",
		"UNI-UserAgent": "iOS11.4-Phone8990-1009-0-WiFi",
	}
}

func (a *Adapter) get(ctx context.Context, target string, query url.Values) ([]byte, error) {
	return httpx.Do(ctx, a.client, httpx.Request{Method: http.MethodGet, URL: target, Query: query, Headers: a.headers()})
}

func (a *Adapter) post(ctx context.Context, target string, form url.Values, body []byte) ([]byte, error) {
	if body != nil {
		return httpx.Do(ctx, a.client, httpx.Request{
			Method: http.MethodPost, URL: target, Body: body,
			Headers: map[string]string{"Content-Type": "application/json"},
		})
	}
	return httpx.Do(ctx, a.client, httpx.Request{Method: http.MethodPost, URL: target, Form: form, Headers: a.headers()})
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

func (a *Adapter) fail(err error, action string) error {
	return domain.WrapCatalogError(domain.CatalogUpstream, domain.Kugou, err, "%s", action)
}

/* ---------------------------------------------------------------- search */

// Search 实现 domain.CatalogAdapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	if a.kg != nil && a.kg.Enabled() {
		if items, err := a.kg.Search(ctx, keyword, opt.Page, opt.Limit, opt.Cookie); err == nil && len(items) > 0 {
			return domain.CatalogResult{Items: items}, nil
		}
	}

	raw, err := a.get(ctx, "http://mobilecdn.kugou.com/api/v3/search/song", url.Values{
		"api_ver": {"1"}, "area_code": {"1"}, "correct": {"1"}, "pagesize": {fmt.Sprint(opt.Limit)},
		"plat": {"2"}, "tag": {"1"}, "sver": {"5"}, "showtype": {"10"},
		"page": {fmt.Sprint(opt.Page)}, "keyword": {keyword}, "version": {"8990"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "搜索失败")
	}
	return decodeList(raw)
}

/* ----------------------------------------------------------------- fetch */

// Fetch 实现 domain.CatalogAdapter。
func (a *Adapter) Fetch(ctx context.Context, kind domain.CatalogKind, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	switch kind {
	case domain.CatalogSong:
		return a.song(ctx, id)
	case domain.CatalogAlbum:
		if a.kg != nil && a.kg.Enabled() {
			if items, _, err := a.kg.AlbumSongs(ctx, id, 1, 100); err == nil && len(items) > 0 {
				return domain.CatalogResult{Items: items}, nil
			}
		}
		raw, err := a.get(ctx, "http://mobilecdn.kugou.com/api/v3/album/song", url.Values{
			"albumid": {id}, "area_code": {"1"}, "plat": {"2"},
			"page": {"1"}, "pagesize": {"-1"}, "version": {"8990"},
		})
		if err != nil {
			return domain.CatalogResult{Raw: raw}, a.fail(err, "读取专辑失败")
		}
		return decodeList(raw)
	case domain.CatalogArtist:
		limit := opt.Limit
		if limit <= 0 {
			limit = 50
		}
		if a.kg != nil && a.kg.Enabled() {
			if items, err := a.kg.ArtistSongs(ctx, id, 1, limit, opt.Cookie); err == nil && len(items) > 0 {
				return domain.CatalogResult{Items: items}, nil
			}
		}
		raw, err := a.get(ctx, "http://mobilecdn.kugou.com/api/v3/singer/song", url.Values{
			"singerid": {id}, "area_code": {"1"}, "page": {"1"}, "plat": {"0"},
			"pagesize": {fmt.Sprint(limit)}, "version": {"8990"},
		})
		if err != nil {
			return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌手失败")
		}
		return decodeList(raw)
	case domain.CatalogPlaylist:
		if a.kg != nil && a.kg.Enabled() {
			page := opt.Page
			if page <= 0 {
				page = 1
			}
			limit := opt.Limit
			if limit <= 0 {
				limit = 100
			}
			if tp, err := a.kg.PlaylistTracks(ctx, opt.Cookie, id, page, limit); err == nil && len(tp.Tracks) > 0 {
				items := make([]domain.CatalogItem, 0, len(tp.Tracks))
				for _, t := range tp.Tracks {
					artists := make([]string, 0, len(t.Artists))
					for _, art := range t.Artists {
						if art.Name != "" {
							artists = append(artists, art.Name)
						}
					}
					items = append(items, domain.CatalogItem{
						ID: t.ID, Name: t.Title, Artists: artists,
						Album: t.Album.Name, PicID: t.Album.ID, Pic: t.Album.CoverURL,
						URLID: t.ID, LyricID: t.ID, Source: domain.Kugou, DurationMS: t.DurationMS,
					})
				}
				return domain.CatalogResult{Items: items}, nil
			}
		}
		raw, err := a.get(ctx, "http://mobilecdn.kugou.com/api/v3/special/song", url.Values{
			"specialid": {id}, "area_code": {"1"}, "page": {"1"}, "plat": {"2"},
			"pagesize": {"-1"}, "version": {"8990"},
		})
		if err != nil {
			return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌单失败")
		}
		return decodeList(raw)
	case domain.CatalogURL:
		return a.mediaURL(ctx, id, opt)
	case domain.CatalogLyric:
		return a.lyric(ctx, id)
	case domain.CatalogPic:
		return a.pic(ctx, id, opt.Size)
	default:
		return domain.CatalogResult{}, domain.UnsupportedCatalog(domain.Kugou, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id string) (domain.CatalogResult, error) {
	raw, err := a.post(ctx, "http://m.kugou.com/app/i/getSongInfo.php",
		url.Values{"cmd": {"playInfo"}, "hash": {id}, "from": {"mkugou"}}, nil)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取歌曲失败")
	}
	var data map[string]any
	if err := httpx.JSON(raw, &data); err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	if item, ok := itemFrom(data); ok {
		return domain.CatalogResult{Raw: raw, Items: []domain.CatalogItem{item}}, nil
	}
	return domain.CatalogResult{Raw: raw}, nil
}

func (a *Adapter) mediaURL(ctx context.Context, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	br := opt.BR
	if br <= 0 {
		br = 320
	}
	// sidecar 的 /song/url 与自己的 trackercdn 一样：匿名会被风控（20028）。
	// 有登录 cookie 时优先用它，拿不到再回退旧实现。
	if a.kg != nil && a.kg.Enabled() {
		link, kgErr := a.kg.SongURLWithQuality(ctx, id, "", opt.Cookie, br)
		if kgErr == nil && link != "" {
			return domain.CatalogResult{Media: &domain.CatalogMedia{URL: link, BR: br}}, nil
		}
		if _, isUpstream := kgErr.(*UpstreamError); isUpstream && cookieValue(opt.Cookie, "token") == "" {
			return domain.CatalogResult{}, domain.NewCatalogError(domain.CatalogUnsupported, domain.Kugou,
				"酷狗没有返回播放地址：需要登录酷狗（匿名请求会被风控）")
		}
	}

	// 匿名 trackercdn 只回 {"status":2}（无 url）；带 userid/token 才能拿地址。
	userID := firstNonEmpty(cookieValue(opt.Cookie, "userid"), cookieValue(opt.Cookie, "KugooID"), "0")
	token := firstNonEmpty(cookieValue(opt.Cookie, "token"), "")
	vip := 0
	if cookieValue(opt.Cookie, "vip_type") != "" || cookieValue(opt.Cookie, "is_vip") != "" {
		vip = 1
	}
	payload, err := httpx.MarshalNoEscape(map[string]any{
		"relate": 1, "userid": userID, "vip": vip, "appid": 1000, "token": token,
		"behavior": "download", "area_code": "1", "clientver": "8990",
		"resource": []map[string]any{{"id": 0, "type": "audio", "hash": id}},
	})
	if err != nil {
		return domain.CatalogResult{}, a.fail(err, "构造播放请求失败")
	}
	raw, err := a.post(ctx, "http://media.store.kugou.com/v1/get_res_privilege", nil, payload)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "读取播放权限失败")
	}
	var resp struct {
		Data []struct {
			RelateGoods []struct {
				Hash string `json:"hash"`
				Info struct {
					Bitrate int `json:"bitrate"`
				} `json:"info"`
			} `json:"relate_goods"`
		} `json:"data"`
	}
	media := &domain.CatalogMedia{BR: -1}
	if err := httpx.JSON(raw, &resp); err != nil || len(resp.Data) == 0 {
		return domain.CatalogResult{Raw: raw, Media: media}, nil
	}
	best := 0
	for _, good := range resp.Data[0].RelateGoods {
		if good.Hash == "" || good.Info.Bitrate <= 0 || good.Info.Bitrate > br || good.Info.Bitrate <= best {
			continue
		}
		sum := md5.Sum([]byte(good.Hash + "kgcloudv2"))
		ticket, err := a.get(ctx, "http://trackercdn.kugou.com/i/v2/", url.Values{
			"hash": {good.Hash}, "key": {hex.EncodeToString(sum[:])},
			"pid": {"3"}, "behavior": {"play"}, "cmd": {"25"}, "version": {"8990"},
		})
		if err != nil {
			continue
		}
		var t struct {
			URL      any     `json:"url"`
			BitRate  float64 `json:"bitRate"`
			FileSize int64   `json:"fileSize"`
		}
		if httpx.JSON(ticket, &t) != nil || t.BitRate <= 0 {
			continue
		}
		link := ""
		switch v := t.URL.(type) {
		case string:
			link = v
		case []any:
			if len(v) > 0 {
				link = scalar(v[0])
			}
		}
		bitrate := int(t.BitRate / 1000)
		if link == "" || bitrate > br || bitrate <= best {
			continue
		}
		best = bitrate
		media = &domain.CatalogMedia{URL: link, Size: t.FileSize, BR: bitrate}
	}
	if media.BR < 0 {
		// trackercdn 匿名只回 {"status":2}：需要登录态或该曲目版权受限。
		return domain.CatalogResult{Raw: raw}, domain.NewCatalogError(domain.CatalogUnsupported, domain.Kugou,
			"酷狗没有返回播放地址：需要登录酷狗，或该曲目版权受限")
	}
	return domain.CatalogResult{Raw: raw, Media: media}, nil
}

func (a *Adapter) lyric(ctx context.Context, id string) (domain.CatalogResult, error) {
	if a.kg != nil && a.kg.Enabled() {
		if text, ok, err := a.kg.Lyric(ctx, id); err == nil && ok {
			return domain.CatalogResult{Lyrics: &domain.CatalogLyrics{Lyric: text}}, nil
		}
	}

	raw, err := a.get(ctx, "http://krcs.kugou.com/search", url.Values{
		"keyword": {"%20-%20"}, "ver": {"1"}, "hash": {id}, "client": {"mobi"}, "man": {"yes"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: raw}, a.fail(err, "查询歌词失败")
	}
	var resp struct {
		Candidates []struct {
			AccessKey string `json:"accesskey"`
			ID        any    `json:"id"`
		} `json:"candidates"`
	}
	if err := httpx.JSON(raw, &resp); err != nil || len(resp.Candidates) == 0 {
		return domain.CatalogResult{Raw: raw, Lyrics: &domain.CatalogLyrics{}}, nil
	}
	candidate := resp.Candidates[0]
	download, err := a.get(ctx, "http://lyrics.kugou.com/download", url.Values{
		"charset": {"utf8"}, "accesskey": {candidate.AccessKey}, "id": {scalar(candidate.ID)},
		"client": {"mobi"}, "fmt": {"lrc"}, "ver": {"1"},
	})
	if err != nil {
		return domain.CatalogResult{Raw: download}, a.fail(err, "下载歌词失败")
	}
	lyric := &domain.CatalogLyrics{}
	var payload struct {
		Content string `json:"content"`
	}
	if httpx.JSON(download, &payload) == nil && payload.Content != "" {
		if decoded, err := base64.StdEncoding.DecodeString(payload.Content); err == nil {
			lyric.Lyric = string(decoded)
		}
	}
	return domain.CatalogResult{Raw: download, Lyrics: lyric}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int) (domain.CatalogResult, error) {
	if size <= 0 {
		size = 400
	}
	detail, err := a.song(ctx, id)
	if err != nil {
		return detail, err
	}
	pic := ""
	var data map[string]any
	if httpx.JSON(detail.Raw, &data) == nil {
		if img, ok := data["imgUrl"].(string); ok {
			pic = strings.ReplaceAll(img, "{size}", fmt.Sprint(size))
		}
	}
	return domain.CatalogResult{Picture: &domain.CatalogPicture{URL: pic}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func decodeList(raw []byte) (domain.CatalogResult, error) {
	var envelope map[string]any
	if err := httpx.JSON(raw, &envelope); err != nil {
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Kugou, err, "解析列表失败")
	}
	data, _ := envelope["data"].(map[string]any)
	list, _ := data["info"].([]any)
	items := make([]domain.CatalogItem, 0, len(list))
	for _, entry := range list {
		if m, ok := entry.(map[string]any); ok {
			if item, ok := itemFrom(m); ok {
				items = append(items, item)
			}
		}
	}
	return domain.CatalogResult{Raw: raw, Items: items}, nil
}

func itemFrom(data map[string]any) (domain.CatalogItem, bool) {
	hash := firstNonEmpty(scalar(data["hash"]), scalar(data["FileHash"]))
	if hash == "" {
		return domain.CatalogItem{}, false
	}
	filename := firstNonEmpty(scalar(data["filename"]), scalar(data["fileName"]))
	name := filename
	artists := []string{}
	if authors, ok := data["authors"].([]any); ok {
		for _, raw := range authors {
			if m, ok := raw.(map[string]any); ok {
				if author := scalar(m["author_name"]); author != "" {
					artists = append(artists, author)
				}
			}
		}
	}
	if authorName := scalar(data["author_name"]); authorName != "" && len(artists) == 0 {
		for _, part := range strings.Split(authorName, "、") {
			if p := strings.TrimSpace(part); p != "" {
				artists = append(artists, p)
			}
		}
	}
	if strings.Contains(filename, " - ") {
		parts := strings.SplitN(filename, " - ", 2)
		if len(artists) == 0 {
			artists = []string{parts[0]}
		}
		name = parts[1]
	}
	return domain.CatalogItem{
		ID: hash, Name: firstNonEmpty(scalar(data["songName"]), scalar(data["songname"]), name),
		Artists:    artists,
		Album:      firstNonEmpty(scalar(data["album_name"]), scalar(data["albumName"])),
		PicID:      hash,
		URLID:      hash,
		LyricID:    hash,
		Source:     domain.Kugou,
		DurationMS: secondsAt(data),
	}, true
}

// secondsAt 把酷狗的 duration/timeLength（秒）换算成毫秒。
func secondsAt(data map[string]any) int64 {
	for _, key := range []string{"duration", "timeLength"} {
		switch v := data[key].(type) {
		case float64:
			if v > 0 {
				return int64(v * 1000)
			}
		case string:
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				return n * 1000
			}
		}
	}
	return 0
}

func scalar(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		if value == float64(int64(value)) {
			return fmt.Sprintf("%d", int64(value))
		}
		return fmt.Sprintf("%v", value)
	case int:
		return fmt.Sprintf("%d", value)
	default:
		return fmt.Sprintf("%v", value)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
