package kugou

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/service"
)

type backend struct {
	kg *Client
}

// NewBackend 构造酷狗音乐业务后端，实现 service.PlatformBackend / TypedSearchBackend / VIPCheckinBackend。
func NewBackend(kg *Client) service.PlatformBackend {
	return &backend{kg: kg}
}

func (k *backend) Platform() domain.Platform { return domain.Kugou }

func (k *backend) ensureEnabled() error {
	if k.kg == nil || !k.kg.Enabled() {
		return domain.NewError(http.StatusServiceUnavailable, domain.CodeUpstreamError, "酷狗音乐服务未启动").WithProvider("kugou")
	}
	return nil
}

func (k *backend) LikedTracks(ctx context.Context, cookie, _ string, limit, offset int) (*domain.TrackPage, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 kugou").WithProvider("kugou")
	}
	page, err := k.kg.LikedTracks(ctx, cookie, offset/limit+1, limit)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取酷狗「我喜欢」失败：%v", err).WithProvider("kugou")
	}
	return &page, nil
}

func (k *backend) UserPlaylists(ctx context.Context, cookie, _ string) ([]domain.PlaylistRef, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 kugou").WithProvider("kugou")
	}
	playlists, err := k.kg.UserPlaylists(ctx, cookie)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取酷狗歌单失败：%v", err).WithProvider("kugou")
	}
	return playlists, nil
}

func (k *backend) PlaylistTracks(ctx context.Context, cookie, id string, limit, offset int) (*domain.PlaylistDetail, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, err
	}
	if rankID, ok := strings.CutPrefix(id, "rank:"); ok {
		detail, err := k.kg.RankSongs(ctx, rankID, offset/limit+1, limit)
		if err != nil {
			return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取酷狗排行榜失败：%v", err).WithProvider("kugou")
		}
		return &detail, nil
	}
	page, err := k.kg.PlaylistTracks(ctx, cookie, id, offset/limit+1, limit)
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "读取酷狗歌单失败：%v", err).WithProvider("kugou")
	}
	return &domain.PlaylistDetail{
		Provider: "kugou",
		Playlist: domain.PlaylistRef{ID: id},
		Tracks:   page.Tracks,
		Total:    page.Total,
		Limit:    page.Limit,
		Offset:   page.Offset,
		HasMore:  page.HasMore,
	}, nil
}

func (k *backend) LikeTrack(ctx context.Context, cookie, trackID, title string, liked bool) error {
	if err := k.ensureEnabled(); err != nil {
		return err
	}
	return k.kg.LikeSong(ctx, cookie, trackID, title, liked)
}

func (k *backend) Discover(ctx context.Context, cookie string) ([]domain.Track, []domain.PlaylistRef, []domain.PlaylistRef, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, nil, nil, err
	}
	return k.kg.Discover(ctx, cookie)
}

func (k *backend) SearchTyped(ctx context.Context, cookie, query, kind string, limit, offset int) (*domain.SearchResult, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, err
	}
	res := &domain.SearchResult{
		Provider: "kugou", Query: query, Kind: kind,
		Limit: limit, Offset: offset, FetchedAt: time.Now(),
	}
	var err error
	switch kind {
	case domain.KindAlbum:
		res.Albums, res.Total, err = k.kg.SearchAlbums(ctx, query, cookie, limit, offset)
	case domain.KindArtist:
		res.Artists, res.Total, err = k.kg.SearchArtists(ctx, query, cookie, limit, offset)
	case domain.KindPlaylist:
		res.Playlists, res.Total, err = k.kg.SearchPlaylists(ctx, query, cookie, limit, offset)
	default:
		return nil, domain.ErrNotSupported("kugou 不支持 %s 搜索", kind)
	}
	if err != nil {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError, "酷狗搜索失败：%v", err).WithProvider("kugou")
	}
	return res, nil
}

func (k *backend) CheckinVIP(ctx context.Context, cookie string) (any, error) {
	if err := k.ensureEnabled(); err != nil {
		return nil, err
	}
	return k.kg.CheckinVIP(ctx, cookie)
}
