package netease

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

// 本文件实现 domain.LibraryProvider：登录用户自己的音乐库。
//
//	/likelist?uid=        → 我喜欢的音乐（id 列表）
//	/song/detail?ids=     → 批量歌曲详情
//	/user/playlist?uid=   → 我创建 + 我收藏的歌单
//	/playlist/detail?id=  → 单个歌单（含曲目）

var _ domain.LibraryProvider = (*Provider)(nil)

const songDetailBatch = 500

type likelistResp struct {
	Code    int       `json:"code"`
	Msg     string    `json:"msg"`
	Message string    `json:"message"`
	Data    *riskData `json:"data"`
	IDs     []int64   `json:"ids"`
}

type songDetailResp struct {
	Code    int       `json:"code"`
	Msg     string    `json:"msg"`
	Message string    `json:"message"`
	Data    *riskData `json:"data"`
	Songs   []songHit `json:"songs"`
}

// LikedTracks returns 我喜欢的音乐 with paging applied to the id list.
func (p *Provider) LikedTracks(ctx context.Context, cookie, userID string, limit, offset int) (*domain.TrackPage, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, domain.ErrUnauthorized("需要登录后才能读取我喜欢的音乐").WithProvider(ProviderID)
	}
	limit, offset = clampPage(limit, offset, 50, 500)

	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/likelist",
		url.Values{"uid": {userID}}, nil, "")
	if err != nil {
		return nil, err
	}
	var body likelistResp
	if err := decode(reply, &body); err != nil {
		return nil, err
	}
	if body.Code < 0 {
		return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
	}
	if body.Code != 200 {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
			"读取喜欢的音乐失败（上游 code=%d）", body.Code).WithProvider(ProviderID)
	}

	total := len(body.IDs)
	page := sliceIDs(body.IDs, offset, limit)
	tracks, err := p.songDetails(ctx, cookie, page)
	if err != nil {
		return nil, err
	}
	return &domain.TrackPage{
		Provider:  ProviderID,
		Kind:      "liked",
		Total:     total,
		Limit:     limit,
		Offset:    offset,
		HasMore:   offset+len(tracks) < total,
		Tracks:    tracks,
		FetchedAt: time.Now(),
	}, nil
}

// UserPlaylists returns every playlist the user created or subscribed to.
func (p *Provider) UserPlaylists(ctx context.Context, cookie, userID string) ([]domain.PlaylistRef, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, domain.ErrUnauthorized("需要登录后才能读取歌单").WithProvider(ProviderID)
	}

	type userPlaylistResp struct {
		Code     int       `json:"code"`
		Msg      string    `json:"msg"`
		Message  string    `json:"message"`
		Data     *riskData `json:"data"`
		More     bool      `json:"more"`
		Playlist []struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			CoverImgURL string `json:"coverImgUrl"`
			TrackCount  int    `json:"trackCount"`
			Subscribed  bool   `json:"subscribed"`
			SpecialType int    `json:"specialType"`
			Description string `json:"description"`
			Creator     struct {
				Nickname string `json:"nickname"`
			} `json:"creator"`
		} `json:"playlist"`
	}

	query := url.Values{"uid": {userID}, "limit": {"1000"}, "offset": {"0"}}
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/user/playlist", query, nil, "")
	if err != nil {
		return nil, err
	}
	var body userPlaylistResp
	if err := decode(reply, &body); err != nil {
		return nil, err
	}
	if body.Code < 0 {
		return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
	}
	if body.Code != 200 {
		return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
			"读取歌单失败（上游 code=%d）", body.Code).WithProvider(ProviderID)
	}

	out := make([]domain.PlaylistRef, 0, len(body.Playlist))
	for _, hit := range body.Playlist {
		out = append(out, domain.PlaylistRef{
			ID:          strconv.FormatInt(hit.ID, 10),
			Name:        hit.Name,
			CoverURL:    hit.CoverImgURL,
			TrackCount:  hit.TrackCount,
			Creator:     hit.Creator.Nickname,
			Description: hit.Description,
			Subscribed:  hit.Subscribed,
			SpecialType: hit.SpecialType,
		})
	}
	return out, nil
}

