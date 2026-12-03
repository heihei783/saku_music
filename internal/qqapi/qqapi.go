// Package qqapi 是 @yakult-green-tea/qq-music-api sidecar 的客户端。
//
// 为什么需要它：QQ 的公开网页接口只能搜索，播放地址与个人库都要求登录态
// （vkey 匿名回 104009 invalidq，trackercdn 之外的个人接口一律 401）。
// sidecar 维护了完整的 ptlogin/OAuth/musicu 链路，这里只做"带 cookie 调用 + 归一化"。
package qqapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/httpx"
	"github.com/heihei783/saku_music/internal/music"
)

// Client 是 QQ sidecar 的最小客户端。
type Client struct {
	baseURL string
	client  *http.Client
}

// New 构造。baseURL 为空表示没有 sidecar（调用方应自行降级）。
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
	headers := map[string]string{}
	if strings.TrimSpace(cookie) != "" {
		headers["Cookie"] = strings.TrimSpace(cookie)
	}
	// sidecar 也认 ?cookie=，两条通道一起给，避免它只读其一。
	if cookie != "" {
		query.Set("cookie", cookie)
	}
	query.Set("_t", strconv.FormatInt(time.Now().UnixNano(), 10))
	return httpx.Do(ctx, c.client, httpx.Request{
		Method: http.MethodGet, URL: c.baseURL + path, Query: query, Headers: headers,
	})
}

func (c *Client) post(ctx context.Context, path string, body []byte, cookie string) ([]byte, error) {
	headers := map[string]string{"Content-Type": "application/json"}
	if strings.TrimSpace(cookie) != "" {
		headers["Cookie"] = strings.TrimSpace(cookie)
	}
	return httpx.Do(ctx, c.client, httpx.Request{
		Method: http.MethodPost, URL: c.baseURL + path, Body: body, Headers: headers,
	})
}

// songItem 兼容 QQ 上游几种不同的 song 形状。
type songItem struct {
	Mid      string `json:"mid"`
	SongMid  string `json:"songmid"`
	ID       any    `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	SongName string `json:"songname"`
	Interval int64  `json:"interval"`
	Singer   []struct {
		Name string `json:"name"`
		Mid  string `json:"mid"`
	} `json:"singer"`
	SingerName string `json:"singername"`
	Album      struct {
		Mid  string `json:"mid"`
		Name string `json:"name"`
	} `json:"album"`
	AlbumMid  string `json:"albummid"`
	AlbumName string `json:"albumname"`
	Fee       int    `json:"fee"`
	Pay       struct {
		PayPlay int `json:"pay_play"`
	} `json:"pay"`
}

func (s songItem) mid() string {
	return firstNonEmpty(s.Mid, s.SongMid)
}

func (s songItem) title() string {
	return firstNonEmpty(s.Name, s.Title, s.SongName)
}

func (s songItem) albumMid() string {
	return firstNonEmpty(s.Album.Mid, s.AlbumMid)
}

func (s songItem) albumName() string {
	return firstNonEmpty(s.Album.Name, s.AlbumName)
}

// Track 把上游 song 归一化成 music.Track。
func (s songItem) track() music.Track {
	fee := s.Fee
	if fee == 0 && s.Pay.PayPlay == 1 {
		fee = 1
	}
	track := music.Track{
		Provider: "tencent",
		ID:       s.mid(),
		Title:    s.title(),
		Album:    music.AlbumRef{ID: s.albumMid(), Name: s.albumName()},
		Fee:      fee,
	}
	if s.Interval > 0 {
		track.DurationMS = s.Interval * 1000
	}
	for _, singer := range s.Singer {
		if singer.Name != "" {
			track.Artists = append(track.Artists, music.Artist{Name: singer.Name, ID: singer.Mid})
		}
	}
	if len(track.Artists) == 0 && s.SingerName != "" {
		track.Artists = append(track.Artists, music.Artist{Name: s.SingerName})
	}
	if mid := s.albumMid(); mid != "" {
		track.Album.CoverURL = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + mid + ".jpg"
	}
	track.Playable = fee == 0 || fee == 8
	return track
}

// LikedSongs 拉"我喜欢"。
func (c *Client) LikedSongs(ctx context.Context, cookie string, limit, offset int) (music.TrackPage, error) {
	if limit <= 0 {
		limit = 50
	}
	raw, err := c.get(ctx, "/user/liked-songs", url.Values{
		"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return music.TrackPage{}, err
	}
	var resp struct {
		Code    int        `json:"code"`
		Message string     `json:"message"`
		Total   int        `json:"total"`
		More    bool       `json:"more"`
		Songs   []songItem `json:"songs"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return music.TrackPage{}, err
	}
	if resp.Code == 401 {
		return music.TrackPage{}, music.ErrUnauthorized("QQ 音乐登录已失效").WithProvider("tencent")
	}
	page := music.TrackPage{
		Provider: "tencent", Kind: "liked", Limit: limit, Offset: offset,
		Total: resp.Total, HasMore: resp.More, FetchedAt: time.Now(),
	}
	for _, song := range resp.Songs {
		if track := song.track(); track.ID != "" {
			page.Tracks = append(page.Tracks, track)
		}
	}
	return page, nil
}

