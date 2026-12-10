// Package netease 实现网易云音乐：Meting 的 eapi 协议（纯 Go，不依赖 Node）。
package netease

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

const eapiKey = "e82ckenh8dichen8"

var (
	picIDPattern = regexp.MustCompile(`/(\d+)\.`)
	// 避免重复创建 client 的编译期断言。
	_ domain.CatalogAdapter = (*Adapter)(nil)
)

// Adapter 是网易云平台实现。
type Adapter struct {
	client   *http.Client
	deviceID string
	headers  map[string]string
	sidecar  string // api-enhanced 基址；非空时播放地址优先走它（签名/设备指纹更稳）
}

// NewAdapter 构造适配器。client 为 nil 时使用默认客户端；sidecar 为空表示纯 eapi 模式。
func NewAdapter(client *http.Client, sidecar string) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	deviceID := strings.ToUpper(httpx.RandomHex(16))
	return &Adapter{
		client:   client,
		deviceID: deviceID,
		sidecar:  strings.TrimRight(strings.TrimSpace(sidecar), "/"),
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

// Platform 实现 domain.CatalogAdapter。
func (a *Adapter) Platform() domain.Platform { return domain.Netease }

// Capabilities 网易云全量支持。
func (a *Adapter) Capabilities() domain.CatalogCapabilities {
	return domain.CatalogCapabilities{
		domain.CatalogSearch: true, domain.CatalogSong: true, domain.CatalogAlbum: true,
		domain.CatalogArtist: true, domain.CatalogPlaylist: true, domain.CatalogURL: true,
		domain.CatalogLyric: true, domain.CatalogPic: true,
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
func (a *Adapter) call(ctx context.Context, path string, body any, cookie string) ([]byte, error) {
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
	if cleaned := CleanCookieString(cookie); cleaned != "" {
		// 会话里的 MUSIC_U 决定能不能拿到播放地址/会员内容。
		headers["Cookie"] += "; " + cleaned
	}

	raw, err := httpx.Do(ctx, a.client, httpx.Request{
		Method:  http.MethodPost,
		URL:     "https://music.163.com" + strings.Replace(path, "/api/", "/eapi/", 1),
		Form:    url.Values{"params": {strings.ToUpper(hex.EncodeToString(encrypted))}},
		Headers: headers,
	})
	if err != nil {
		return raw, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "eapi 请求失败")
	}
	if risk, ok := catalogRiskError(raw); ok {
		return raw, risk
	}
	return raw, nil
}

// catalogRiskError 识别网易云风控（-462），把验证链接带出来。
func catalogRiskError(raw []byte) (*domain.CatalogError, bool) {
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
	e := domain.NewCatalogError(domain.CatalogRisk, domain.Netease, "网易云要求完成人机验证")
	e.Link = link
	return e, true
}

/* ---------------------------------------------------------------- search */

// Search 实现 domain.CatalogAdapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	offset := 0
	if opt.Page > 1 && opt.Limit > 0 {
		offset = (opt.Page - 1) * opt.Limit
	}
	body := map[string]any{
		"s": keyword, "type": "1", "limit": opt.Limit, "total": "true", "offset": offset,
	}
	raw, err := a.call(ctx, "/api/cloudsearch/pc", body, opt.Cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
	}
	var resp struct {
		Result struct {
			Songs []map[string]any `json:"songs"`
		} `json:"result"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "解析搜索结果失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Result.Songs)}, nil
}

/* ----------------------------------------------------------------- fetch */

// Fetch 实现 domain.CatalogAdapter。
func (a *Adapter) Fetch(ctx context.Context, kind domain.CatalogKind, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	switch kind {
	case domain.CatalogSong:
		return a.song(ctx, id, opt.Cookie)
	case domain.CatalogAlbum:
		return a.album(ctx, id, opt.Cookie)
	case domain.CatalogArtist:
		return a.artist(ctx, id, opt.Limit, opt.Cookie)
	case domain.CatalogPlaylist:
		return a.playlist(ctx, id, opt.Cookie)
	case domain.CatalogURL:
		return a.mediaURL(ctx, id, opt)
	case domain.CatalogLyric:
		return a.lyric(ctx, id, opt.Cookie)
	case domain.CatalogPic:
		return a.pic(ctx, id, opt.Size, opt.Cookie)
	default:
		return domain.CatalogResult{}, domain.UnsupportedCatalog(domain.Netease, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id, cookie string) (domain.CatalogResult, error) {
	raw, err := a.call(ctx, "/api/v3/song/detail", map[string]any{"c": `[{"id":` + id + `,"v":0}]`}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
	}
	return decodeSongs(raw, "songs")
}

func (a *Adapter) album(ctx context.Context, id, cookie string) (domain.CatalogResult, error) {
	raw, err := a.call(ctx, "/api/v1/album/"+id, map[string]any{
		"total": "true", "offset": "0", "id": id, "limit": "1000",
		"ext": "true", "private_cloud": "true",
	}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
	}
	return decodeSongs(raw, "songs")
}

func (a *Adapter) artist(ctx context.Context, id string, limit int, cookie string) (domain.CatalogResult, error) {
	if limit <= 0 {
		limit = 50
	}
	raw, err := a.call(ctx, "/api/v1/artist/"+id, map[string]any{
		"ext": "true", "private_cloud": "true", "top": limit, "id": id,
	}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
	}
	return decodeSongs(raw, "hotSongs")
}

func (a *Adapter) playlist(ctx context.Context, id, cookie string) (domain.CatalogResult, error) {
	raw, err := a.call(ctx, "/api/v6/playlist/detail", map[string]any{"s": "0", "id": id, "n": "1000", "t": "0"}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
	}
	var resp struct {
		Playlist struct {
			Tracks []map[string]any `json:"tracks"`
		} `json:"playlist"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "解析歌单失败")
	}
	return domain.CatalogResult{Raw: raw, Items: itemsFrom(resp.Playlist.Tracks)}, nil
}

