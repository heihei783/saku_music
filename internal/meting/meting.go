// Package meting 只保留 Meting 协议的表示层：把领域模型编成 Meting 的 JSON 形状。
//
// 这里不做任何网络请求、缓存或平台判断——那些在 catalog（应用服务）与
// adapter/<platform>（具体平台）里。换一种对外协议时，只需要替换本包。
package meting

import "github.com/heihei783/saku_music/internal/catalog"

// Track 是 Meting 的曲目 DTO。
type Track struct {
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

// MediaURL 是 type=url 的响应。
type MediaURL struct {
	URL  string `json:"url"`
	Size int64  `json:"size"`
	BR   int    `json:"br"`
}

// Lyric 是 type=lyric 的响应。
type Lyric struct {
	Lyric  string `json:"lyric"`
	TLyric string `json:"tlyric"`
}

// Pic 是 type=pic 的响应。
type Pic struct {
	URL string `json:"url"`
}

// Tracks 把领域曲目批量转成 DTO。
func Tracks(items []catalog.Item) []Track {
	out := make([]Track, 0, len(items))
	for _, item := range items {
		out = append(out, TrackFrom(item))
	}
	return out
}

// TrackFrom 转换单条曲目。
func TrackFrom(item catalog.Item) Track {
	artists := item.Artists
	if artists == nil {
		artists = []string{}
	}
	return Track{
		ID: item.ID, Name: item.Name, Artist: artists, Album: item.Album,
		PicID: item.PicID, URLID: item.URLID, LyricID: item.LyricID,
		Source: string(item.Source), Pic: item.Pic,
	}
}

// Media 转换播放地址；nil 按 Meting 约定给空地址。
func Media(media *catalog.Media) MediaURL {
	if media == nil {
		return MediaURL{BR: -1}
	}
	return MediaURL{URL: media.URL, Size: media.Size, BR: media.BR}
}

// Lyrics 转换歌词。
func Lyrics(lyrics *catalog.Lyrics) Lyric {
	if lyrics == nil {
		return Lyric{}
	}
	return Lyric{Lyric: lyrics.Lyric, TLyric: lyrics.TLyric}
}

// Picture 转换封面。
func Picture(picture *catalog.Picture) Pic {
	if picture == nil {
		return Pic{}
	}
	return Pic{URL: picture.URL}
}
