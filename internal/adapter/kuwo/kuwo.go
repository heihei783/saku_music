// Package kuwo 实现酷我音乐（Meting 的 kuwo 适配）。
//
// 酷我 www/api/www 接口需要 kw_token + csrf，无登录基本 403，因此这里用
// 实测可用的入口：搜索走 www.kuwo.cn/search/searchMusicBykeyWord，详情/歌词走
// m.kuwo.cn/newh5/singles/songinfoandlrc，播放走 antiserver.kuwo.cn。
// 专辑/歌手/歌单只有 token 接口，显式声明不支持。
package kuwo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/httpx"
)

var (
	_ catalog.Adapter = (*Adapter)(nil)

	musicRIDPattern = regexp.MustCompile(`(?i)^mus?ic_?`)
	coverSize       = regexp.MustCompile(`/albumcover/\d+/`)
)

// Adapter 是酷我平台实现。
type Adapter struct{ client *http.Client }

// New 构造适配器。
func New(client *http.Client) *Adapter {
	if client == nil {
		client = httpx.NewClient(0)
	}
	return &Adapter{client: client}
}

// Platform 实现 catalog.Adapter。
func (a *Adapter) Platform() catalog.Platform { return catalog.Kuwo }

// Capabilities 酷我只公开了部分能力。
func (a *Adapter) Capabilities() catalog.Capabilities {
	return catalog.Capabilities{
		catalog.KindSearch: true, catalog.KindSong: true, catalog.KindURL: true,
		catalog.KindLyric: true, catalog.KindPic: true,
	}
}

func (a *Adapter) headers() map[string]string {
	return map[string]string{
		"Referer": "https://www.kuwo.cn/",
		"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/117.0.0.0 Safari/537.36 Edg/117.0.2045.47",
	}
}

func (a *Adapter) get(ctx context.Context, target string, query url.Values) ([]byte, error) {
	return httpx.Do(ctx, a.client, httpx.Request{Method: http.MethodGet, URL: target, Query: query, Headers: a.headers()})
}

func (a *Adapter) fail(err error, action string) error {
	return catalog.Wrap(catalog.CodeUpstream, catalog.Kuwo, err, "%s", action)
}

/* ---------------------------------------------------------------- search */

// Search 实现 catalog.Adapter。
func (a *Adapter) Search(ctx context.Context, keyword string, opt catalog.Options) (catalog.Result, error) {
	page := opt.Page
	if page <= 0 {
		page = 1
	}
	raw, err := a.get(ctx, "https://www.kuwo.cn/search/searchMusicBykeyWord", url.Values{
		"all": {keyword}, "pn": {fmt.Sprint(page - 1)}, "rn": {fmt.Sprint(opt.Limit)},
		"vipver": {"1"}, "client": {"kt"}, "ft": {"music"}, "cluster": {"0"},
		"strategy": {"2012"}, "encoding": {"utf8"}, "rformat": {"json"}, "mobi": {"1"},
		"issubtitle": {"1"}, "show_copyright_off": {"1"},
	})
	if err == nil {
		var resp struct {
			AbsList []map[string]any `json:"abslist"`
		}
		if httpx.JSON(raw, &resp) == nil && len(resp.AbsList) > 0 {
			return catalog.Result{Raw: raw, Items: itemsFrom(resp.AbsList)}, nil
		}
	}

	// 老接口兜底：返回 Python repr 风格的单引号“JSON”。
	legacy, legacyErr := a.get(ctx, "http://search.kuwo.cn/r.s", url.Values{
		"all": {keyword}, "ft": {"music"}, "itemset": {"web_2013"}, "client": {"kt"},
		"pn": {fmt.Sprint(page - 1)}, "rn": {fmt.Sprint(opt.Limit)},
		"rformat": {"json"}, "encoding": {"utf8"},
	})
	if legacyErr != nil {
		if err != nil {
			return catalog.Result{Raw: raw}, a.fail(err, "搜索失败")
		}
		return catalog.Result{Raw: legacy}, a.fail(legacyErr, "搜索失败")
	}
	if items := parseLegacy(legacy); len(items) > 0 {
		return catalog.Result{Raw: legacy, Items: items}, nil
	}
	return catalog.Result{Raw: raw}, nil
}

/* ----------------------------------------------------------------- fetch */

// Fetch 实现 catalog.Adapter。
func (a *Adapter) Fetch(ctx context.Context, kind catalog.Kind, id string, opt catalog.Options) (catalog.Result, error) {
	switch kind {
	case catalog.KindSong:
		return a.song(ctx, id)
	case catalog.KindURL:
		return a.mediaURL(ctx, id)
	case catalog.KindLyric:
		return a.lyric(ctx, id)
	case catalog.KindPic:
		return a.pic(ctx, id, opt.Size)
	default:
		return catalog.Result{}, catalog.Unsupported(catalog.Kuwo, kind)
	}
}

