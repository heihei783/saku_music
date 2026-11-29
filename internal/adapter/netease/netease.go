// Package netease 实现网易云音乐：Meting 的 eapi 协议（纯 Go，不依赖 Node）。
package netease

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/httpx"
)

const eapiKey = "e82ckenh8dichen8"

var (
	picIDPattern = regexp.MustCompile(`/(\d+)\.`)
	// 避免重复创建 client 的编译期断言。
	_ catalog.Adapter = (*Adapter)(nil)
)

// Adapter 是网易云平台实现。
type Adapter struct {
	client   *http.Client
	deviceID string
	headers  map[string]string
}

// New 构造适配器。client 为 nil 时使用默认客户端。
func New(client *http.Client) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	deviceID := strings.ToUpper(httpx.RandomHex(16))
	return &Adapter{
		client:   client,
		deviceID: deviceID,
		headers: map[string]string{
			"Referer": "music.163.com",
			"Cookie": "osver=android; appver=8.7.01; os=android; deviceId=" + deviceID +
				"; channel=netease; __remember_me=true",
			"User-Agent": "Mozilla/5.0 (Linux; Android 11; M2007J3SC Build/RKQ1.200826.002; wv) " +
				"AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/77.0.3865.120 " +
				"MQQBrowser/6.2 TBS/045714 Mobile Safari/537.36 NeteaseMusic/8.7.01",
			"Connection": "keep-alive",
		},
	}
}

// Platform 实现 catalog.Adapter。
func (a *Adapter) Platform() catalog.Platform { return catalog.Netease }

// Capabilities 网易云全量支持。
func (a *Adapter) Capabilities() catalog.Capabilities {
	return catalog.Capabilities{
		catalog.KindSearch: true, catalog.KindSong: true, catalog.KindAlbum: true,
		catalog.KindArtist: true, catalog.KindPlaylist: true, catalog.KindURL: true,
		catalog.KindLyric: true, catalog.KindPic: true,
	}
}

/* ------------------------------------------------------------------ eapi */

// call 发起一次 eapi 请求。
//
//	digest = md5("nobody" + path + "use" + body + "md5forencrypt")
//	msg    = path + "-36cd479b6b5-" + body + "-36cd479b6b5-" + digest
//	params = HEX(AES-128-ECB(msg, key))
//
// 签名用 /api/... 路径，实际请求 /eapi/...。
func (a *Adapter) call(ctx context.Context, path string, body any) ([]byte, error) {
	payload, err := httpx.MarshalNoEscape(body)
	if err != nil {
		return nil, err
	}
	digest := md5.Sum([]byte("nobody" + path + "use" + string(payload) + "md5forencrypt"))
	message := path + "-36cd479b6b5-" + string(payload) + "-36cd479b6b5-" + hex.EncodeToString(digest[:])
	encrypted, err := aesECBEncrypt([]byte(eapiKey), []byte(message))
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string, len(a.headers)+1)
	for k, v := range a.headers {
		headers[k] = v
	}
	headers["Cookie"] += "; requestId=" + fmt.Sprintf("%d_%04d", time.Now().UnixMilli(), time.Now().Nanosecond()%10000)

	raw, err := httpx.Do(ctx, a.client, httpx.Request{
		Method:  http.MethodPost,
		URL:     "https://music.163.com" + strings.Replace(path, "/api/", "/eapi/", 1),
		Form:    url.Values{"params": {strings.ToUpper(hex.EncodeToString(encrypted))}},
		Headers: headers,
	})
	if err != nil {
		return raw, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "eapi 请求失败")
	}
	if risk, ok := riskError(raw); ok {
		return raw, risk
	}
	return raw, nil
}

