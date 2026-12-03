// Package kugouapi 是 KuGouMusicApi sidecar 的客户端。
//
// 与 qqapi 同样的定位：把 sidecar 的真实响应归一化成曲库层的 catalog.Item。
// 字段名全部来自实测（不是猜）：
//
//	/search?keywords=&pagesize=      → data.lists[]{SongName,FileHash,HQFileHash,
//	                                    AlbumID,AlbumName,SingerName,Duration,Image,Privilege}
//	/album/songs?id=                 → data.songs[]{base{audio_name,album_audio_id},
//	                                    audio_info{hash,hash_320,duration_320},album_info{album_name,cover}}
//	/search/lyric?hash=              → candidates[]{id,accesskey}
//	/lyric?id=&accesskey=&decode=1   → content(base64)
//	/song/url?hash=&album_audio_id=  → 匿名 20028「本次请求需要验证」
//	/user/playlist                   → 需要登录 cookie
package kugouapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/httpx"
	"github.com/heihei783/saku_music/internal/music"
)

// Client 是酷狗 sidecar 的最小客户端。
type Client struct {
	baseURL string
	client  *http.Client
}

// New 构造。
func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  httpx.NewClient(timeout),
	}
}

// Enabled 报告是否配置了 sidecar。
func (c *Client) Enabled() bool { return c != nil && c.baseURL != "" }

func (c *Client) get(ctx context.Context, path string, query url.Values, cookie string) ([]byte, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("_t", strconv.FormatInt(time.Now().UnixNano(), 10))
	headers := map[string]string{}
	if strings.TrimSpace(cookie) != "" {
		headers["Cookie"] = strings.TrimSpace(cookie)
		query.Set("cookie", cookie)
	}
	return httpx.Do(ctx, c.client, httpx.Request{
		Method: http.MethodGet, URL: c.baseURL + path, Query: query, Headers: headers,
	})
}

/* --------------------------------------------------------------- search */

type searchItem struct {
	SongName   string `json:"SongName"`
	FileHash   string `json:"FileHash"`
	HQFileHash string `json:"HQFileHash"`
	SQFileHash string `json:"SQFileHash"`
	AlbumID    any    `json:"AlbumID"`
	AlbumName  string `json:"AlbumName"`
	SingerName string `json:"SingerName"`
	Duration   int64  `json:"Duration"`
	Bitrate    int    `json:"Bitrate"`
	HQBitrate  int    `json:"HQBitrate"`
	Privilege  int    `json:"Privilege"`
	Image      string `json:"Image"`
	AlbumImage string `json:"AlbumImage"`
	MixSongID  any    `json:"MixSongID"`
	PayType    int    `json:"PayType"`
}

func (s searchItem) hash() string {
	if s.FileHash != "" {
		return s.FileHash
	}
	if s.HQFileHash != "" {
		return s.HQFileHash
	}
	return s.SQFileHash
}

func (s searchItem) cover() string {
	raw := firstNonEmpty(s.AlbumImage, s.Image)
	return strings.ReplaceAll(raw, "{size}", "400")
}

