// Package service 是后端的应用/业务编排层。
//
// 它位于接入层（internal/transport）与领域层（internal/domain）之间，
// 统一收口搜索、个人音乐库、歌单/专辑/艺术家详情、收藏写操作、发现页、
// 曲库查询缓存（CatalogService）与账号登录状态机（AuthService）。
package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

// PlatformBackend 抽象单个平台在账号域/个人库/发现页上的业务能力。
type PlatformBackend interface {
	Platform() domain.Platform
	LikedTracks(ctx context.Context, cookie, userID string, limit, offset int) (*domain.TrackPage, error)
	UserPlaylists(ctx context.Context, cookie, userID string) ([]domain.PlaylistRef, error)
	PlaylistTracks(ctx context.Context, cookie, playlistID string, limit, offset int) (*domain.PlaylistDetail, error)
	LikeTrack(ctx context.Context, cookie, trackID, title string, liked bool) error
	Discover(ctx context.Context, cookie string) (daily []domain.Track, playlists []domain.PlaylistRef, toplists []domain.PlaylistRef, err error)
}

// TypedSearchBackend 是可选能力：支持 album / artist / playlist 分类搜索。
type TypedSearchBackend interface {
	SearchTyped(ctx context.Context, cookie, query, kind string, limit, offset int) (*domain.SearchResult, error)
}

// VIPCheckinBackend 是可选能力：每日签到领取 VIP（如酷狗概念版）。
type VIPCheckinBackend interface {
	CheckinVIP(ctx context.Context, cookie string) (any, error)
}

// LogoutBackend 是可选能力：通知上游 sidecar 清除落盘的登录态。
type LogoutBackend interface {
	Logout(ctx context.Context, cookie string) error
}

// DiscoverResult 是发现页的统一输出。
type DiscoverResult struct {
	Provider    string               `json:"provider"`
	DailyTracks []domain.Track       `json:"dailyTracks"`
	Playlists   []domain.PlaylistRef `json:"playlists"`
	Toplists    []domain.PlaylistRef `json:"toplists"`
	FetchedAt   time.Time            `json:"fetchedAt"`
}

// MusicService 聚合所有音乐平台的业务用例。
type MusicService struct {
	reg      *domain.Registry
	catalog  *CatalogService
	backends map[domain.Platform]PlatformBackend
}

// NewMusicService 构造统一音乐业务服务。
func NewMusicService(reg *domain.Registry, cat *CatalogService, backends ...PlatformBackend) *MusicService {
	m := make(map[domain.Platform]PlatformBackend, len(backends))
	for _, b := range backends {
		if b != nil {
			m[b.Platform()] = b
		}
	}
	return &MusicService{reg: reg, catalog: cat, backends: m}
}

func (s *MusicService) backend(platform domain.Platform) (PlatformBackend, error) {
	if s == nil {
		return nil, domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "音乐业务服务未初始化")
	}
	b, ok := s.backends[platform]
	if !ok || b == nil {
		return nil, domain.ErrNotSupported("%s 暂不支持该业务能力", platform).WithProvider(string(platform))
	}
	return b, nil
}

// Search 统一搜索入口：网易云全量走 Provider，其它平台单曲走 CatalogService、分类走 TypedSearchBackend。
func (s *MusicService) Search(ctx context.Context, platform domain.Platform, cookie, query, kind string, limit, offset int, onCookie func([]string)) (*domain.SearchResult, error) {
	if platform == domain.Netease && s.reg != nil {
		provider, err := s.reg.MustGet(string(domain.Netease))
		if err != nil {
			return nil, err
		}
		return provider.Search(ctx, cookie, domain.SearchRequest{
			Query: query, Kind: kind, Limit: limit, Offset: offset,
		})
	}
	if kind != domain.KindSong {
		if b, err := s.backend(platform); err == nil {
			if typed, ok := b.(TypedSearchBackend); ok {
				return typed.SearchTyped(ctx, cookie, query, kind, limit, offset)
			}
		}
		return nil, domain.ErrNotSupported("%s 的 %s 搜索尚未接入", platform, kind).WithProvider(string(platform))
	}
	if s.catalog == nil {
		return nil, domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "曲库服务未初始化")
	}
	opt := domain.CatalogOptions{Page: 1, Limit: limit, Cookie: cookie, OnCookie: onCookie}
	result, err := s.catalog.Search(ctx, platform, query, opt)
	if err != nil {
		return nil, err
	}
	tracks := make([]domain.Track, 0, len(result.Items))
	for _, item := range result.Items {
		tracks = append(tracks, ItemToTrack(item))
	}
	return &domain.SearchResult{
		Provider:  string(platform),
		Query:     query,
		Kind:      kind,
		Total:     len(tracks),
		Limit:     limit,
		Offset:    offset,
		HasMore:   false,
		Tracks:    tracks,
		FetchedAt: time.Now(),
	}, nil
}

// LikedTracks 读取用户「我喜欢的音乐」。
func (s *MusicService) LikedTracks(ctx context.Context, platform domain.Platform, cookie, userID string, limit, offset int) (*domain.TrackPage, error) {
	b, err := s.backend(platform)
	if err != nil {
		return nil, err
	}
	return b.LikedTracks(ctx, cookie, userID, limit, offset)
}