func (a *Adapter) mediaURL(ctx context.Context, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	br := opt.BR
	if br <= 0 {
		br = 320
	}
	cookie := opt.Cookie
	// 优先用 sidecar 的 /song/url/v1：它带着登录 cookie 与 eapi 签名，
	// 比匿名 eapi 更不容易被风控，也支持会员音质。
	if a.sidecar != "" {
		result, tierErr, ok := a.sidecarMediaURL(ctx, id, br, opt)
		if ok {
			return result, nil
		}
		if tierErr != nil {
			return result, tierErr
		}
	}

	raw, err := a.call(ctx, "/api/song/enhance/player/url", map[string]any{
		"ids": []string{id}, "br": br * 1000,
	}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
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
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "解析播放地址失败")
	}
	media := &domain.CatalogMedia{BR: -1}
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
	return domain.CatalogResult{Raw: raw, Media: media}, nil
}

// sidecarMediaURL 通过 api-enhanced 的 /song/url/v1 取播放地址。
//
// 三个必须处理的情况：
//  1. 会员曲目在低档位只给 30 秒试听（freeTrialInfo 非空）→ 逐档升，还不行就明确报错；
//  2. 匿名/低权限账号拿不到 exhigh → 兜底降到 standard，保证普通歌能播；
//  3. 首次请求可能只是"旧 cookie 换到了新 MUSIC_A"，响应里带 Set-Cookie →
//     用轮换后的 cookie 立刻重试一轮，避免第一次播放被判定成试听。
func (a *Adapter) sidecarMediaURL(ctx context.Context, id string, br int, opt domain.CatalogOptions) (domain.CatalogResult, *domain.CatalogError, bool) {
	// 档位是串行尝试的，必须给整条链路一个总预算，否则 4 档 × 15s 能把一次播放
	// 拖到一分钟以上，前端早超时了。
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	levels := playbackLevels(br)

	// 捕获上游轮换的 cookie，既回报给 handler，也用于本轮重试。
	rotated := ""
	var rotate func(values []string)
	if opt.OnCookie != nil {
		rotate = opt.OnCookie
	}
	try := func(cookie string) (*domain.CatalogMedia, *domain.CatalogMedia, []byte) {
		var trial *domain.CatalogMedia
		var lastRaw []byte
		for _, level := range levels {
			raw, header, err := a.sidecarURL(ctx, id, level, cookie)
			if len(raw) > 0 {
				lastRaw = raw
			}
			if header != nil {
				if values := header.Values("Set-Cookie"); len(values) > 0 {
					if merged := cookiesFrom(rotate, values); merged != "" {
						rotated = merged
					}
				}
			}
			if err != nil && len(raw) == 0 {
				continue
			}
			var resp struct {
				Data []struct {
					URL           string          `json:"url"`
					Size          int64           `json:"size"`
					BR            float64         `json:"br"`
					FreeTrialInfo json.RawMessage `json:"freeTrialInfo"`
				} `json:"data"`
			}
			if err := httpx.JSON(raw, &resp); err != nil || len(resp.Data) == 0 {
				continue
			}
			item := resp.Data[0]
			if item.URL == "" {
				continue
			}
			media := &domain.CatalogMedia{URL: item.URL, Size: item.Size, BR: levelBR(item.BR, br)}
			if isTrialOnly(item.FreeTrialInfo) {
				trial = media
				continue
			}
			return media, trial, raw
		}
		return nil, trial, lastRaw
	}

	media, trial, raw := try(opt.Cookie)
	if media != nil {
		return domain.CatalogResult{Raw: raw, Media: media}, nil, true
	}

	// 用轮换出来的 cookie 立刻重试一次（首次播放 30 秒的主因）。
	if trial != nil && rotated != "" {
		merged := mergeCookieString(opt.Cookie, rotated)
		if retried, retryTrial, retryRaw := try(merged); retried != nil {
			return domain.CatalogResult{Raw: retryRaw, Media: retried}, nil, true
		} else if retryTrial != nil {
			trial, raw = retryTrial, retryRaw
		}
	}

	if trial != nil {
		return domain.CatalogResult{Raw: raw},
			domain.NewCatalogError(domain.CatalogUnsupported, domain.Netease,
				"只拿到 30 秒试听：当前账号没有该曲目的播放权限（需要会员，或版权受限）"),
			false
	}
	return domain.CatalogResult{Raw: raw}, nil, false
}

