package qq

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

// Song 是 QQ 上游的曲目形状。
//
// 字段名以**真实响应**为准（实测三处来源）：
//   - /search              → {mid,name,interval,singer[],album{mid,name},file.media_mid,pay}
//   - /getSongInfo         → response.songinfo.data.track_info{...同上...}
//   - /getSongListDetail   → response.cdlist[0].songlist[]（同上）
//   - /getAlbumInfo        → response.data.list[]（字段是 songmid/songname/albumname）
type Song struct {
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
	Pay       struct {
		PayPlay int `json:"pay_play"`
	} `json:"pay"`
	File struct {
		MediaMid string `json:"media_mid"`
	} `json:"file"`
	Size128 int64 `json:"size128"`
	Size320 int64 `json:"size320"`
}

// MID 返回 songmid（兼容 mid / songmid 两种写法）。
func (s Song) MID() string { return firstNonEmpty(s.Mid, s.SongMid) }

// Title 返回曲名。
func (s Song) TitleText() string { return firstNonEmpty(s.Name, s.Title, s.SongName) }

// AlbumMid 返回专辑 mid。
func (s Song) AlbumID() string { return firstNonEmpty(s.Album.Mid, s.AlbumMid) }

// AlbumTitle 返回专辑名。
func (s Song) AlbumTitle() string { return firstNonEmpty(s.Album.Name, s.AlbumName) }

// Item 转成曲库层的 Item。
func (s Song) Item() domain.CatalogItem {
	item := domain.CatalogItem{
		ID:         s.MID(),
		Name:       s.TitleText(),
		Album:      s.AlbumTitle(),
		PicID:      s.AlbumID(),
		URLID:      s.MID(),
		LyricID:    s.MID(),
		Source:     domain.Tencent,
		DurationMS: s.Interval * 1000,
	}
	artists := make([]string, 0, len(s.Singer))
	for _, singer := range s.Singer {
		if name := strings.TrimSpace(singer.Name); name != "" {
			artists = append(artists, name)
		}
	}
	if len(artists) == 0 && s.SingerName != "" {
		artists = append(artists, s.SingerName)
	}
	item.Artists = artists
	if mid := s.AlbumID(); mid != "" {
		item.Pic = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + mid + ".jpg"
	}
	return item
}

// Search 调 sidecar /search（匿名可用，带 cookie 时结果更全）。
func (c *Client) Search(ctx context.Context, keyword string, page, limit int, cookie string) ([]domain.CatalogItem, int, error) {
	// sidecar 的 MAX_LIMIT 是 20，超过它上游会报参数错误（甚至把进程带崩）。
	if limit <= 0 || limit > qqMaxSearchLimit {
		limit = qqMaxSearchLimit
	}
	if page <= 0 {
		page = 1
	}
	raw, err := c.get(ctx, "/search", url.Values{
		"keyword": {keyword}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, 0, err
	}
	var resp struct {
		Code  int    `json:"code"`
		Total int    `json:"total"`
		Items []Song `json:"items"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	items := make([]domain.CatalogItem, 0, len(resp.Items))
	for _, song := range resp.Items {
		if item := song.Item(); item.ID != "" {
			items = append(items, item)
		}
	}
	return items, resp.Total, nil
}

// SongDetail 调 /getSongInfo，取 response.songinfo.data.track_info。
func (c *Client) SongDetail(ctx context.Context, mid, cookie string) (domain.CatalogItem, bool, error) {
	raw, err := c.get(ctx, "/getSongInfo/"+url.PathEscape(mid), url.Values{}, cookie)
	if err != nil && len(raw) == 0 {
		return domain.CatalogItem{}, false, err
	}
	var resp struct {
		Response struct {
			SongInfo struct {
				Data struct {
					TrackInfo Song `json:"track_info"`
				} `json:"data"`
			} `json:"songinfo"`
		} `json:"response"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.CatalogItem{}, false, err
	}
	item := resp.Response.SongInfo.Data.TrackInfo.Item()
	if item.ID == "" {
		return domain.CatalogItem{}, false, nil
	}
	return item, true, nil
}

// Lyric 调 /getLyric（参数是 query songmid，不是路径段；trans=1 补全翻译歌词）。
func (c *Client) Lyric(ctx context.Context, mid string) (string, string, bool, error) {
	raw, err := c.get(ctx, "/getLyric", url.Values{"songmid": {mid}, "isFormat": {"1"}, "trans": {"1"}}, "")
	if err != nil && len(raw) == 0 {
		return "", "", false, err
	}
	var resp struct {
		Response struct {
			Lyric struct {
				Lyric string `json:"lyric"`
				Trans string `json:"trans"`
			} `json:"lyric"`
		} `json:"response"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return "", "", false, err
	}
	text := strings.TrimSpace(resp.Response.Lyric.Lyric)
	trans := strings.TrimSpace(resp.Response.Lyric.Trans)
	return text, trans, text != "", nil
}

// PlaylistSongs 调 /getSongListDetail，取 response.cdlist[0].songlist。
func (c *Client) PlaylistSongs(ctx context.Context, disstid, cookie string) ([]domain.CatalogItem, string, error) {
	raw, err := c.get(ctx, "/getSongListDetail", url.Values{"disstid": {disstid}}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, "", err
	}
	var resp struct {
		Response struct {
			CDList []struct {
				DissName string `json:"dissname"`
				SongNum  int    `json:"songnum"`
				SongList []Song `json:"songlist"`
			} `json:"cdlist"`
		} `json:"response"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, "", err
	}
	if len(resp.Response.CDList) == 0 {
		return nil, "", nil
	}
	cd := resp.Response.CDList[0]
	items := make([]domain.CatalogItem, 0, len(cd.SongList))
	for _, song := range cd.SongList {
		if item := song.Item(); item.ID != "" {
			items = append(items, item)
		}
	}
	return items, cd.DissName, nil
}

// AlbumSongs 调 /getAlbumInfo，取 response.data.list。
func (c *Client) AlbumSongs(ctx context.Context, albummid string) ([]domain.CatalogItem, string, error) {
	raw, err := c.get(ctx, "/getAlbumInfo", url.Values{"albummid": {albummid}}, "")
	if err != nil && len(raw) == 0 {
		return nil, "", err
	}
	var resp struct {
		Response struct {
			Data struct {
				AlbumName string `json:"albumName"`
				AlbumMid  string `json:"albumMid"`
				List      []Song `json:"list"`
			} `json:"data"`
		} `json:"response"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, "", err
	}
	items := make([]domain.CatalogItem, 0, len(resp.Response.Data.List))
	for _, song := range resp.Response.Data.List {
		if item := song.Item(); item.ID != "" {
			// 专辑接口的曲目不回 album 名，用外层补。
			if item.Album == "" {
				item.Album = resp.Response.Data.AlbumName
			}
			if item.PicID == "" {
				item.PicID = firstNonEmpty(resp.Response.Data.AlbumMid, albummid)
				item.Pic = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + item.PicID + ".jpg"
			}
			items = append(items, item)
		}
	}
	return items, resp.Response.Data.AlbumName, nil
}