// riskError 识别网易云风控（-462），把验证链接带出来。
func riskError(raw []byte) (*catalog.Error, bool) {
	if len(raw) == 0 || !strings.Contains(string(raw), "-462") {
		return nil, false
	}
	var payload struct {
		Code int `json:"code"`
		Data struct {
			URL       string `json:"url"`
			VerifyURL string `json:"verifyUrl"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &payload); err != nil || payload.Code != -462 {
		return nil, false
	}
	link := payload.Data.VerifyURL
	if link == "" {
		link = payload.Data.URL
	}
	e := catalog.NewError(catalog.CodeRisk, catalog.Netease, "网易云要求完成人机验证")
	e.Link = link
	return e, true
}

/* ---------------------------------------------------------------- search */

// Search 实现 catalog.Adapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt catalog.Options) (catalog.Result, error) {
	offset := 0
	if opt.Page > 1 && opt.Limit > 0 {
		offset = (opt.Page - 1) * opt.Limit
	}
	body := map[string]any{
		"s": keyword, "type": "1", "limit": opt.Limit, "total": "true", "offset": offset,
	}
	raw, err := a.call(ctx, "/api/cloudsearch/pc", body)
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	var resp struct {
		Result struct {
			Songs []map[string]any `json:"songs"`
		} `json:"result"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "解析搜索结果失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Result.Songs)}, nil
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
		return catalog.Result{}, catalog.Unsupported(catalog.Netease, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.call(ctx, "/api/v3/song/detail", map[string]any{"c": `[{"id":` + id + `,"v":0}]`})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	return decodeSongs(raw, "songs")
}

func (a *Adapter) album(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.call(ctx, "/api/v1/album/"+id, map[string]any{
		"total": "true", "offset": "0", "id": id, "limit": "1000",
		"ext": "true", "private_cloud": "true",
	})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	return decodeSongs(raw, "songs")
}

func (a *Adapter) artist(ctx context.Context, id string, limit int) (catalog.Result, error) {
	if limit <= 0 {
		limit = 50
	}
	raw, err := a.call(ctx, "/api/v1/artist/"+id, map[string]any{
		"ext": "true", "private_cloud": "true", "top": limit, "id": id,
	})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	return decodeSongs(raw, "hotSongs")
}

func (a *Adapter) playlist(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.call(ctx, "/api/v6/playlist/detail", map[string]any{"s": "0", "id": id, "n": "1000", "t": "0"})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	var resp struct {
		Playlist struct {
			Tracks []map[string]any `json:"tracks"`
		} `json:"playlist"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "解析歌单失败")
	}
	return catalog.Result{Raw: raw, Items: itemsFrom(resp.Playlist.Tracks)}, nil
}

func (a *Adapter) mediaURL(ctx context.Context, id string, br int) (catalog.Result, error) {
	if br <= 0 {
		br = 320
	}
	raw, err := a.call(ctx, "/api/song/enhance/player/url", map[string]any{
		"ids": []string{id}, "br": br * 1000,
	})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	var resp struct {
		Data []struct {
			URL  string  `json:"url"`
			Size int64   `json:"size"`
			BR   float64 `json:"br"`
			UF   *struct {
				URL string `json:"url"`
			} `json:"uf"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "解析播放地址失败")
	}
	media := &catalog.Media{BR: -1}
	if len(resp.Data) > 0 {
		item := resp.Data[0]
		media.URL, media.Size = item.URL, item.Size
		if item.UF != nil && item.UF.URL != "" {
			media.URL = item.UF.URL
		}
		if item.BR > 0 {
			media.BR = int(item.BR / 1000)
		}
	}
	return catalog.Result{Raw: raw, Media: media}, nil
}

func (a *Adapter) lyric(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.call(ctx, "/api/song/lyric", map[string]any{
		"id": id, "os": "linux", "lv": -1, "kv": -1, "tv": -1,
	})
	if err != nil {
		return catalog.Result{Raw: raw}, err
	}
	var resp struct {
		LRC struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		TLRC struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "解析歌词失败")
	}
	return catalog.Result{Raw: raw, Lyrics: &catalog.Lyrics{Lyric: resp.LRC.Lyric, TLyric: resp.TLRC.Lyric}}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int) (catalog.Result, error) {
	if size <= 0 {
		size = 400
	}
	pic := ""
	if detail, err := a.song(ctx, id); err == nil && len(detail.Items) > 0 {
		pic = detail.Items[0].Pic
		if i := strings.IndexByte(pic, '?'); i > 0 {
			pic = pic[:i]
		}
	}
	if pic == "" {
		pic = "https://p3.music.126.net/" + encryptID(id) + "/" + id + ".jpg"
	}
	return catalog.Result{Picture: &catalog.Picture{URL: fmt.Sprintf("%s?param=%dx%d", pic, size, size)}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func decodeSongs(raw []byte, field string) (catalog.Result, error) {
	var envelope map[string]any
	if err := httpx.JSON(raw, &envelope); err != nil {
		return catalog.Result{Raw: raw}, catalog.Wrap(catalog.CodeUpstream, catalog.Netease, err, "解析歌曲失败")
	}
	items := []catalog.Item{}
	if list, ok := envelope[field].([]any); ok {
		for _, entry := range list {
			if m, ok := entry.(map[string]any); ok {
				if item, ok := itemFrom(m); ok {
					items = append(items, item)
				}
			}
		}
	}
	return catalog.Result{Raw: raw, Items: items}, nil
}

func itemsFrom(rawList []map[string]any) []catalog.Item {
	out := make([]catalog.Item, 0, len(rawList))
	for _, song := range rawList {
		if item, ok := itemFrom(song); ok {
			out = append(out, item)
		}
	}
	return out
}

func itemFrom(song map[string]any) (catalog.Item, bool) {
	id := scalar(song["id"])
	if id == "" {
		return catalog.Item{}, false
	}
	item := catalog.Item{
		ID: id, Name: scalar(song["name"]), Source: catalog.Netease,
		URLID: id, LyricID: id, Artists: []string{},
		DurationMS: int64At(song, "dt", "duration"),
	}
	al, _ := song["al"].(map[string]any)
	if al == nil {
		al, _ = song["album"].(map[string]any)
	}
	if al != nil {
		item.Album = scalar(al["name"])
		item.PicID = firstNonEmpty(scalar(al["pic_str"]), scalar(al["pic"]))
		if picURL := scalar(al["picUrl"]); picURL != "" {
			if m := picIDPattern.FindStringSubmatch(picURL); len(m) > 1 {
				item.PicID = m[1]
			}
			item.Pic = picURL + "?param=300y300"
		}
	}
	for _, key := range []string{"ar", "artists"} {
		if list, ok := song[key].([]any); ok {
			for _, raw := range list {
				if m, ok := raw.(map[string]any); ok {
					if name := scalar(m["name"]); name != "" {
						item.Artists = append(item.Artists, name)
					}
				}
			}
			break
		}
	}
	return item, true
}

/* ------------------------------------------------------------------ 工具 */

func aesECBEncrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	size := block.BlockSize()
	padLen := size - len(plaintext)%size
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	for i := 0; i < len(padded); i += size {
		block.Encrypt(out[i:i+size], padded[i:i+size])
	}
	return out, nil
}

// encryptID 复刻 Meting::netease_encryptId（封面 CDN 的 id 混淆）。
func encryptID(id string) string {
	magic := []byte("3go8&$8*3*3h0k(2)2")
	out := make([]byte, len(id))
	for i := 0; i < len(id); i++ {
		out[i] = id[i] ^ magic[i%len(magic)]
	}
	sum := md5.Sum(out)
	encoded := base64.StdEncoding.EncodeToString(sum[:])
	encoded = strings.ReplaceAll(encoded, "/", "_")
	return strings.ReplaceAll(encoded, "+", "-")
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
	case int64:
		return fmt.Sprintf("%d", value)
	case int:
		return fmt.Sprintf("%d", value)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// int64At 取第一个能解析为整数的字段（毫秒）。
func int64At(data map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if v, ok := data[key]; ok {
			if n, ok := v.(float64); ok && n > 0 {
				return int64(n)
			}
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