func (a *Adapter) song(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://m.kuwo.cn/newh5/singles/songinfoandlrc", url.Values{
		"musicId": {rid(id)}, "httpsStatus": {"1"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌曲失败")
	}
	var resp struct {
		Data struct {
			SongInfo map[string]any `json:"songinfo"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "解析歌曲失败")
	}
	if item, ok := itemFrom(resp.Data.SongInfo); ok {
		return catalog.Result{Raw: raw, Items: []catalog.Item{item}}, nil
	}
	return catalog.Result{Raw: raw}, nil
}

func (a *Adapter) mediaURL(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://antiserver.kuwo.cn/anti.s", url.Values{
		"format": {"mp3"}, "rid": {"MUSIC_" + rid(id)}, "response": {"url"}, "type": {"convert_url3"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取播放地址失败")
	}
	media := &catalog.Media{BR: -1}
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, "http") {
		media = &catalog.Media{URL: text, BR: 128}
	} else {
		var resp struct {
			Data struct {
				URL string `json:"url"`
			} `json:"data"`
			URL string `json:"url"`
		}
		if httpx.JSON(raw, &resp) == nil {
			switch {
			case resp.Data.URL != "":
				media = &catalog.Media{URL: resp.Data.URL, BR: 128}
			case resp.URL != "":
				media = &catalog.Media{URL: resp.URL, BR: 128}
			}
		}
	}
	return catalog.Result{Raw: raw, Media: media}, nil
}

func (a *Adapter) lyric(ctx context.Context, id string) (catalog.Result, error) {
	raw, err := a.get(ctx, "https://m.kuwo.cn/newh5/singles/songinfoandlrc", url.Values{
		"musicId": {rid(id)}, "httpsStatus": {"1"},
	})
	if err != nil {
		return catalog.Result{Raw: raw}, a.fail(err, "读取歌词失败")
	}
	var resp struct {
		Data struct {
			LRClist []struct {
				Time      any    `json:"time"`
				LineLyric string `json:"lineLyric"`
			} `json:"lrclist"`
		} `json:"data"`
	}
	lyric := &catalog.Lyrics{}
	if httpx.JSON(raw, &resp) == nil {
		var sb strings.Builder
		for _, line := range resp.Data.LRClist {
			seconds, err := strconv.ParseFloat(strings.TrimSpace(scalar(line.Time)), 64)
			if err != nil {
				continue
			}
			centis := int(seconds*100 + 0.5)
			sb.WriteString(fmt.Sprintf("[%02d:%02d.%02d]%s\n",
				centis/6000, (centis/100)%60, centis%100, line.LineLyric))
		}
		lyric.Lyric = sb.String()
	}
	return catalog.Result{Raw: raw, Lyrics: lyric}, nil
}

func (a *Adapter) pic(ctx context.Context, id string, size int) (catalog.Result, error) {
	if size <= 0 {
		size = 400
	}
	pic := ""
	if detail, err := a.song(ctx, id); err == nil && len(detail.Raw) > 0 {
		var resp struct {
			Data struct {
				SongInfo map[string]any `json:"songinfo"`
			} `json:"data"`
		}
		if httpx.JSON(detail.Raw, &resp) == nil {
			pic = firstNonEmpty(scalar(resp.Data.SongInfo["pic"]), scalar(resp.Data.SongInfo["albumpic"]))
		}
	}
	if pic != "" {
		pic = coverSize.ReplaceAllString(pic, "/albumcover/"+fmt.Sprint(size)+"/")
	}
	return catalog.Result{Picture: &catalog.Picture{URL: pic}}, nil
}

/* ---------------------------------------------------------------- 归一化 */

func rid(id string) string {
	return musicRIDPattern.ReplaceAllString(strings.TrimSpace(id), "")
}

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
	if data == nil {
		return catalog.Item{}, false
	}
	if nested, ok := data["data"].(map[string]any); ok {
		data = nested
	}
	var id, name, artist, album string
	switch {
	case data["MUSICRID"] != nil:
		id = rid(scalar(data["MUSICRID"]))
		name = firstNonEmpty(scalar(data["SONGNAME"]), scalar(data["NAME"]), scalar(data["songName"]))
		artist = scalar(data["ARTIST"])
		album = scalar(data["ALBUM"])
	case data["rid"] != nil || data["id"] != nil:
		id = rid(firstNonEmpty(scalar(data["rid"]), scalar(data["id"])))
		name = firstNonEmpty(scalar(data["name"]), scalar(data["songName"]))
		artist = scalar(data["artist"])
		album = scalar(data["album"])
	default:
		return catalog.Item{}, false
	}
	if id == "" {
		return catalog.Item{}, false
	}
	artists := []string{}
	if artist != "" {
		for _, part := range strings.Split(artist, "&") {
			if p := strings.TrimSpace(strings.ReplaceAll(part, "\u00a0", " ")); p != "" {
				artists = append(artists, p)
			}
		}
	}
	item := catalog.Item{
		ID: id, Name: strings.ReplaceAll(name, "\u00a0", " "), Artists: artists,
		Album: strings.ReplaceAll(album, "\u00a0", " "),
		PicID: id, URLID: id, LyricID: id, Source: catalog.Kuwo,
		DurationMS: secondsAt(data),
	}
	pic := firstNonEmpty(scalar(data["pic"]), scalar(data["albumpic"]), coverFromSearch(data))
	if pic != "" {
		item.Pic = coverSize.ReplaceAllString(pic, "/albumcover/300/")
	}
	return item, true
}

// coverFromSearch 把搜索接口里的相对封面路径补成完整地址。
func coverFromSearch(data map[string]any) string {
	short := scalar(data["web_albumpic_short"])
	if short == "" {
		return ""
	}
	if i := strings.IndexByte(short, '/'); i >= 0 {
		short = short[i+1:]
	}
	return "https://img1.kuwo.cn/star/albumcover/300/" + short
}

// parseLegacy 解析 search.kuwo.cn/r.s 的 Python repr 风格响应。
func parseLegacy(raw []byte) []catalog.Item {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "'", `"`)
	text = strings.ReplaceAll(text, "&nbsp;", " ")
	var resp struct {
		AbsList []map[string]any `json:"abslist"`
	}
	if httpx.JSON([]byte(text), &resp) != nil {
		return nil
	}
	return itemsFrom(resp.AbsList)
}

// secondsAt 把酷我的 duration（秒）换算成毫秒。
func secondsAt(data map[string]any) int64 {
	for _, key := range []string{"DURATION", "duration", "songTimeMinutes"} {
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
