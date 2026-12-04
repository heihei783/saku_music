package kugou

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/infra/httpx"
	"github.com/heihei783/saku_music/internal/domain"
)

// 酷狗 /search 的 type：song / album / author / special（歌单叫 special）。匿名可用。
// 条目字段实测（2026-12）：album 用 albumid/albumname/img/singer；
// author 用 AuthorId/AuthorName/Avatar/AlbumCount；special 用 specialid/specialname/img/song_count。

func (c *Client) searchType(ctx context.Context, keyword, kind, cookie string, page, pagesize int) ([]byte, error) {
	if page <= 0 {
		page = 1
	}
	if pagesize <= 0 || pagesize > 30 {
		pagesize = 30
	}
	raw, err := c.get(ctx, "/search", url.Values{
		"keywords": {keyword},
		"type":     {kind},
		"page":     {strconv.Itoa(page)},
		"pagesize": {strconv.Itoa(pagesize)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	return raw, nil
}

type kugouSearchEnvelope struct {
	Status int `json:"status"`
	Data   struct {
		Total int              `json:"total"`
		Lists []map[string]any `json:"lists"`
	} `json:"data"`
}

// SearchAlbums 搜专辑。
func (c *Client) SearchAlbums(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.AlbumRef, int, error) {
	raw, err := c.searchType(ctx, keyword, "album", cookie, offset/limit+1, limit)
	if err != nil {
		return nil, 0, err
	}
	var resp kugouSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.AlbumRef, 0, len(resp.Data.Lists))
	for _, item := range resp.Data.Lists {
		id := scalar(item["albumid"])
		if id == "" {
			continue
		}
		album := domain.AlbumRef{
			ID:         id,
			Name:       firstNonEmpty(scalar(item["albumname"]), scalar(item["title"])),
			CoverURL:   scalar(item["img"]),
			TrackCount: int(kugouNumber(item["songcount"])),
		}
		if singer := scalar(item["singer"]); singer != "" {
			for _, name := range splitSingers(singer) {
				album.Artists = append(album.Artists, domain.Artist{Name: name})
			}
		}
		out = append(out, album)
	}
	return out, resp.Data.Total, nil
}

// SearchArtists 搜歌手（酷狗里叫 author）。
func (c *Client) SearchArtists(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.ArtistDetail, int, error) {
	raw, err := c.searchType(ctx, keyword, "author", cookie, offset/limit+1, limit)
	if err != nil {
		return nil, 0, err
	}
	var resp kugouSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.ArtistDetail, 0, len(resp.Data.Lists))
	for _, item := range resp.Data.Lists {
		name := scalar(item["AuthorName"])
		if name == "" {
			continue
		}
		out = append(out, domain.ArtistDetail{
			ID:        scalar(item["AuthorId"]),
			Name:      name,
			AvatarURL: scalar(item["Avatar"]),
			AlbumSize: int(kugouNumber(item["AlbumCount"])),
		})
	}
	return out, resp.Data.Total, nil
}

// SearchPlaylists 搜歌单（酷狗 type=special）。
func (c *Client) SearchPlaylists(ctx context.Context, keyword, cookie string, limit, offset int) ([]domain.PlaylistRef, int, error) {
	raw, err := c.searchType(ctx, keyword, "special", cookie, offset/limit+1, limit)
	if err != nil {
		return nil, 0, err
	}
	var resp kugouSearchEnvelope
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]domain.PlaylistRef, 0, len(resp.Data.Lists))
	for _, item := range resp.Data.Lists {
		// gid 才是 /playlist/track/all 认的 global_collection_id；specialid 只用于主题歌单。
		id := firstNonEmpty(scalar(item["gid"]), scalar(item["specialid"]))
		if id == "" {
			continue
		}
		out = append(out, domain.PlaylistRef{
			ID:         id,
			Name:       scalar(item["specialname"]),
			CoverURL:   scalar(item["img"]),
			TrackCount: int(kugouNumber(item["song_count"])),
			Creator:    scalar(item["nickname"]),
		})
	}
	return out, resp.Data.Total, nil
}

// splitSingers 按酷狗常见的分隔符拆多个歌手。
func splitSingers(raw string) []string {
	parts := make([]string, 0, 2)
	start := 0
	for i, r := range raw {
		if r == '、' || r == '/' || r == '&' {
			if part := trimSpace(raw[start:i]); part != "" {
				parts = append(parts, part)
			}
			start = i + 1
		}
	}
	if rest := trimSpace(raw[start:]); rest != "" {
		parts = append(parts, rest)
	}
	return parts
}

func trimSpace(s string) string { return strings.TrimSpace(s) }

// kugouNumber 把 JSON 里的数字或数字字符串统一成 float64。
func kugouNumber(v any) float64 {
	switch value := v.(type) {
	case nil:
		return 0
	case float64:
		return value
	case int:
		return float64(value)
	case string:
		parsed, err := strconv.ParseFloat(value, 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}
