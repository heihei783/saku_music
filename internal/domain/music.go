// Package domain defines the pure, dependency-free domain models, error types,
// and port interfaces shared across the gateway.
package domain

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"sync"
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
	LoginWaiting = "waiting"
	LoginScanned = "scanned"
	LoginSuccess = "success"
	LoginRefused = "refused"
	LoginExpired = "expired"
	LoginUnknown = "unknown"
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
	Subscribed  bool   `json:"subscribed,omitempty"`
	SpecialType int    `json:"specialType,omitempty"`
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
	Fee        int      `json:"fee"`
	Playable   bool     `json:"playable"`
	MV         string   `json:"mv,omitempty"`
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
	QRImage   string `json:"qrImage,omitempty"`
	ExpiresIn int    `json:"expiresIn"`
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
	Cookie   string   `json:"-"`
}

// Credential is a password-style login payload.
type Credential struct {
	Phone       string
	Email       string
	Password    string
	MD5Password string
	CountryCode string
}

// TrackPage is one page of a user-facing track collection.
type TrackPage struct {
	Provider  string    `json:"provider"`
	Kind      string    `json:"kind"`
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
	Route       string
	Query       url.Values
	Body        []byte
	ContentType string
}

// RawResponse is the upstream reply.
type RawResponse struct {
	Status      int
	ContentType string
	Body        []byte
	Cookie      string
	URL         string
}

// Provider is the contract every music source implements.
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

// RouteLister is an optional capability: expose the upstream route table.
type RouteLister interface {
	Routes() []string
}

// LibraryProvider is an optional capability: the signed-in user's own library.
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

/* ------------------------------------------------------------------- errors */

const (
	CodeBadRequest          = "bad_request"
	CodeNotFound            = "not_found"
	CodeUnauthorized        = "unauthorized"
	CodeNotSupported        = "not_supported"
	CodeProviderNotFound    = "provider_not_found"
	CodeUpstreamUnavailable = "upstream_unavailable"
	CodeUpstreamError       = "upstream_error"
	CodeTimeout             = "timeout"
	CodeInternal            = "internal"
	CodeRiskControl         = "risk_control"
)

// Error is the gateway's transport-agnostic error.
type Error struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Provider string `json:"provider,omitempty"`
	HTTP     int    `json:"-"`
	Cause    error  `json:"-"`
}

func (e *Error) Error() string {
	if e.Provider != "" {
		return fmt.Sprintf("%s/%s: %s", e.Provider, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func NewError(httpStatus int, code, format string, args ...any) *Error {
	return &Error{HTTP: httpStatus, Code: code, Message: fmt.Sprintf(format, args...)}
}

func WrapError(httpStatus int, code string, cause error, format string, args ...any) *Error {
	return &Error{HTTP: httpStatus, Code: code, Message: fmt.Sprintf(format, args...), Cause: cause}
}

func (e *Error) WithProvider(provider string) *Error {
	if e == nil {
		return nil
	}
	clone := *e
	clone.Provider = provider
	return &clone
}

func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) && e.HTTP != 0 {
		return e.HTTP
	}
	return http.StatusInternalServerError
}

func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Code != "" {
		return e.Code
	}
	return CodeInternal
}

func MessageOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Message
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func ErrBadRequest(format string, args ...any) *Error {
	return NewError(http.StatusBadRequest, CodeBadRequest, format, args...)
}

func ErrUnauthorized(format string, args ...any) *Error {
	return NewError(http.StatusUnauthorized, CodeUnauthorized, format, args...)
}

func ErrNotSupported(format string, args ...any) *Error {
	return NewError(http.StatusNotImplemented, CodeNotSupported, format, args...)
}

/* ----------------------------------------------------------------- registry */

// Registry holds every configured provider.
type Registry struct {
	mu    sync.RWMutex
	byID  map[string]Provider
	order []string
}

func NewRegistry() *Registry {
	return &Registry{byID: make(map[string]Provider)}
}

func (r *Registry) Add(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.Info().ID
	if _, exists := r.byID[id]; !exists {
		r.order = append(r.order, id)
	}
	r.byID[id] = p
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byID[id]
	return p, ok
}

func (r *Registry) MustGet(id string) (Provider, error) {
	if p, ok := r.Get(id); ok {
		return p, nil
	}
	return nil, NewError(404, CodeProviderNotFound, "未知的音乐提供方 %q", id)
}

func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		if p, ok := r.byID[id]; ok {
			out = append(out, p)
		}
	}
	return out
}

func (r *Registry) IDs() []string {
	all := r.All()
	out := make([]string, 0, len(all))
	for _, p := range all {
		out = append(out, p.Info().ID)
	}
	sort.Strings(out)
	return out
}

func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byID)
}