// playbackLevels 从最优到兜底排列要尝试的音质档位。
//
// 末尾的 "" 表示"不传 level"：api-enhanced 在不带 level 时走默认档，
// 匿名/低权限账号往往只有这一档能拿到完整地址（显式传 exhigh 反而被判成试听）。
func playbackLevels(br int) []string {
	switch {
	case br >= 999:
		return []string{"lossless", "hires", "exhigh", "standard", ""}
	case br >= 320:
		return []string{"exhigh", "lossless", "standard", ""}
	case br >= 192:
		return []string{"higher", "exhigh", "standard", ""}
	default:
		return []string{"standard", "higher", ""}
	}
}

// cookiesFrom 把 Set-Cookie 头转交给回调并返回合并结果。
func cookiesFrom(fn func([]string), values []string) string {
	if fn != nil {
		fn(values)
	}
	parts := make([]string, 0, len(values))
	for _, line := range values {
		pair, _, _ := strings.Cut(line, ";")
		if pair = strings.TrimSpace(pair); pair != "" {
			parts = append(parts, pair)
		}
	}
	return strings.Join(parts, "; ")
}

// mergeCookieString 合并两段 cookie 串（后者同名覆盖）。
func mergeCookieString(base, extra string) string {
	pairs := map[string]string{}
	order := make([]string, 0, 8)
	add := func(raw string) {
		for _, part := range strings.Split(raw, ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				continue
			}
			if _, seen := pairs[key]; !seen {
				order = append(order, key)
			}
			pairs[key] = strings.TrimSpace(value)
		}
	}
	add(base)
	add(extra)
	parts := make([]string, 0, len(order))
	for _, key := range order {
		parts = append(parts, key+"="+pairs[key])
	}
	return strings.Join(parts, "; ")
}

