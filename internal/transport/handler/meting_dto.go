// Package meting 只保留 Meting 协议的表示层：把领域模型编成 Meting 的 JSON 形状。
//
// 这里不做任何网络请求、缓存或平台判断——那些在 catalog（应用服务）与
// adapter/<platform>（具体平台）里。换一种对外协议时，只需要替换本包。
package handler

import "github.com/heihei783/saku_music/internal/domain"

// MetingTrack 是 Meting 的曲目 DTO。
type MetingTrack struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Artist  []string `json:"artist"`
	Album   string   `json:"album"`
	PicID   string   `json:"pic_id"`
	URLID   string   `json:"url_id"`
	LyricID string   `json:"lyric_id"`
	Source  string   `json:"source"`
	Pic     string   `json:"pic,omitempty"`
}

// MetingMediaURL 是 type=url 的响应。
type MetingMediaURL struct {
	URL  string `json:"url"`
	Size int64  `json:"size"`
	BR   int    `json:"br"`
}

// MetingLyric 是 type=lyric 的响应。
type MetingLyric struct {
	Lyric  string `json:"lyric"`
	TLyric string `json:"tlyric"`
}

// MetingPic 是 type=pic 的响应。
type MetingPic struct {
	URL string `json:"url"`
}

// Tracks 把领域曲目批量转成 DTO。
func metingTracks(items []domain.CatalogItem) []MetingTrack {
	out := make([]MetingTrack, 0, len(items))
	for _, item := range items {
		out = append(out, metingTrackFrom(item))
	}
	return out
}

// TrackFrom 转换单条曲目。
func metingTrackFrom(item domain.CatalogItem) MetingTrack {
	artists := item.Artists
	if artists == nil {
		artists = []string{}
	}
	return MetingTrack{
		ID: item.ID, Name: item.Name, Artist: artists, Album: item.Album,
		PicID: item.PicID, URLID: item.URLID, LyricID: item.LyricID,
		Source: string(item.Source), Pic: item.Pic,
	}
}

// Media 转换播放地址；nil 按 Meting 约定给空地址。
func metingMedia(media *domain.CatalogMedia) MetingMediaURL {
	if media == nil {
		return MetingMediaURL{BR: -1}
	}
	return MetingMediaURL{URL: media.URL, Size: media.Size, BR: media.BR}
}

// Lyrics 转换歌词。
func metingLyrics(lyrics *domain.CatalogLyrics) MetingLyric {
	if lyrics == nil {
		return MetingLyric{}
	}
	return MetingLyric{Lyric: lyrics.Lyric, TLyric: lyrics.TLyric}
}

// Picture 转换封面。
func metingPicture(picture *domain.CatalogPicture) MetingPic {
	if picture == nil {
		return MetingPic{}
	}
	return MetingPic{URL: picture.URL}
}
