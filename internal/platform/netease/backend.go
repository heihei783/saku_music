package netease

import (
	"context"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/service"
)

type backend struct {
	reg *domain.Registry
}

// NewBackend 构造网易云音乐业务后端，实现 service.PlatformBackend。
func NewBackend(reg *domain.Registry) service.PlatformBackend {
	return &backend{reg: reg}
}

func (n *backend) Platform() domain.Platform { return domain.Netease }

func (n *backend) provider() (domain.Provider, error) {
	if n.reg == nil {
		return nil, domain.ErrNotSupported("netease 未装配")
	}
	return n.reg.MustGet(string(domain.Netease))
}

func (n *backend) LikedTracks(ctx context.Context, cookie, userID string, limit, offset int) (*domain.TrackPage, error) {
	p, err := n.provider()
	if err != nil {
		return nil, err
	}
	lib, ok := p.(domain.LibraryProvider)
	if !ok {
		return nil, domain.ErrNotSupported("netease 不支持个人音乐库")
	}
	return lib.LikedTracks(ctx, cookie, userID, limit, offset)
}

func (n *backend) UserPlaylists(ctx context.Context, cookie, userID string) ([]domain.PlaylistRef, error) {
	p, err := n.provider()
	if err != nil {
		return nil, err
	}
	lib, ok := p.(domain.LibraryProvider)
	if !ok {
		return nil, domain.ErrNotSupported("netease 不支持个人歌单")
	}
	return lib.UserPlaylists(ctx, cookie, userID)
}

func (n *backend) PlaylistTracks(ctx context.Context, cookie, playlistID string, limit, offset int) (*domain.PlaylistDetail, error) {
	p, err := n.provider()
	if err != nil {
		return nil, err
	}
	lib, ok := p.(domain.LibraryProvider)
	if !ok {
		return nil, domain.ErrNotSupported("netease 不支持歌单详情")
	}
	return lib.PlaylistTracks(ctx, cookie, playlistID, limit, offset)
}

func (n *backend) LikeTrack(ctx context.Context, cookie, trackID, _ string, liked bool) error {
	p, err := n.provider()
	if err != nil {
		return err
	}
	lp, ok := p.(domain.LikeProvider)
	if !ok {
		return domain.ErrNotSupported("netease 暂不支持收藏操作")
	}
	return lp.LikeTrack(ctx, cookie, trackID, liked)
}

func (n *backend) Discover(ctx context.Context, cookie string) ([]domain.Track, []domain.PlaylistRef, []domain.PlaylistRef, error) {
	p, err := n.provider()
	if err != nil {
		return nil, nil, nil, err
	}
	dp, ok := p.(domain.DiscoverProvider)
	if !ok {
		return nil, nil, nil, domain.ErrNotSupported("netease 暂不支持发现页")
	}
	return dp.Discover(ctx, cookie)
}