// Logout 让 sidecar 清掉这个登录会话（它现在是加密落盘的，不清就会在重启后复活）。
func (c *Client) Logout(ctx context.Context, cookie string) error {
	_, err := c.get(ctx, "/logout", url.Values{"_t": {strconv.FormatInt(time.Now().UnixNano(), 10)}}, cookie)
	return err
}

// PlaylistItem 兼容 QQ 的歌单形状。
//
// 这个 sidecar 的 /user/playlist 直接把上游 v_playlist 原样透出，字段是
// tid / dirName / dirPicUrl / songNum / nick（自建歌单），收藏歌单则是
// dissid / dissname / logo / song_cnt。两套都认，否则列表会渲染成"空名字 + 0 首"。
type PlaylistItem struct {
	// 标识：tid（自建）优先，其它为兼容旧版/收藏歌单
	TID     any `json:"tid"`
	DissID  any `json:"dissid"`
	DirID   any `json:"dirid"`
	DirId   any `json:"dirId"`
	ID      any `json:"id"`
	DissID2 any `json:"dissId"`

	// 名称
	DirName  string `json:"dirName"`
	DissName string `json:"dissname"`
	Name     string `json:"name"`
	Title    string `json:"title"`

	// 封面：这个 sidecar 把封面统一放在 bigpicUrl / picUrl（自建与收藏都用这组名字），
	// 早期上游的 dirPicUrl / logo 作为兜底。
	BigPicURL      string `json:"bigpicUrl"`
	BigPicURL2     string `json:"bigPicUrl"`
	PicURL         string `json:"picUrl"`
	Picurl         string `json:"picurl"`
	CoverURLMiddle string `json:"coverUrlMiddle"`
	ImgURL         string `json:"imgurl"`
	DirPicURL      string `json:"dirPicUrl"`
	Logo           string `json:"logo"`
	Cover          string `json:"cover"`
	CoverURL       string `json:"coverUrl"`

	// 曲目数
	SongNum   int `json:"songNum"`
	SongCnt   int `json:"songCnt"`
	SongCount int `json:"song_cnt"`
	Songcnt   int `json:"songcnt"`
	Total     int `json:"total"`

	// 创建者
	Nick      string `json:"nick"`
	Nickname  string `json:"nickname"`
	Creator   string `json:"creator"`
	ListUname string `json:"list_create_username"`
}