// Search 调 /search（匿名可用）。
func (c *Client) Search(ctx context.Context, keyword string, page, limit int, cookie string) ([]catalog.Item, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 30
	}
	raw, err := c.get(ctx, "/search", url.Values{
		"keywords": {keyword}, "type": {"song"},
		"page": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(limit)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	var resp struct {
		Status int `json:"status"`
		Data   struct {
			Lists []searchItem `json:"lists"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, err
	}
	items := make([]catalog.Item, 0, len(resp.Data.Lists))
	for _, song := range resp.Data.Lists {
		hash := song.hash()
		if hash == "" || song.SongName == "" {
			continue
		}
		item := catalog.Item{
			ID: hash, Name: song.SongName, Album: song.AlbumName,
			PicID: scalar(song.AlbumID), URLID: hash, LyricID: hash,
			Source: catalog.Kugou, Pic: song.cover(),
			DurationMS: song.Duration * 1000,
		}
		if song.SingerName != "" {
			item.Artists = strings.Split(song.SingerName, "、")
			if len(item.Artists) == 1 {
				item.Artists = strings.Split(song.SingerName, "/")
			}
		}
		items = append(items, item)
	}
	return items, nil
}

/* ------------------------------------------------------------- 专辑曲目 */

type albumSong struct {
	Base struct {
		AudioName    string `json:"audio_name"`
		AuthorName   string `json:"author_name"`
		AlbumID      any    `json:"album_id"`
		AlbumAudioID any    `json:"album_audio_id"`
	} `json:"base"`
	Audio struct {
		Hash        string `json:"hash"`
		Hash320     string `json:"hash_320"`
		Duration320 int64  `json:"duration_320"`
		Duration    int64  `json:"duration"`
	} `json:"audio_info"`
	Album struct {
		AlbumName string `json:"album_name"`
		Cover     string `json:"cover"`
	} `json:"album_info"`
}

// AlbumSongs 调 /album/songs（匿名可用）。
func (c *Client) AlbumSongs(ctx context.Context, albumID string, page, limit int) ([]catalog.Item, string, error) {
	if limit <= 0 {
		limit = 50
	}
	if page <= 0 {
		page = 1
	}
	raw, err := c.get(ctx, "/album/songs", url.Values{
		"id": {albumID}, "page": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(limit)},
	}, "")
	if err != nil && len(raw) == 0 {
		return nil, "", err
	}
	var resp struct {
		Data struct {
			Songs []albumSong `json:"songs"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, "", err
	}
	items := make([]catalog.Item, 0, len(resp.Data.Songs))
	albumName := ""
	for _, song := range resp.Data.Songs {
		hash := firstNonEmpty(song.Audio.Hash320, song.Audio.Hash)
		if hash == "" {
			continue
		}
		if albumName == "" {
			albumName = song.Album.AlbumName
		}
		duration := song.Audio.Duration320
		if duration == 0 {
			duration = song.Audio.Duration
		}
		items = append(items, catalog.Item{
			ID: hash, Name: song.Base.AudioName, Album: song.Album.AlbumName,
			Artists: []string{song.Base.AuthorName}, PicID: albumID,
			URLID: hash, LyricID: hash, Source: catalog.Kugou,
			Pic: strings.ReplaceAll(song.Album.Cover, "{size}", "400"),
			// 酷狗的 duration_* 是毫秒。
			DurationMS: duration,
		})
	}
	return items, albumName, nil
}

/* ------------------------------------------------------------- 歌手曲目 */

// ArtistSongs 调 /artist/audios（匿名可用）。
func (c *Client) ArtistSongs(ctx context.Context, artistID string, page, limit int, cookie string) ([]catalog.Item, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 30
	}
	raw, err := c.get(ctx, "/artist/audios", url.Values{
		"id":       {artistID},
		"page":     {strconv.Itoa(page)},
		"pagesize": {strconv.Itoa(limit)},
		"sort":     {"hot"},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	var resp struct {
		Data []struct {
			AudioID    any    `json:"audio_id"`
			AudioName  string `json:"audio_name"`
			AuthorName string `json:"author_name"`
			AlbumName  string `json:"album_name"`
			AlbumID    any    `json:"album_id"`
			Hash       string `json:"hash"`
			Hash320    string `json:"hash_320"`
			Duration   int64  `json:"timelength"`
			Cover      string `json:"trans_param_union_cover"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, err
	}
	items := make([]catalog.Item, 0, len(resp.Data))
	for _, s := range resp.Data {
		hash := firstNonEmpty(s.Hash320, s.Hash)
		if hash == "" || s.AudioName == "" {
			continue
		}
		var artists []string
		for _, part := range strings.Split(s.AuthorName, "、") {
			if p := strings.TrimSpace(part); p != "" {
				artists = append(artists, p)
			}
		}
		items = append(items, catalog.Item{
			ID:         hash,
			Name:       s.AudioName,
			Album:      s.AlbumName,
			Artists:    artists,
			PicID:      scalar(s.AlbumID),
			URLID:      hash,
			LyricID:    hash,
			Source:     catalog.Kugou,
			Pic:        strings.ReplaceAll(s.Cover, "{size}", "400"),
			DurationMS: s.Duration,
		})
	}
	return items, nil
}

/* ----------------------------------------------------------------- 歌词 */

// Lyric 走 /search/lyric → /lyric（content 是 base64）。
func (c *Client) Lyric(ctx context.Context, hash string) (string, bool, error) {
	raw, err := c.get(ctx, "/search/lyric", url.Values{"hash": {hash}}, "")
	if err != nil && len(raw) == 0 {
		return "", false, err
	}
	var search struct {
		Candidates []struct {
			ID        any    `json:"id"`
			AccessKey string `json:"accesskey"`
		} `json:"candidates"`
	}
	if err := httpx.JSON(raw, &search); err != nil {
		return "", false, err
	}
	if len(search.Candidates) == 0 {
		return "", false, nil
	}
	best := search.Candidates[0]
	download, err := c.get(ctx, "/lyric", url.Values{
		"id": {scalar(best.ID)}, "accesskey": {best.AccessKey},
		"decode": {"1"}, "fmt": {"lrc"},
	}, "")
	if err != nil && len(download) == 0 {
		return "", false, err
	}
	var lyric struct {
		Content     string `json:"content"`
		Decoded     string `json:"decodeContent"`
		ContentType int    `json:"contenttype"`
	}
	if err := httpx.JSON(download, &lyric); err != nil {
		return "", false, err
	}
	if lyric.Decoded != "" {
		return strings.TrimPrefix(lyric.Decoded, "\ufeff"), true, nil
	}
	text := lyric.Content
	if decoded, err := base64.StdEncoding.DecodeString(text); err == nil {
		text = string(decoded)
	}
	text = strings.TrimPrefix(text, "\ufeff")
	return text, strings.TrimSpace(text) != "", nil
}

/* ------------------------------------------------------------- 播放地址 */

// SongURL 调 /song/url（默认 320kbps）。
func (c *Client) SongURL(ctx context.Context, hash, albumAudioID, cookie string) (string, error) {
	return c.SongURLWithQuality(ctx, hash, albumAudioID, cookie, 320)
}

// SongURLWithQuality 调 /song/url，按 br 选择音质档位（128 / 320 / flac）。
// 匿名会被风控（20028「本次请求需要验证」），有登录 cookie 才有完整地址。
func (c *Client) SongURLWithQuality(ctx context.Context, hash, albumAudioID, cookie string, br int) (string, error) {
	query := url.Values{"hash": {strings.ToLower(hash)}}
	if albumAudioID != "" && albumAudioID != "0" {
		query.Set("album_audio_id", albumAudioID)
	}
	if br >= 999 {
		query.Set("quality", "flac")
	} else if br >= 320 {
		query.Set("quality", "320")
	} else if br > 0 {
		query.Set("quality", "128")
	}
	raw, err := c.get(ctx, "/song/url", query, cookie)
	if err != nil && len(raw) == 0 {
		return "", err
	}
	var resp struct {
		Status int    `json:"status"`
		Error  string `json:"error"`
		URL    any    `json:"url"`
		Data   struct {
			URL any `json:"url"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return "", err
	}
	if link := firstURL(resp.URL); link != "" {
		return link, nil
	}
	if link := firstURL(resp.Data.URL); link != "" {
		return link, nil
	}
	if resp.Error != "" {
		return "", &UpstreamError{Message: resp.Error}
	}
	return "", nil
}

// UpstreamError 是 sidecar 明确回报的业务错误（例如"需要验证"）。
type UpstreamError struct{ Message string }

func (e *UpstreamError) Error() string { return e.Message }

// firstURL 兼容 url 为字符串或字符串数组两种形状。
func firstURL(v any) string {
	switch value := v.(type) {
	case string:
		return strings.TrimSpace(value)
	case []any:
		for _, entry := range value {
			if text, ok := entry.(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

/* --------------------------------------------------------- 用户歌单 */

// UserPlaylists 调 /user/playlist（需要登录 cookie）。
func (c *Client) UserPlaylists(ctx context.Context, cookie string) ([]music.PlaylistRef, error) {
	raw, err := c.get(ctx, "/user/playlist", url.Values{"page": {"1"}, "pagesize": {"100"}}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	var resp struct {
		Data struct {
			Info []struct {
				GlobalCollectionID string `json:"global_collection_id"`
				SpecialName        string `json:"specialname"`
				Name               string `json:"name"`
				Cover              string `json:"cover"`
				SongCount          int    `json:"song_count"`
				ListCreateUsername string `json:"list_create_username"`
			} `json:"info"`
			Lists []struct {
				GlobalCollectionID string `json:"global_collection_id"`
				SpecialName        string `json:"specialname"`
				Name               string `json:"name"`
				Cover              string `json:"cover"`
				SongCount          int    `json:"song_count"`
			} `json:"lists"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, err
	}
	entries := resp.Data.Info
	if len(entries) == 0 {
		for _, item := range resp.Data.Lists {
			entries = append(entries, struct {
				GlobalCollectionID string `json:"global_collection_id"`
				SpecialName        string `json:"specialname"`
				Name               string `json:"name"`
				Cover              string `json:"cover"`
				SongCount          int    `json:"song_count"`
				ListCreateUsername string `json:"list_create_username"`
			}{item.GlobalCollectionID, item.SpecialName, item.Name, item.Cover, item.SongCount, ""})
		}
	}
	out := make([]music.PlaylistRef, 0, len(entries))
	for _, entry := range entries {
		if entry.GlobalCollectionID == "" {
			continue
		}
		out = append(out, music.PlaylistRef{
			ID:         entry.GlobalCollectionID,
			Name:       firstNonEmpty(entry.SpecialName, entry.Name),
			CoverURL:   strings.ReplaceAll(entry.Cover, "{size}", "400"),
			TrackCount: entry.SongCount,
			Creator:    entry.ListCreateUsername,
		})
	}
	return out, nil
}

/* ---------------------------------------------------------------- 工具 */

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func scalar(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return strconv.FormatInt(int64(value), 10)
	case int64:
		return strconv.FormatInt(value, 10)
	case int:
		return strconv.Itoa(value)
	default:
		return ""
	}
}
