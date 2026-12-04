package kugou

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/infra/httpx"
	"github.com/heihei783/saku_music/internal/domain"
)

// 酷狗的个人库：/user/playlist 拿自建 + 收藏歌单，/playlist/track/all 拿歌单曲目。
// 酷狗没有单独的"我喜欢"接口 —— 它就是用户歌单里的一个内置歌单（名字含"我喜欢"），
// 所以 liked 需要先列歌单再按名字找。

type kugouSinger struct {
	Name string `json:"name"`
	ID   any    `json:"id"`
}

type kugouAlbum struct {
	Name string `json:"name"`
	ID   any    `json:"id"`
}

// kugouSong 是 /playlist/track/all 里 data.songs 的元素（字段名实测于 sidecar）。
type kugouSong struct {
	Hash      string          `json:"hash"`
	Name      string          `json:"name"`
	Timelen   int64           `json:"timelen"`
	AlbumID   any             `json:"album_id"`
	Cover     string          `json:"cover"`
	AlbumInfo kugouAlbum      `json:"albuminfo"`
	Singer    json.RawMessage `json:"singerinfo"`
	Privilege int             `json:"privilege"`
	FeeType   int             `json:"feetype"`
	Remark    string          `json:"remark"`
}

// singers 兼容 singerinfo 是单个对象还是数组两种写法。
func (s kugouSong) singers() []kugouSinger {
	raw := strings.TrimSpace(string(s.Singer))
	if raw == "" || raw == "null" {
		return nil
	}
	var list []kugouSinger
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list
	}
	var one kugouSinger
	if err := json.Unmarshal([]byte(raw), &one); err == nil && one.Name != "" {
		return []kugouSinger{one}
	}
	return nil
}

func (s kugouSong) track() domain.Track {
	albumID := firstNonEmpty(scalar(s.AlbumInfo.ID), scalar(s.AlbumID))
	fee := s.FeeType
	if fee == 0 && s.Privilege == 10 {
		fee = 1
	}
	track := domain.Track{
		Provider: "kugou",
		ID:       s.Hash,
		Title:    s.Name,
		Album:    domain.AlbumRef{ID: albumID, Name: s.AlbumInfo.Name},
		Fee:      fee,
		Playable: fee == 0 && (s.Privilege == 0 || s.Privilege == 8),
	}
	if s.Timelen > 0 {
		// timelen 是毫秒
		track.DurationMS = s.Timelen
	}
	for _, singer := range s.singers() {
		if singer.Name != "" {
			track.Artists = append(track.Artists, domain.Artist{Name: singer.Name, ID: scalar(singer.ID)})
		}
	}
	if track.Album.CoverURL == "" {
		track.Album.CoverURL = strings.ReplaceAll(firstNonEmpty(s.Cover), "{size}", "400")
	}
	return track
}

