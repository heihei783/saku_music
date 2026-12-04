package qq

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/service"
)

type backend struct {
	qq  *Client
	cat *service.CatalogService
}

// NewBackend 构造 QQ 音乐业务后端，实现 service.PlatformBackend / TypedSearchBackend / LogoutBackend。
func NewBackend(qq *Client, cat *service.CatalogService) service.PlatformBackend {
	return &backend{qq: qq, cat: cat}
}

func (q *backend) Platform() domain.Platform { return domain.Tencent }

func (q *backend) ensureEnabled() error {
	if q.qq == nil || !q.qq.Enabled() {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamError, "QQ 音乐服务未启动").WithProvider("tencent")
	}
	return nil
}

func (q *backend) LikedTracks(ctx context.Context, cookie, _ string, limit, offset int) (*domain.TrackPage, error) {
	if err := q.ensureEnabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 tencent").WithProvider("tencent")
	}
	page, err := q.qq.LikedSongs(ctx, cookie, limit, offset)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取 QQ 音乐「我喜欢」失败：%v", err).WithProvider("tencent")
	}
	return &page, nil
}

func (q *backend) UserPlaylists(ctx context.Context, cookie, _ string) ([]domain.PlaylistRef, error) {
	if err := q.ensureEnabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 tencent").WithProvider("tencent")
	}
	playlists, err := q.qq.Playlists(ctx, cookie)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取 QQ 音乐歌单失败：%v", err).WithProvider("tencent")
	}
	return playlists, nil
}

func (q *backend) PlaylistTracks(ctx context.Context, cookie, id string, limit, offset int) (*domain.PlaylistDetail, error) {
	if err := q.ensureEnabled(); err != nil {
		return nil, err
	}
	if topID, ok := strings.CutPrefix(id, "toplist:"); ok {
		detail, err := q.qq.ToplistSongs(ctx, topID, limit, offset)
		if err != nil {
			return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取 QQ 音乐排行榜失败：%v", err).WithProvider("tencent")
		}
		return &detail, nil
	}
	if strings.TrimSpace(cookie) != "" {
		if detail, err := q.qq.PlaylistTracks(ctx, cookie, id, limit, offset); err == nil && len(detail.Tracks) > 0 {
			return &detail, nil
		}
	}
	if q.cat != nil {
		if result, err := q.cat.Fetch(ctx, domain.Tencent, domain.CatalogPlaylist, id,
			domain.CatalogOptions{Page: offset/limit + 1, Limit: limit}); err == nil && len(result.Items) > 0 {
			items := result.Items
			total := len(items)
			if offset < len(items) {
				items = items[offset:]
			} else {
				items = nil
			}
			if len(items) > limit {
				items = items[:limit]
			}
			tracks := make([]domain.Track, 0, len(items))
			for _, item := range items {
				tracks = append(tracks, service.ItemToTrack(item))
			}
			return &domain.PlaylistDetail{
				Provider: "tencent", Playlist: domain.PlaylistRef{ID: id},
				Tracks: tracks, Total: total, Limit: limit, Offset: offset,
				HasMore: offset+len(tracks) < total,
			}, nil
		}
	}
	detail, err := q.qq.PlaylistTracks(ctx, cookie, id, limit, offset)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取 QQ 音乐歌单失败：%v", err).WithProvider("tencent")
	}
	return &detail, nil
}

func (q *backend) LikeTrack(ctx context.Context, cookie, trackID, _ string, liked bool) error {
	if err := q.ensureEnabled(); err != nil {
		return err
	}
	return q.qq.LikeSong(ctx, cookie, trackID, liked)
}

func (q *backend) Discover(ctx context.Context, cookie string) ([]domain.Track, []domain.PlaylistRef, []domain.PlaylistRef, error) {
	if err := q.ensureEnabled(); err != nil {
		return nil, nil, nil, err
	}
	return q.qq.Discover(ctx, cookie)
}

func (q *backend) SearchTyped(ctx context.Context, cookie, query, kind string, limit, offset int) (*domain.SearchResult, error) {
	if err := q.ensureEnabled(); err != nil {
		return nil, err
	}
	res := &domain.SearchResult{
		Provider: "tencent", Query: query, Kind: kind,
		Limit: limit, Offset: offset, FetchedAt: time.Now(),
	}
	var err error
	switch kind {
	case domain.KindAlbum:
		res.Albums, res.Total, err = q.qq.SearchAlbums(ctx, query, cookie, limit, offset)
	case domain.KindArtist:
		res.Artists, res.Total, err = q.qq.SearchArtists(ctx, query, cookie, limit, offset)
	case domain.KindPlaylist:
		res.Playlists, res.Total, err = q.qq.SearchPlaylists(ctx, query, cookie, limit, offset)
	default:
		return nil, domain.ErrNotSupported("tencent 不支持 %s 搜索", kind)
	}
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "QQ 音乐搜索失败：%v", err).WithProvider("tencent")
	}
	return res, nil
}

func (q *backend) Logout(ctx context.Context, cookie string) error {
	if q.qq == nil || !q.qq.Enabled() {
		return nil
	}
	return q.qq.Logout(ctx, cookie)
}
