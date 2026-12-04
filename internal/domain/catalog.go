package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Platform 是平台标识。
type Platform string

const (
	Netease Platform = "netease"
	Tencent Platform = "tencent"
	Kugou   Platform = "kugou"
)

// Platforms 返回内置平台列表。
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

// CatalogKind 是曲库查询类型。
type CatalogKind string

const (
	CatalogSearch   CatalogKind = "search"
	CatalogSong     CatalogKind = "song"
	CatalogAlbum    CatalogKind = "album"
	CatalogArtist   CatalogKind = "artist"
	CatalogPlaylist CatalogKind = "playlist"
	CatalogURL      CatalogKind = "url"
	CatalogLyric    CatalogKind = "lyric"
	CatalogPic      CatalogKind = "pic"
)

// ParseCatalogKind 把外部字符串解析成 CatalogKind。
func ParseCatalogKind(s string) (CatalogKind, bool) {
	switch CatalogKind(s) {
	case CatalogSearch, CatalogSong, CatalogAlbum, CatalogArtist, CatalogPlaylist, CatalogURL, CatalogLyric, CatalogPic:
		return CatalogKind(s), true
	default:
		return "", false
	}
}

// CatalogItem 是跨平台统一的曲目（用于 Meting 与曲库适配器）。
type CatalogItem struct {
	ID         string
	Name       string
	Artists    []string
	Album      string
	PicID      string
	URLID      string
	LyricID    string
	Source     Platform
	Pic        string
	DurationMS int64
}

// CatalogMedia 是播放地址。
type CatalogMedia struct {
	URL  string
	Size int64
	BR   int
}

// CatalogLyrics 是歌词。
type CatalogLyrics struct {
	Lyric  string
	TLyric string
}

// CatalogPicture 是封面。
type CatalogPicture struct{ URL string }

// CatalogOptions 是曲库查询参数。
type CatalogOptions struct {
	Page     int
	Limit    int
	BR       int
	Size     int
	Cookie   string
	OnCookie func(cookies []string)
}

// CatalogResult 是一类曲库查询的结果。
type CatalogResult struct {
	Items   []CatalogItem
	Media   *CatalogMedia
	Lyrics  *CatalogLyrics
	Picture *CatalogPicture
	Raw     []byte
}

// CatalogCapabilities 描述平台支持哪些 CatalogKind。
type CatalogCapabilities map[CatalogKind]bool

// Supports 判断能力。
func (c CatalogCapabilities) Supports(kind CatalogKind) bool { return c[kind] }

// CatalogAdapter 是一个平台的曲库查询/播放适配器端口。
type CatalogAdapter interface {
	Platform() Platform
	Capabilities() CatalogCapabilities
	Search(ctx context.Context, keyword string, opt CatalogOptions) (CatalogResult, error)
	Fetch(ctx context.Context, kind CatalogKind, id string, opt CatalogOptions) (CatalogResult, error)
}

// CatalogCode 是曲库领域错误码。
type CatalogCode string

const (
	CatalogBadRequest  CatalogCode = "bad_request"
	CatalogUnsupported CatalogCode = "unsupported"
	CatalogRisk        CatalogCode = "risk_control"
	CatalogUpstream    CatalogCode = "upstream_error"
	CatalogNotFound    CatalogCode = "not_found"
)

// CatalogError 是曲库领域错误。
type CatalogError struct {
	Code     CatalogCode
	Message  string
	Platform Platform
	Link     string
	cause    error
}

func (e *CatalogError) Error() string {
	prefix := string(e.Platform)
	if prefix != "" {
		prefix += "/"
	}
	return prefix + string(e.Code) + ": " + e.Message
}

func (e *CatalogError) Unwrap() error { return e.cause }

func (e *CatalogError) HTTPStatus() int {
	switch e.Code {
	case CatalogBadRequest:
		return http.StatusBadRequest
	case CatalogUnsupported:
		return http.StatusNotImplemented
	case CatalogRisk:
		return http.StatusTooManyRequests
	case CatalogNotFound:
		return http.StatusNotFound
	default:
		return http.StatusBadGateway
	}
}

func NewCatalogError(code CatalogCode, platform Platform, format string, args ...any) *CatalogError {
	return &CatalogError{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...)}
}

func WrapCatalogError(code CatalogCode, platform Platform, cause error, format string, args ...any) *CatalogError {
	return &CatalogError{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...), cause: cause}
}

func UnsupportedCatalog(platform Platform, kind CatalogKind) *CatalogError {
	return &CatalogError{
		Code:     CatalogUnsupported,
		Platform: platform,
		Message:  fmt.Sprintf("%s 不支持 %s", platform, kind),
	}
}

func AsCatalogError(err error) (*CatalogError, bool) {
	var target *CatalogError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

func IsCatalogRisk(err error) bool {
	e, ok := AsCatalogError(err)
	return ok && e.Code == CatalogRisk
}