// PlaylistTracks resolves one playlist and pages over its tracks.
func (p *Provider) PlaylistTracks(ctx context.Context, cookie, playlistID string, limit, offset int) (*domain.PlaylistDetail, error) {
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return nil, domain.ErrBadRequest("缺少歌单 id")
	}
	limit, offset = clampPage(limit, offset, 100, 1000)

	type playlistDetailResp struct {
		Code     int       `json:"code"`
		Msg      string    `json:"msg"`
		Message  string    `json:"message"`
		Data     *riskData `json:"data"`
		Playlist struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			CoverImgURL string `json:"coverImgUrl"`
			TrackCount  int    `json:"trackCount"`
			Description string `json:"description"`
			SpecialType int    `json:"specialType"`
			Creator     struct {
				Nickname string `json:"nickname"`
			} `json:"creator"`
			Tracks []songHit `json:"tracks"`
		} `json:"playlist"`
	}

	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/playlist/detail",
		url.Values{"id": {playlistID}}, nil, "")
	if err != nil {
		return nil, err
	}
	var body playlistDetailResp
	if err := decode(reply, &body); err != nil {
		return nil, err
	}
	if body.Code < 0 {
		return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
	}
	if body.Code != 200 || body.Playlist.ID == 0 {
		return nil, domain.NewError(http.StatusNotFound, domain.CodeNotFound,
			"歌单不存在或不可见（上游 code=%d）", body.Code).WithProvider(ProviderID)
	}

	detail := &domain.PlaylistDetail{
		Provider: ProviderID,
		Playlist: domain.PlaylistRef{
			ID:          strconv.FormatInt(body.Playlist.ID, 10),
			Name:        body.Playlist.Name,
			CoverURL:    body.Playlist.CoverImgURL,
			TrackCount:  body.Playlist.TrackCount,
			Creator:     body.Playlist.Creator.Nickname,
			Description: body.Playlist.Description,
			SpecialType: body.Playlist.SpecialType,
		},
		Total:     body.Playlist.TrackCount,
		Limit:     limit,
		Offset:    offset,
		FetchedAt: time.Now(),
	}
	if detail.Total == 0 {
		detail.Total = len(body.Playlist.Tracks)
	}
	if offset >= len(body.Playlist.Tracks) {
		detail.Tracks = []domain.Track{}
		return detail, nil
	}
	end := offset + limit
	if end > len(body.Playlist.Tracks) {
		end = len(body.Playlist.Tracks)
	}
	detail.Tracks = make([]domain.Track, 0, end-offset)
	for _, hit := range body.Playlist.Tracks[offset:end] {
		detail.Tracks = append(detail.Tracks, normalizeSong(hit))
	}
	detail.HasMore = end < len(body.Playlist.Tracks)
	return detail, nil
}

// songDetails resolves song ids into normalised tracks in batches.
func (p *Provider) songDetails(ctx context.Context, cookie string, ids []int64) ([]domain.Track, error) {
	if len(ids) == 0 {
		return []domain.Track{}, nil
	}
	out := make([]domain.Track, 0, len(ids))
	for start := 0; start < len(ids); start += songDetailBatch {
		end := start + songDetailBatch
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		parts := make([]string, 0, len(chunk))
		for _, id := range chunk {
			parts = append(parts, strconv.FormatInt(id, 10))
		}
		reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/song/detail",
			url.Values{"ids": {strings.Join(parts, ",")}}, nil, "")
		if err != nil {
			return nil, err
		}
		var body songDetailResp
		if err := decode(reply, &body); err != nil {
			return nil, err
		}
		if body.Code < 0 {
			return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
		}
		if body.Code != 200 {
			return nil, domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
				"读取歌曲详情失败（上游 code=%d）", body.Code).WithProvider(ProviderID)
		}
		for _, hit := range body.Songs {
			out = append(out, normalizeSong(hit))
		}
	}
	return out, nil
}