// UserPlaylists 读取用户创建与收藏的歌单。
func (s *MusicService) UserPlaylists(ctx context.Context, platform domain.Platform, cookie, userID string) ([]domain.PlaylistRef, error) {
	b, err := s.backend(platform)
	if err != nil {
		return nil, err
	}
	return b.UserPlaylists(ctx, cookie, userID)
}

// PlaylistTracks 读取歌单或排行榜曲目。
func (s *MusicService) PlaylistTracks(ctx context.Context, platform domain.Platform, cookie, id string, limit, offset int) (*domain.PlaylistDetail, error) {
	b, err := s.backend(platform)
	if err != nil {
		return nil, err
	}
	return b.PlaylistTracks(ctx, cookie, id, limit, offset)
}

// AlbumTracks 读取专辑曲目（经由 CatalogService）。
func (s *MusicService) AlbumTracks(ctx context.Context, platform domain.Platform, cookie, id string, limit, offset int) (*domain.TrackPage, error) {
	return s.fetchCollection(ctx, platform, domain.CatalogAlbum, "album", cookie, id, limit, offset)
}

// ArtistTracks 读取艺术家热门曲目（经由 CatalogService）。
func (s *MusicService) ArtistTracks(ctx context.Context, platform domain.Platform, cookie, id string, limit, offset int) (*domain.TrackPage, error) {
	return s.fetchCollection(ctx, platform, domain.CatalogArtist, "artist", cookie, id, limit, offset)
}

func (s *MusicService) fetchCollection(ctx context.Context, platform domain.Platform, kind domain.CatalogKind, label, cookie, id string, limit, offset int) (*domain.TrackPage, error) {
	if s.catalog == nil {
		return nil, domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "曲库服务未初始化")
	}
	opt := domain.CatalogOptions{Page: offset/limit + 1, Limit: limit, Cookie: cookie}
	result, err := s.catalog.Fetch(ctx, platform, kind, id, opt)
	if err != nil {
		return nil, err
	}
	tracks := make([]domain.Track, 0, len(result.Items))
	for _, item := range result.Items {
		tracks = append(tracks, ItemToTrack(item))
	}
	return &domain.TrackPage{
		Provider:  string(platform),
		Kind:      label,
		Playlist:  id,
		Total:     len(tracks),
		Limit:     limit,
		Offset:    offset,
		HasMore:   false,
		Tracks:    tracks,
		FetchedAt: time.Now(),
	}, nil
}

// LikeTrack 收藏或取消收藏单曲。
func (s *MusicService) LikeTrack(ctx context.Context, platform domain.Platform, cookie, trackID, title string, liked bool) error {
	if strings.TrimSpace(cookie) == "" {
		return domain.ErrUnauthorized("尚未登录 %s", platform).WithProvider(string(platform))
	}
	b, err := s.backend(platform)
	if err != nil {
		return err
	}
	return b.LikeTrack(ctx, cookie, trackID, title, liked)
}

// Discover 汇总平台发现页（每日推荐、推荐歌单、排行榜）。
func (s *MusicService) Discover(ctx context.Context, platform domain.Platform, cookie string) (*DiscoverResult, error) {
	b, err := s.backend(platform)
	if err != nil {
		return nil, err
	}
	daily, playlists, toplists, err := b.Discover(ctx, cookie)
	if err != nil {
		return nil, err
	}
	if daily == nil {
		daily = []domain.Track{}
	}
	if playlists == nil {
		playlists = []domain.PlaylistRef{}
	}
	if toplists == nil {
		toplists = []domain.PlaylistRef{}
	}
	return &DiscoverResult{
		Provider:    string(platform),
		DailyTracks: daily,
		Playlists:   playlists,
		Toplists:    toplists,
		FetchedAt:   time.Now(),
	}, nil
}

// CheckinVIP 触发平台每日 VIP 签到（目前酷狗支持）。
func (s *MusicService) CheckinVIP(ctx context.Context, platform domain.Platform, cookie string) (any, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.ErrUnauthorized("尚未登录 %s", platform).WithProvider(string(platform))
	}
	b, err := s.backend(platform)
	if err != nil {
		return nil, err
	}
	checkin, ok := b.(VIPCheckinBackend)
	if !ok {
		return nil, domain.ErrNotSupported("%s 不支持每日 VIP 签到", platform).WithProvider(string(platform))
	}
	return checkin.CheckinVIP(ctx, cookie)
}

// Logout 通知平台后端（如 QQ sidecar）清除上游登录态。
func (s *MusicService) Logout(ctx context.Context, platform domain.Platform, cookie string) error {
	if strings.TrimSpace(cookie) == "" {
		return nil
	}
	b, err := s.backend(platform)
	if err != nil {
		return nil
	}
	lo, ok := b.(LogoutBackend)
	if !ok {
		return nil
	}
	return lo.Logout(ctx, cookie)
}

// ItemToTrack 把曲库层的 domain.CatalogItem 归一化为前端/账号域通用的 domain.Track。
func ItemToTrack(item domain.CatalogItem) domain.Track {
	track := domain.Track{
		Provider:   string(item.Source),
		ID:         item.ID,
		Title:      item.Name,
		Album:      domain.AlbumRef{Name: item.Album, CoverURL: item.Pic},
		DurationMS: item.DurationMS,
		Playable:   true,
	}
	for _, name := range item.Artists {
		track.Artists = append(track.Artists, domain.Artist{Name: name})
	}
	if len(track.Artists) == 0 {
		track.Artists = []domain.Artist{{Name: "未知艺术家"}}
	}
	return track
}
