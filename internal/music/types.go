// Package music defines the storage- and transport-agnostic contracts every
// music source (网易云音乐 today, QQ 音乐 / Spotify / Kugou tomorrow) implements.
//
// Two layers exist on purpose:
//
//   - Normalised types (Track, AlbumRef, SearchResult, …) so the app UI, the
//     agent and the playlist logic never learn a vendor's JSON schema.
//   - RawRequest/RawResponse escape hatch so an upstream-only capability can
//     still be reached through the gateway without waiting for a typed adapter.
package music

import (
	"context"
	"net/url"
	"time"
)

// Search kinds. Providers translate these into their own numeric codes.
const (
	KindSong     = "song"
	KindAlbum    = "album"
	KindArtist   = "artist"
	KindPlaylist = "playlist"
	KindMV       = "mv"
	KindLyric    = "lyric"
	KindUser     = "user"
	KindRadio    = "radio"
	KindVideo    = "video"
)

// ValidKind reports whether kind is a supported search kind.
func ValidKind(kind string) bool {
	switch kind {
	case KindSong, KindAlbum, KindArtist, KindPlaylist, KindMV, KindLyric, KindUser, KindRadio, KindVideo:
		return true
	default:
		return false
	}
}

// Login statuses returned by the QR flow.
const (
	LoginWaiting = "waiting" // 801 二维码未扫描
	LoginScanned = "scanned" // 802 已扫描待确认
	LoginSuccess = "success" // 803 授权成功
	LoginRefused = "refused" // 用户拒绝
	LoginExpired = "expired" // 800 二维码过期
	LoginUnknown = "unknown" // 上游返回了未识别的状态
)

// Info describes a provider for discovery endpoints.
type Info struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Homepage     string   `json:"homepage,omitempty"`
	Upstream     string   `json:"upstream,omitempty"`
	Capabilities []string `json:"capabilities"`
}

// Artist is a minimal artist reference.
type Artist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ArtistDetail is a richer artist payload used by artist search.
type ArtistDetail struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	AvatarURL string   `json:"avatarUrl,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	AlbumSize int      `json:"albumSize,omitempty"`
}

// AlbumRef references an album from a track or search hit.
type AlbumRef struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	CoverURL   string   `json:"coverUrl,omitempty"`
	Artists    []Artist `json:"artists,omitempty"`
	TrackCount int      `json:"trackCount,omitempty"`
	PublishMS  int64    `json:"publishAt,omitempty"`
}

// PlaylistRef references a playlist (歌单) or album collection.
type PlaylistRef struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CoverURL    string `json:"coverUrl,omitempty"`
	TrackCount  int    `json:"trackCount,omitempty"`
	Creator     string `json:"creator,omitempty"`
	Description string `json:"description,omitempty"`
	// Subscribed reports whether the signed-in user follows the playlist.
	Subscribed bool `json:"subscribed,omitempty"`
	// SpecialType marks vendor-managed playlists (网易云 5 = 我喜欢的音乐).
	SpecialType int `json:"specialType,omitempty"`
}

// Track is the normalised song record shared by every provider.
type Track struct {
	Provider   string   `json:"provider"`
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Aliases    []string `json:"aliases,omitempty"`
	Artists    []Artist `json:"artists"`
	Album      AlbumRef `json:"album"`
	DurationMS int64    `json:"durationMs"`
	// Fee mirrors the vendor paywall marker: 0 免费, 1 VIP, 4 付费专辑, 8 低音质免费.
	Fee int `json:"fee"`
	// Playable is a provider best-effort hint (fee 0/8 免登录可播).
	Playable bool   `json:"playable"`
	MV       string `json:"mv,omitempty"`
}

// SearchRequest is a normalised search query.
type SearchRequest struct {
	Query  string
	Kind   string
	Limit  int
	Offset int
}

// SearchResult carries the normalised hits of a single provider.
type SearchResult struct {
	Provider  string         `json:"provider"`
	Query     string         `json:"query"`
	Kind      string         `json:"kind"`
	Total     int            `json:"total"`
	Limit     int            `json:"limit"`
	Offset    int            `json:"offset"`
	HasMore   bool           `json:"hasMore"`
	Tracks    []Track        `json:"tracks,omitempty"`
	Albums    []AlbumRef     `json:"albums,omitempty"`
	Artists   []ArtistDetail `json:"artists,omitempty"`
	Playlists []PlaylistRef  `json:"playlists,omitempty"`
	FetchedAt time.Time      `json:"fetchedAt"`
}

// QRLogin is the payload a client needs to render a login QR code.
type QRLogin struct {
	Provider  string `json:"provider"`
	Key       string `json:"key"`
	QRURL     string `json:"qrUrl"`
	QRImage   string `json:"qrImage,omitempty"` // data:image/png;base64,…
	ExpiresIn int    `json:"expiresIn"`         // seconds, vendor hint
}

// Account is the signed-in user summary.
type Account struct {
	Provider  string `json:"provider"`
	UserID    string `json:"userId"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	Signature string `json:"signature,omitempty"`
	VIPType   int    `json:"vipType,omitempty"`
	VIPLabel  string `json:"vipLabel,omitempty"`
}