func clampPage(limit, offset, defLimit, maxLimit int) (int, int) {
	if limit <= 0 {
		limit = defLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func sliceIDs(ids []int64, offset, limit int) []int64 {
	if offset >= len(ids) {
		return nil
	}
	end := offset + limit
	if end > len(ids) {
		end = len(ids)
	}
	return ids[offset:end]
}

// LikeTrack 收藏或取消收藏一首网易云曲目（/like）。
func (p *Provider) LikeTrack(ctx context.Context, cookie, trackID string, liked bool) error {
	trackID = strings.TrimSpace(trackID)
	if trackID == "" {
		return domain.ErrBadRequest("缺少曲目 id")
	}
	flag := "false"
	if liked {
		flag = "true"
	}
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/like",
		url.Values{"id": {trackID}, "like": {flag}}, nil, "")
	if err != nil {
		return err
	}
	var body struct {
		Code    int       `json:"code"`
		Msg     string    `json:"msg"`
		Message string    `json:"message"`
		Data    *riskData `json:"data"`
	}
	if err := decode(reply, &body); err != nil {
		return err
	}
	if body.Code < 0 {
		return riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
	}
	if body.Code == 301 {
		return domain.ErrUnauthorized("请先登录网易云").WithProvider(ProviderID)
	}
	if body.Code != 200 {
		return domain.NewError(http.StatusBadGateway, domain.CodeUpstreamError,
			"网易云收藏操作失败（code=%d）", body.Code).WithProvider(ProviderID)
	}
	return nil
}

// Discover 拉取网易云发现页（每日推荐 + 推荐歌单 + 排行榜）。
func (p *Provider) Discover(ctx context.Context, cookie string) (daily []domain.Track, playlists []domain.PlaylistRef, toplists []domain.PlaylistRef, err error) {
	if strings.TrimSpace(cookie) != "" {
		if reply, e := p.client.Call(ctx, cookie, http.MethodGet, "/recommend/songs", url.Values{}, nil, ""); e == nil {
			var dBody struct {
				Code int `json:"code"`
				Data struct {
					DailySongs []songHit `json:"dailySongs"`
				} `json:"data"`
			}
			if decode(reply, &dBody) == nil && dBody.Code == 200 {
				for _, hit := range dBody.Data.DailySongs {
					daily = append(daily, normalizeSong(hit))
				}
			}
		}
	}
	if reply, e := p.client.Call(ctx, cookie, http.MethodGet, "/personalized", url.Values{"limit": {"12"}}, nil, ""); e == nil {
		var pBody struct {
			Code   int `json:"code"`
			Result []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				PicURL     string `json:"picUrl"`
				TrackCount int    `json:"trackCount"`
			} `json:"result"`
		}
		if decode(reply, &pBody) == nil && pBody.Code == 200 {
			for _, r := range pBody.Result {
				playlists = append(playlists, domain.PlaylistRef{
					ID:         strconv.FormatInt(r.ID, 10),
					Name:       r.Name,
					CoverURL:   r.PicURL,
					TrackCount: r.TrackCount,
				})
			}
		}
	}
	if reply, e := p.client.Call(ctx, cookie, http.MethodGet, "/toplist", url.Values{}, nil, ""); e == nil {
		var tBody struct {
			Code int `json:"code"`
			List []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				CoverImgURL string `json:"coverImgUrl"`
				TrackCount  int    `json:"trackCount"`
				Description string `json:"description"`
			} `json:"list"`
		}
		if decode(reply, &tBody) == nil && tBody.Code == 200 {
			for _, t := range tBody.List {
				toplists = append(toplists, domain.PlaylistRef{
					ID:          strconv.FormatInt(t.ID, 10),
					Name:        t.Name,
					CoverURL:    t.CoverImgURL,
					TrackCount:  t.TrackCount,
					Description: t.Description,
				})
				if len(toplists) >= 12 {
					break
				}
			}
		}
	}
	return daily, playlists, toplists, nil
}
