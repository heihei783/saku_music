package qq

import (
	"context"
	"net/url"
	"strconv"

	"github.com/heihei783/saku_music/internal/infra/httpx"
	"github.com/heihei783/saku_music/internal/domain"
)

// qq-music-api 的 /search 支持 type=song|singer|album|playlist，匿名也能搜。
// 条目字段实测（2026-12）：album 用 albummid/name/pic/singer/song_num；
// singer 用 singerMID/singerName/singerPic/songNum/albumNum；playlist 用
// dissid/dissname/logo/songnum/nickname。

// qqMaxSearchLimit 是 sidecar 允许的最大 limit（services/search/search.ts 的 MAX_LIMIT）。
const qqMaxSearchLimit = 20

func (c *Client) searchType(ctx context.Context, keyword, kind, cookie string, limit, offset int) ([]byte, error) {
	if limit <= 0 || limit > qqMaxSearchLimit {
		limit = qqMaxSearchLimit
	}
	page := offset/limit + 1
	raw, err := c.get(ctx, "/search", url.Values{
		"keyword": {keyword},
		"type":    {kind},
		"page":    {strconv.Itoa(page)},
		"limit":   {strconv.Itoa(limit)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	return raw, nil
}

type qqSearchEnvelope struct {
	Code  int              `json:"code"`
	Total int              `json:"total"`
	More  bool             `json:"more"`
	Items []map[string]any `json:"items"`
}

// SearchAlbums 搜专辑。
func (c *Client) SearchAlbums(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.AlbumRef, int, error) {
	raw, err := c.searchType(ctx, keyword, "album", cookie, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	var resp qqSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.AlbumRef, 0, len(resp.Items))
	for _, item := range resp.Items {
		id := scalar(item["albummid"])
		if id == "" {
			continue
		}
		album := domain.AlbumRef{
			ID:         id,
			Name:       scalar(item["name"]),
			CoverURL:   scalar(item["pic"]),
			TrackCount: int(number(item["song_num"])),
		}
		if singer := scalar(item["singer"]); singer != "" {
			album.Artists = []domain.Artist{{Name: singer}}
		}
		out = append(out, album)
	}
	return out, resp.Total, nil
}

// SearchArtists 搜歌手（QQ 里叫 singer）。
func (c *Client) SearchArtists(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.ArtistDetail, int, error) {
	raw, err := c.searchType(ctx, keyword, "singer", cookie, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	var resp qqSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.ArtistDetail, 0, len(resp.Items))
	for _, item := range resp.Items {
		name := scalar(item["singerName"])
		if name == "" {
			continue
		}
		out = append(out, domain.ArtistDetail{
			ID:        scalar(item["singerMID"]),
			Name:      name,
			AvatarURL: scalar(item["singerPic"]),
			AlbumSize: int(number(item["albumNum"])),
		})
	}
	return out, resp.Total, nil
}

// SearchPlaylists 搜歌单。
func (c *Client) SearchPlaylists(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.PlaylistRef, int, error) {
	raw, err := c.searchType(ctx, keyword, "playlist", cookie, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	var resp qqSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.PlaylistRef, 0, len(resp.Items))
	for _, item := range resp.Items {
		id := scalar(item["dissid"])
		if id == "" {
			continue
		}
		out = append(out, domain.PlaylistRef{
			ID:          id,
			Name:        scalar(item["dissname"]),
			CoverURL:    scalar(item["logo"]),
			TrackCount:  int(number(item["songnum"])),
			Creator:     scalar(item["nickname"]),
			Description: scalar(item["subhead"]),
		})
	}
	return out, resp.Total, nil
}

// number 把 JSON 里的数字/字符串统一成 float64。
func number(v any) float64 {
	switch value := v.(type) {
	case nil:
		return 0
	case float64:
		return value
	case int:
		return float64(value)
	case string:
		if parsed, err := strconv.ParseFloat(value, 64); err == nil {
			return parsed
		}
	}
	return 0
}