// LoginResult is the outcome of one login poll or one password login.
type LoginResult struct {
	Provider string   `json:"provider"`
	Status   string   `json:"status"`
	Code     int      `json:"code"`
	Message  string   `json:"message,omitempty"`
	Account  *Account `json:"account,omitempty"`
	// Cookie is the upstream credential the gateway must persist. It is never
	// serialised to clients.
	Cookie string `json:"-"`
}

// Credential is a password-style login payload.
type Credential struct {
	Phone    string
	Email    string
	Password string
	// MD5Password is accepted when a client already hashed the password.
	MD5Password string
	// CountryCode is the 86-style dialling prefix for phone logins.
	CountryCode string
}

// TrackPage is one page of a user-facing track collection.
type TrackPage struct {
	Provider  string    `json:"provider"`
	Kind      string    `json:"kind"` // "liked" | "playlist" | …
	Playlist  string    `json:"playlist,omitempty"`
	Total     int       `json:"total"`
	Limit     int       `json:"limit"`
	Offset    int       `json:"offset"`
	HasMore   bool      `json:"hasMore"`
	Tracks    []Track   `json:"tracks"`
	FetchedAt time.Time `json:"fetchedAt"`
}

// PlaylistDetail is a fully resolved playlist with its tracks.
type PlaylistDetail struct {
	Provider  string      `json:"provider"`
	Playlist  PlaylistRef `json:"playlist"`
	Total     int         `json:"total"`
	Limit     int         `json:"limit"`
	Offset    int         `json:"offset"`
	HasMore   bool        `json:"hasMore"`
	Tracks    []Track     `json:"tracks"`
	FetchedAt time.Time   `json:"fetchedAt"`
}

// RawRequest is an untranslated upstream call.
type RawRequest struct {
	Method      string
	Route       string // upstream route without leading slash, e.g. "song/url/v1"
	Query       url.Values
	Body        []byte
	ContentType string
}

// RawResponse is the upstream reply.
type RawResponse struct {
	Status      int
	ContentType string
	Body        []byte
	// Cookie is the merged provider cookie after the call (may be unchanged).
	Cookie string
	// URL is the upstream URL, useful for logs and debugging.
	URL string
}

// Provider is the contract every music source implements.
//
// cookie is always the provider-scoped credential string ("k=v; k2=v2") that
// the gateway stored for the current session; providers must treat it as
// opaque and echo the merged value back through LoginResult.Cookie /
// RawResponse.Cookie when the upstream rotated it.
type Provider interface {
	Info() Info
	Health(ctx context.Context) error
	BeginQRLogin(ctx context.Context, cookie string) (*QRLogin, error)
	PollQRLogin(ctx context.Context, cookie string, key string) (*LoginResult, error)
	Account(ctx context.Context, cookie string) (*Account, error)
	Search(ctx context.Context, cookie string, req SearchRequest) (*SearchResult, error)
	Raw(ctx context.Context, cookie string, req RawRequest) (*RawResponse, error)
}

// PasswordAuthenticator is an optional capability: 手机号/邮箱 + 密码登录.
type PasswordAuthenticator interface {
	LoginByPassword(ctx context.Context, cookie string, cred Credential) (*LoginResult, error)
}

// RouteLister is an optional capability: expose the upstream route table so
// clients can discover advanced endpoints.
type RouteLister interface {
	Routes() []string
}

// LibraryProvider is an optional capability: the signed-in user's own library
// (我喜欢的音乐 / 订阅歌单 / 歌单内容). userID comes from Account.
type LibraryProvider interface {
	LikedTracks(ctx context.Context, cookie, userID string, limit, offset int) (*TrackPage, error)
	UserPlaylists(ctx context.Context, cookie, userID string) ([]PlaylistRef, error)
	PlaylistTracks(ctx context.Context, cookie, playlistID string, limit, offset int) (*PlaylistDetail, error)
}

// LikeProvider is an optional capability: 收藏或取消收藏单曲.
type LikeProvider interface {
	LikeTrack(ctx context.Context, cookie, trackID string, liked bool) error
}

// DiscoverProvider is an optional capability: 发现页（每日推荐 / 推荐歌单 / 排行榜）.
type DiscoverProvider interface {
	Discover(ctx context.Context, cookie string) (daily []Track, playlists []PlaylistRef, toplists []PlaylistRef, err error)
}