// sidecarURL 调一次 /song/url/v1。
func (a *Adapter) sidecarURL(ctx context.Context, id, level, cookie string) ([]byte, http.Header, error) {
	headers := map[string]string{}
	if cleaned := CleanCookieString(cookie); cleaned != "" {
		headers["Cookie"] = cleaned
	}
	query := url.Values{"id": {id}}
	if level != "" {
		query.Set("level", level)
	}
	req := httpx.Request{
		Method:  http.MethodGet,
		URL:     a.sidecar + "/song/url/v1",
		Query:   query,
		Headers: headers,
	}
	raw, header, err := httpx.DoHeaders(ctx, a.client, req)
	// 上游 CDN 偶发超时（sidecar 透传 502）：GET 幂等，重试一次。
	if err != nil && len(raw) == 0 {
		select {
		case <-ctx.Done():
			return raw, header, err
		case <-time.After(150 * time.Millisecond):
			return httpx.DoHeaders(ctx, a.client, req)
		}
	}
	return raw, header, err
}

// isTrialOnly 判断 freeTrialInfo 是否表示"只有试听片段"。
func isTrialOnly(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null" && trimmed != "{}"
}

func levelBR(observed float64, requested int) int {
	if observed > 0 {
		return int(observed / 1000)
	}
	return requested
}

func (a *Adapter) lyric(ctx context.Context, id, cookie string) (domain.CatalogResult, error) {
	raw, err := a.call(ctx, "/api/song/lyric", map[string]any{
		"id": id, "os": "linux", "lv": -1, "kv": -1, "tv": -1,
	}, cookie)
	if err != nil {
		return domain.CatalogResult{Raw: raw}, err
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
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "解析歌词失败")
	}
	return domain.CatalogResult{Raw: raw, Lyrics: &domain.CatalogLyrics{Lyric: resp.LRC.Lyric, TLyric: resp.TLRC.Lyric}}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int, cookie string) (domain.CatalogResult, error) {
	if size <= 0 {
		size = 400
	}
	pic := ""
	if detail, err := a.song(ctx, id, cookie); err == nil && len(detail.Items) > 0 {
		pic = detail.Items[0].Pic
		if i := strings.IndexByte(pic, '?'); i > 0 {
			pic = pic[:i]
		}
	}
	if pic == "" {
		pic = "https://p3.music.126.net/" + encryptID(id) + "/" + id + ".jpg"
	}
	return domain.CatalogResult{Picture: &domain.CatalogPicture{URL: fmt.Sprintf("%s?param=%dx%d", pic, size, size)}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func decodeSongs(raw []byte, field string) (domain.CatalogResult, error) {
	var envelope map[string]any
	if err := httpx.JSON(raw, &envelope); err != nil {
		return domain.CatalogResult{Raw: raw}, domain.WrapCatalogError(domain.CatalogUpstream, domain.Netease, err, "解析歌曲失败")
	}
	items := []domain.CatalogItem{}
	if list, ok := envelope[field].([]any); ok {
		for _, entry := range list {
			if m, ok := entry.(map[string]any); ok {
				if item, ok := itemFrom(m); ok {
					items = append(items, item)
				}
			}
		}
	}
	return domain.CatalogResult{Raw: raw, Items: items}, nil
}

func itemsFrom(rawList []map[string]any) []domain.CatalogItem {
	out := make([]domain.CatalogItem, 0, len(rawList))
	for _, song := range rawList {
		if item, ok := itemFrom(song); ok {
			out = append(out, item)
		}
	}
	return out
}

func itemFrom(song map[string]any) (domain.CatalogItem, bool) {
	id := scalar(song["id"])
	if id == "" {
		return domain.CatalogItem{}, false
	}
	item := domain.CatalogItem{
		ID: id, Name: scalar(song["name"]), Source: domain.Netease,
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
