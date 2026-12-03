// Package catalog 是音乐能力的领域层：只有模型、端口（接口）和应用服务，
// 不 import 任何传输层或具体平台实现。
//
// 依赖方向：
//
//	httpapi  ──▶ catalog ◀── adapter/netease, adapter/tencent, …
//	meting(DTO) ──▶ catalog
//
// 具体平台只实现 catalog.Adapter，新增平台不需要改服务、handler 或 DTO。
package catalog

import "context"

// Platform 是平台标识。
type Platform string

const (
	Netease Platform = "netease"
	Tencent Platform = "tencent"
	Kugou   Platform = "kugou"
)

// Platforms 返回内置平台列表（仅用于提示与校验白名单，注册表才是真相）。
func Platforms() []Platform { return []Platform{Netease, Tencent, Kugou} }

// ParsePlatform 把外部字符串解析成 Platform。
func ParsePlatform(s string) (Platform, bool) {
	switch Platform(s) {
	case Netease, Tencent, Kugou:
		return Platform(s), true
	default:
		return "", false
	}
}

// Kind 是查询类型。
type Kind string

const (
	KindSearch   Kind = "search"
	KindSong     Kind = "song"
	KindAlbum    Kind = "album"
	KindArtist   Kind = "artist"
	KindPlaylist Kind = "playlist"
	KindURL      Kind = "url"
	KindLyric    Kind = "lyric"
	KindPic      Kind = "pic"
)

// ParseKind 把外部字符串解析成 Kind。
func ParseKind(s string) (Kind, bool) {
	switch Kind(s) {
	case KindSearch, KindSong, KindAlbum, KindArtist, KindPlaylist, KindURL, KindLyric, KindPic:
		return Kind(s), true
	default:
		return "", false
	}
}

// Item 是跨平台统一的曲目。字段与 Meting 的输出一一对应，
// 但不包含任何 JSON 标签——怎么序列化是表示层的事。
type Item struct {
	ID      string
	Name    string
	Artists []string
	Album   string
	PicID   string
	URLID   string
	LyricID string
	Source  Platform
	// Pic 是可直接使用的封面地址（平台能免费给出时才有）。
	Pic string
	// DurationMS 是时长（毫秒）；平台不提供时为 0。
	DurationMS int64
}

// Media 是播放地址。
type Media struct {
	URL  string
	Size int64
	BR   int
}

// Lyrics 是歌词。
type Lyrics struct {
	Lyric  string
	TLyric string
}

// Picture 是封面。
type Picture struct{ URL string }

// Options 是查询参数，按 Kind 取用其中的字段。
type Options struct {
	Page  int
	Limit int
	BR    int
	Size  int
	// Cookie 是调用方在该平台的登录态（由网关从会话里取），匿名为空。
	Cookie string
	// OnCookie 在适配器拿到上游下发的 Set-Cookie 时回调（用于把轮换的令牌写回会话）。
	OnCookie func(cookies []string)
}

// Result 是一类查询的结果。Raw 保留上游原始响应，供 format=false 透传与排障。
type Result struct {
	Items   []Item
	Media   *Media
	Lyrics  *Lyrics
	Picture *Picture
	Raw     []byte
}

// Capabilities 描述平台支持哪些 Kind。
type Capabilities map[Kind]bool

// Supports 判断能力。
func (c Capabilities) Supports(kind Kind) bool { return c[kind] }

// Adapter 是一个平台的完整实现。
//
// 只保留两个方法：Search 与 Fetch。平台内部按 Kind 分派，新增 Kind 不会
// 逼着所有平台改接口（只会在 Capabilities 里声明不支持）。
type Adapter interface {
	Platform() Platform
	Capabilities() Capabilities
	Search(ctx context.Context, keyword string, opt Options) (Result, error)
	Fetch(ctx context.Context, kind Kind, id string, opt Options) (Result, error)
}