// Playlists 拉用户歌单（自建 + 收藏）。
func (c *Client) Playlists(ctx context.Context, cookie string) ([]music.PlaylistRef, error) {
	raw, err := c.get(ctx, "/user/playlist", url.Values{}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	var resp struct {
		Code     int            `json:"code"`
		Playlist []PlaylistItem `json:"playlist"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, err
	}
	out := make([]music.PlaylistRef, 0, len(resp.Playlist))
	for _, item := range resp.Playlist {
		id := firstNonEmpty(scalar(item.TID), scalar(item.DissID), scalar(item.ID),
			scalar(item.DirID), scalar(item.DirId), scalar(item.DissID2))
		if id == "" {
			continue
		}
		count := item.SongNum
		if count == 0 {
			count = firstNonZero(item.SongCnt, item.SongCount, item.Songcnt, item.Total)
		}
		out = append(out, music.PlaylistRef{
			ID:   id,
			Name: firstNonEmpty(item.DirName, item.DissName, item.Name, item.Title),
			CoverURL: firstNonEmpty(item.BigPicURL, item.BigPicURL2, item.PicURL, item.Picurl,
				item.CoverURLMiddle, item.ImgURL, item.DirPicURL, item.Logo, item.Cover, item.CoverURL),
			TrackCount: count,
			Creator:    firstNonEmpty(item.Nick, item.Nickname, item.Creator, item.ListUname),
		})
	}
	return out, nil
}

// PlaylistTracks 拉歌单曲目。
func (c *Client) PlaylistTracks(ctx context.Context, cookie, id string, limit, offset int) (music.PlaylistDetail, error) {
	// /user/playlist/tracks 是**写**接口（POST，加/删歌），读要用 /user/playlist-detail。
	raw, err := c.get(ctx, "/user/playlist-detail", url.Values{
		"tid": {id}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return music.PlaylistDetail{}, err
	}
	var resp struct {
		Code  int        `json:"code"`
		Total int        `json:"total"`
		More  bool       `json:"more"`
		Songs []songItem `json:"songs"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return music.PlaylistDetail{}, err
	}
	if resp.Code == 401 {
		return music.PlaylistDetail{}, music.ErrUnauthorized("QQ 音乐登录已失效").WithProvider("tencent")
	}
	detail := music.PlaylistDetail{
		Provider: "tencent",
		Playlist: music.PlaylistRef{ID: id},
		Total:    resp.Total, Limit: limit, Offset: offset,
		HasMore: resp.More, FetchedAt: time.Now(),
	}
	for _, song := range resp.Songs {
		if track := song.track(); track.ID != "" {
			detail.Tracks = append(detail.Tracks, track)
		}
	}
	return detail, nil
}

// SongURL 取播放地址（/getMusicPlay 带登录态）。
func (c *Client) SongURL(ctx context.Context, cookie, mid string) (string, error) {
	raw, err := c.get(ctx, "/getMusicPlay/"+url.PathEscape(mid), url.Values{}, cookie)
	if err != nil && len(raw) == 0 {
		return "", err
	}
	var resp struct {
		Data struct {
			PlayURL map[string]struct {
				URL   string `json:"url"`
				Error any    `json:"error"`
			} `json:"playUrl"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return "", err
	}
	for _, entry := range resp.Data.PlayURL {
		if strings.TrimSpace(entry.URL) != "" {
			return entry.URL, nil
		}
	}
	return "", nil
}

// LikeSong 收藏或取消收藏一首 QQ 音乐曲目（POST /song/like）。
// 上游要求同时传数字 id 和 mid，因此先查一次 /getSongInfo/{mid} 拿数字 id。
func (c *Client) LikeSong(ctx context.Context, cookie, mid string, liked bool) error {
	rawInfo, err := c.get(ctx, "/getSongInfo/"+url.PathEscape(mid), url.Values{}, cookie)
	if err != nil && len(rawInfo) == 0 {
		return err
	}
	var infoResp struct {
		Response struct {
			SongInfo struct {
				Data struct {
					TrackInfo struct {
						ID  int64  `json:"id"`
						Mid string `json:"mid"`
					} `json:"track_info"`
				} `json:"data"`
			} `json:"songinfo"`
		} `json:"response"`
	}
	if err := httpx.JSON(rawInfo, &infoResp); err != nil {
		return err
	}
	ti := infoResp.Response.SongInfo.Data.TrackInfo
	if ti.ID <= 0 || ti.Mid == "" {
		return music.NewError(http.StatusNotFound, music.CodeNotFound, "未找到该 QQ 音乐曲目").WithProvider("tencent")
	}
	body, err := httpx.MarshalNoEscape(map[string]any{
		"song":  map[string]any{"id": ti.ID, "mid": ti.Mid, "type": 0},
		"liked": liked,
	})
	if err != nil {
		return err
	}
	raw, err := c.post(ctx, "/song/like", body, cookie)
	if err != nil && len(raw) == 0 {
		return err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := httpx.JSON(raw, &resp); err == nil {
		if resp.Code == 401 {
			return music.ErrUnauthorized("QQ 音乐登录已失效").WithProvider("tencent")
		}
		if resp.Code != 0 && resp.Code != 200 {
			return music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "QQ 音乐收藏失败：%s", resp.Message).WithProvider("tencent")
		}
	}
	return err
}

// ToplistSongs 读 QQ 音乐排行榜曲目（/recommend/toplist）。
func (c *Client) ToplistSongs(ctx context.Context, topID string, limit, offset int) (music.PlaylistDetail, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	raw, err := c.get(ctx, "/recommend/toplist", url.Values{
		"id": {topID}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)},
	}, "")
	if err != nil && len(raw) == 0 {
		return music.PlaylistDetail{}, err
	}
	var resp struct {
		Title string     `json:"title"`
		Total int        `json:"total"`
		Songs []songItem `json:"songs"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return music.PlaylistDetail{}, err
	}
	detail := music.PlaylistDetail{
		Provider:  "tencent",
		Playlist:  music.PlaylistRef{ID: "toplist:" + topID, Name: resp.Title, TrackCount: resp.Total},
		Total:     resp.Total,
		Limit:     limit,
		Offset:    offset,
		HasMore:   offset+len(resp.Songs) < resp.Total,
		FetchedAt: time.Now(),
	}
	for _, s := range resp.Songs {
		if t := s.track(); t.ID != "" {
			detail.Tracks = append(detail.Tracks, t)
		}
	}
	return detail, nil
}

// Discover 拉取 QQ 音乐发现页数据（每日推荐 + 推荐歌单 + 排行榜）。
func (c *Client) Discover(ctx context.Context, cookie string) (daily []music.Track, playlists []music.PlaylistRef, toplists []music.PlaylistRef, err error) {
	if strings.TrimSpace(cookie) != "" {
		if raw, e := c.get(ctx, "/user/daily-songs", url.Values{}, cookie); e == nil || len(raw) > 0 {
			var dResp struct {
				Songs []songItem `json:"songs"`
			}
			if httpx.JSON(raw, &dResp) == nil {
				for _, s := range dResp.Songs {
					if t := s.track(); t.ID != "" {
						daily = append(daily, t)
					}
				}
			}
		}
	}
	if raw, e := c.get(ctx, "/recommend/playlists", url.Values{"limit": {"12"}}, cookie); e == nil || len(raw) > 0 {
		var pResp struct {
			Playlists []struct {
				TID     any    `json:"tid"`
				Title   string `json:"title"`
				PicURL  string `json:"picurl"`
				SongNum int    `json:"songnum"`
				PlayCnt int    `json:"play_cnt"`
				Creator struct {
					Nick string `json:"nick"`
				} `json:"creator"`
			} `json:"playlists"`
		}
		if httpx.JSON(raw, &pResp) == nil {
			for _, p := range pResp.Playlists {
				id := scalar(p.TID)
				if id == "" || p.Title == "" {
					continue
				}
				playlists = append(playlists, music.PlaylistRef{
					ID: id, Name: p.Title, CoverURL: p.PicURL,
					TrackCount: p.SongNum, Creator: p.Creator.Nick,
				})
			}
		}
	}
	if raw, e := c.get(ctx, "/recommend/toplists", url.Values{}, ""); e == nil || len(raw) > 0 {
		var tResp struct {
			Groups []struct {
				Toplists []struct {
					ID    any    `json:"id"`
					Title string `json:"title"`
					Cover string `json:"cover"`
					Total int    `json:"total"`
				} `json:"toplists"`
			} `json:"groups"`
		}
		if httpx.JSON(raw, &tResp) == nil {
			for _, g := range tResp.Groups {
				for _, t := range g.Toplists {
					id := scalar(t.ID)
					if id == "" || t.Title == "" {
						continue
					}
					toplists = append(toplists, music.PlaylistRef{
						ID: "toplist:" + id, Name: t.Title, CoverURL: t.Cover, TrackCount: t.Total,
					})
					if len(toplists) >= 12 {
						return daily, playlists, toplists, nil
					}
				}
			}
		}
	}
	return daily, playlists, toplists, nil
}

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

// firstNonZero 返回第一个非零整数（歌单曲目数有多套字段名）。
func firstNonZero(values ...int) int {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}