// PlaylistTracks 读一个歌单的曲目（page 从 1 开始）。
func (c *Client) PlaylistTracks(ctx context.Context, cookie, id string, page, pagesize int) (domain.TrackPage, error) {
	if page <= 0 {
		page = 1
	}
	if pagesize <= 0 {
		pagesize = 100
	}
	raw, err := c.get(ctx, "/playlist/track/all", url.Values{
		"id":       {id},
		"page":     {strconv.Itoa(page)},
		"pagesize": {strconv.Itoa(pagesize)},
	}, cookie)
	if err != nil && len(raw) == 0 {
		return domain.TrackPage{}, err
	}
	var resp struct {
		Status int `json:"status"`
		Data   struct {
			Count int         `json:"count"`
			Songs []kugouSong `json:"songs"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.TrackPage{}, err
	}
	offset := (page - 1) * pagesize
	page2 := domain.TrackPage{
		Provider: "kugou", Kind: "playlist", Limit: pagesize, Offset: offset,
		Total: resp.Data.Count, HasMore: offset+len(resp.Data.Songs) < resp.Data.Count,
	}
	for _, song := range resp.Data.Songs {
		if track := song.track(); track.ID != "" && track.Title != "" {
			page2.Tracks = append(page2.Tracks, track)
		}
	}
	return page2, nil
}

// LikedPlaylist 在用户歌单里找内置的"我喜欢"。
//
// 酷狗的字段：自建歌单有 specialname（"我喜欢"就是它），收藏歌单只有 name。
func (c *Client) LikedPlaylist(ctx context.Context, cookie string) (domain.PlaylistRef, bool, error) {
	lists, err := c.UserPlaylists(ctx, cookie)
	if err != nil {
		return domain.PlaylistRef{}, false, err
	}
	for _, list := range lists {
		name := strings.TrimSpace(list.Name)
		if strings.Contains(name, "我喜欢") || strings.Contains(strings.ToLower(name), "like") {
			return list, true, nil
		}
	}
	return domain.PlaylistRef{}, false, nil
}

// LikedTracks 读"我喜欢"（先定位内置歌单，再按页读曲目）。
func (c *Client) LikedTracks(ctx context.Context, cookie string, page, pagesize int) (domain.TrackPage, error) {
	list, ok, err := c.LikedPlaylist(ctx, cookie)
	if err != nil {
		return domain.TrackPage{}, err
	}
	if !ok {
		return domain.TrackPage{Provider: "kugou", Kind: "liked"}, nil
	}
	result, err := c.PlaylistTracks(ctx, cookie, list.ID, page, pagesize)
	if err != nil {
		return domain.TrackPage{}, err
	}
	result.Kind = "liked"
	return result, nil
}

// LikeSong 收藏或取消收藏酷狗曲目（操作内置「我喜欢」歌单）。
func (c *Client) LikeSong(ctx context.Context, cookie, hash, title string, liked bool) error {
	raw, err := c.get(ctx, "/user/playlist", url.Values{"page": {"1"}, "pagesize": {"100"}}, cookie)
	if err != nil && len(raw) == 0 {
		return err
	}
	var plResp struct {
		Data struct {
			Info []struct {
				ListID             any    `json:"listid"`
				GlobalCollectionID string `json:"global_collection_id"`
				SpecialName        string `json:"specialname"`
				Name               string `json:"name"`
			} `json:"info"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &plResp); err != nil {
		return err
	}
	listID, gid := "", ""
	for _, entry := range plResp.Data.Info {
		name := strings.TrimSpace(firstNonEmpty(entry.SpecialName, entry.Name))
		if strings.Contains(name, "我喜欢") || strings.Contains(strings.ToLower(name), "like") {
			listID = scalar(entry.ListID)
			gid = entry.GlobalCollectionID
			break
		}
	}
	if listID == "" {
		return domain.NewError(http.StatusNotFound, domain.CodeNotFound, "未找到酷狗「我喜欢」歌单").WithProvider("kugou")
	}
	if liked {
		if strings.TrimSpace(title) == "" {
			title = hash
		}
		_, err := c.get(ctx, "/playlist/tracks/add", url.Values{
			"listid": {listID},
			"data":   {title + "|" + strings.ToLower(hash) + "|0|0"},
		}, cookie)
		return err
	}
	// 取消收藏需要 fileid：从「我喜欢」歌单里查出该 hash 对应的 fileid。
	if gid == "" {
		return domain.NewError(http.StatusBadRequest, domain.CodeBadRequest, "缺少酷狗歌单标识").WithProvider("kugou")
	}
	trRaw, err := c.get(ctx, "/playlist/track/all", url.Values{"id": {gid}, "page": {"1"}, "pagesize": {"500"}}, cookie)
	if err != nil && len(trRaw) == 0 {
		return err
	}
	var trResp struct {
		Data struct {
			Songs []struct {
				Hash   string `json:"hash"`
				FileID any    `json:"fileid"`
			} `json:"songs"`
		} `json:"data"`
	}
	if err := httpx.JSON(trRaw, &trResp); err != nil {
		return err
	}
	fileID := ""
	target := strings.ToLower(strings.TrimSpace(hash))
	for _, s := range trResp.Data.Songs {
		if strings.ToLower(strings.TrimSpace(s.Hash)) == target {
			fileID = scalar(s.FileID)
			break
		}
	}
	if fileID == "" {
		return nil
	}
	_, err = c.get(ctx, "/playlist/tracks/del", url.Values{
		"listid":  {listID},
		"fileids": {fileID},
	}, cookie)
	return err
}

// RankSongs 读酷狗排行榜曲目（/rank/audio）。
func (c *Client) RankSongs(ctx context.Context, rankID string, page, pagesize int) (domain.PlaylistDetail, error) {
	if page <= 0 {
		page = 1
	}
	if pagesize <= 0 {
		pagesize = 100
	}
	raw, err := c.get(ctx, "/rank/audio", url.Values{
		"rankid": {rankID}, "page": {strconv.Itoa(page)}, "pagesize": {strconv.Itoa(pagesize)},
	}, "")
	if err != nil && len(raw) == 0 {
		return domain.PlaylistDetail{}, err
	}
	var resp struct {
		Data struct {
			Total    int `json:"total"`
			SongList []struct {
				Hash       string `json:"hash"`
				SongName   string `json:"songname"`
				AuthorName string `json:"author_name"`
				AlbumName  string `json:"album_name"`
				AlbumID    any    `json:"album_id"`
				Timelen    int64  `json:"timelength"`
				SizableCov string `json:"sizable_cover"`
			} `json:"songlist"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.PlaylistDetail{}, err
	}
	offset := (page - 1) * pagesize
	detail := domain.PlaylistDetail{
		Provider: "kugou",
		Playlist: domain.PlaylistRef{ID: "rank:" + rankID, Name: "酷狗排行榜", TrackCount: resp.Data.Total},
		Total:    resp.Data.Total, Limit: pagesize, Offset: offset,
		HasMore: offset+len(resp.Data.SongList) < resp.Data.Total,
	}
	for _, s := range resp.Data.SongList {
		if s.Hash == "" || s.SongName == "" {
			continue
		}
		var artists []domain.Artist
		for _, part := range strings.Split(s.AuthorName, "、") {
			if p := strings.TrimSpace(part); p != "" {
				artists = append(artists, domain.Artist{Name: p})
			}
		}
		detail.Tracks = append(detail.Tracks, domain.Track{
			Provider:   "kugou",
			ID:         s.Hash,
			Title:      s.SongName,
			Artists:    artists,
			Album:      domain.AlbumRef{ID: scalar(s.AlbumID), Name: s.AlbumName, CoverURL: strings.ReplaceAll(s.SizableCov, "{size}", "400")},
			DurationMS: s.Timelen,
			Playable:   true,
		})
	}
	return detail, nil
}

// Discover 拉取酷狗发现页（每日推荐 + 推荐歌单 + 排行榜）。
func (c *Client) Discover(ctx context.Context, cookie string) (daily []domain.Track, playlists []domain.PlaylistRef, toplists []domain.PlaylistRef, err error) {
	if strings.TrimSpace(cookie) != "" {
		if raw, e := c.get(ctx, "/everyday/recommend", url.Values{}, cookie); e == nil || len(raw) > 0 {
			var dResp struct {
				Data struct {
					SongList []struct {
						Hash        string `json:"hash"`
						SongName    string `json:"songname"`
						AuthorName  string `json:"author_name"`
						AlbumName   string `json:"album_name"`
						AlbumID     any    `json:"album_id"`
						TimeLength  int64  `json:"time_length"`
						SizableCov  string `json:"sizable_cover"`
					} `json:"song_list"`
				} `json:"data"`
			}
			if httpx.JSON(raw, &dResp) == nil {
				for _, s := range dResp.Data.SongList {
					if s.Hash == "" || s.SongName == "" {
						continue
					}
					var artists []domain.Artist
					for _, part := range strings.Split(s.AuthorName, "、") {
						if p := strings.TrimSpace(part); p != "" {
							artists = append(artists, domain.Artist{Name: p})
						}
					}
					daily = append(daily, domain.Track{
						Provider:   "kugou",
						ID:         s.Hash,
						Title:      s.SongName,
						Artists:    artists,
						Album:      domain.AlbumRef{ID: scalar(s.AlbumID), Name: s.AlbumName, CoverURL: strings.ReplaceAll(s.SizableCov, "{size}", "400")},
						DurationMS: s.TimeLength,
						Playable:   true,
					})
				}
			}
		}
	}
	if raw, e := c.get(ctx, "/top/playlist", url.Values{"pagesize": {"12"}}, cookie); e == nil || len(raw) > 0 {
		var pResp struct {
			Data struct {
				SpecialList []struct {
					GID       string `json:"global_collection_id"`
					Name      string `json:"specialname"`
					ImgURL    string `json:"imgurl"`
					Flexible  string `json:"flexible_cover"`
					SongCount int    `json:"song_count"`
					Nickname  string `json:"nickname"`
				} `json:"special_list"`
			} `json:"data"`
		}
		if httpx.JSON(raw, &pResp) == nil {
			for _, p := range pResp.Data.SpecialList {
				if p.GID == "" || p.Name == "" {
					continue
				}
				cover := strings.ReplaceAll(firstNonEmpty(p.ImgURL, p.Flexible), "{size}", "400")
				playlists = append(playlists, domain.PlaylistRef{
					ID: p.GID, Name: p.Name, CoverURL: cover, TrackCount: p.SongCount, Creator: p.Nickname,
				})
			}
		}
	}
	if raw, e := c.get(ctx, "/rank/list", url.Values{}, ""); e == nil || len(raw) > 0 {
		var rResp struct {
			Data struct {
				Info []struct {
					RankID    any    `json:"rankid"`
					RankName  string `json:"rankname"`
					ImgURL    string `json:"imgurl"`
					SongCount int    `json:"song_count"`
				} `json:"info"`
			} `json:"data"`
		}
		if httpx.JSON(raw, &rResp) == nil {
			for _, r := range rResp.Data.Info {
				id := scalar(r.RankID)
				if id == "" || r.RankName == "" {
					continue
				}
				toplists = append(toplists, domain.PlaylistRef{
					ID:         "rank:" + id,
					Name:       r.RankName,
					CoverURL:   strings.ReplaceAll(r.ImgURL, "{size}", "400"),
					TrackCount: r.SongCount,
				})
				if len(toplists) >= 12 {
					break
				}
			}
		}
	}
	return daily, playlists, toplists, nil
}

// VIPCheckinResult 是酷狗概念版每日签到领 VIP 的结果。
type VIPCheckinResult struct {
	OK         bool   `json:"ok"`
	ReceiveDay string `json:"receiveDay"`
	Upgraded   bool   `json:"upgraded"`
	Message    string `json:"message"`
}

// CheckinVIP 调用酷狗概念版每日领一天 VIP（/youth/day/vip）并尝试升级畅听 VIP（/youth/day/vip/upgrade）。
func (c *Client) CheckinVIP(ctx context.Context, cookie string) (VIPCheckinResult, error) {
	day := time.Now().Format("2006-01-02")
	res := VIPCheckinResult{ReceiveDay: day}

	raw, err := c.get(ctx, "/youth/day/vip", url.Values{"receive_day": {day}}, cookie)
	if err != nil && len(raw) == 0 {
		return res, err
	}
	var resp struct {
		Status    int    `json:"status"`
		ErrorCode int    `json:"error_code"`
		ErrorMsg  string `json:"error_msg"`
		Data      any    `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return res, err
	}
	if resp.Status != 1 && resp.ErrorCode != 0 {
		if resp.ErrorCode == 131001 {
			res.OK = true
			res.Message = "今日已领取酷狗 VIP（" + day + "）"
		} else {
			msg := strings.TrimSpace(resp.ErrorMsg)
			if msg == "" {
				if s, ok := resp.Data.(string); ok && s != "" {
					msg = s
				} else {
					msg = "领取失败（code=" + strconv.Itoa(resp.ErrorCode) + "）"
				}
			}
			res.Message = msg
			return res, nil
		}
	} else {
		res.OK = true
		res.Message = "已领取今日概念版 VIP（" + day + "）"
	}

	// 顺带尝试升级成畅听 VIP
	if upRaw, upErr := c.get(ctx, "/youth/day/vip/upgrade", url.Values{}, cookie); upErr == nil || len(upRaw) > 0 {
		var upResp struct {
			Status int `json:"status"`
		}
		if httpx.JSON(upRaw, &upResp) == nil && upResp.Status == 1 {
			res.Upgraded = true
			res.Message += "，已升级畅听 VIP"
		}
	}
	return res, nil
}
