// Package auth 是账号域的领域层：扫码登录、cookie 登录、账号资料。
//
// 与 catalog（曲库检索）并列，互不依赖：
//
//	httpapi ──▶ auth ◀── auth/netease, auth/qq, auth/kugou, auth/kuwo
//
// 各平台的登录细节（ptlogin、kugou 设备签名、酷我 csrf）都在各自的实现包里；
// 会话与 cookie 的持久化由 session 包负责，本包不碰存储。
package auth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/heihei783/saku_music/internal/catalog"
)

// Platform 复用曲库侧的平台标识，保证两边字符串一致。
type Platform = catalog.Platform

// 平台常量。
const (
	Netease = catalog.Netease
	Tencent = catalog.Tencent
	Kugou   = catalog.Kugou
	Kuwo    = catalog.Kuwo
)

// Status 是扫码状态。
type Status string

const (
	StatusWaiting Status = "waiting"
	StatusScanned Status = "scanned"
	StatusSuccess Status = "success"
	StatusExpired Status = "expired"
	StatusFailed  Status = "failed"
)

// Capabilities 描述平台支持哪种登录方式。
type Capabilities struct {
	QR       bool `json:"qr"`
	Cookie   bool `json:"cookie"`
	Password bool `json:"password"`
}

// Challenge 是二维码挑战。
//
// JSON 字段沿用控制台/旧接口已有的名字（provider / qrUrl / qrImage），
// 避免账号层重构把客户端也撬动。
type Challenge struct {
	Provider  Platform `json:"provider"`
	Key       string   `json:"key"`
	URL       string   `json:"qrUrl,omitempty"`
	Image     string   `json:"qrImage,omitempty"` // data:image/png;base64,…
	ExpiresIn int      `json:"expiresIn"`
}

// Profile 是归一化的账号资料。
type Profile struct {
	Platform  Platform          `json:"platform"`
	UserID    string            `json:"userId"`
	Nickname  string            `json:"nickname"`
	AvatarURL string            `json:"avatarUrl,omitempty"`
	VIP       bool              `json:"vip,omitempty"`
	VIPLabel  string            `json:"vipLabel,omitempty"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// Result 是一次轮询的结果。Cookie 只交给会话层，不对外序列化。
type Result struct {
	Platform Platform `json:"platform"`
	Status   Status   `json:"status"`
	Message  string   `json:"message,omitempty"`
	Profile  *Profile `json:"profile,omitempty"`
	Cookie   string   `json:"-"`
}

// Provider 是一个平台的登录实现。
type Provider interface {
	Platform() Platform
	Capabilities() Capabilities
	BeginQR(ctx context.Context) (*Challenge, error)
	PollQR(ctx context.Context, key string) (*Result, error)
	Profile(ctx context.Context, cookie string) (*Profile, error)
}

// ErrUnsupported 表示平台不支持该登录方式。
var ErrUnsupported = errors.New("auth: unsupported")

// Error 是账号域错误。
type Error struct {
	Code     string
	Message  string
	Platform Platform
	cause    error
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s/%s: %s", e.Platform, e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.cause }

// NewError 构造账号域错误。
func NewError(code string, platform Platform, format string, args ...any) *Error {
	return &Error{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...)}
}

// Service 是账号应用服务：按平台路由。
type Service struct {
	providers map[Platform]Provider
	mu        sync.RWMutex
}

// NewService 用显式装配的 provider 构造。
func NewService(providers ...Provider) *Service {
	svc := &Service{providers: make(map[Platform]Provider, len(providers))}
	for _, p := range providers {
		if p != nil {
			svc.providers[p.Platform()] = p
		}
	}
	return svc
}

// Platforms 返回已注册平台。
func (s *Service) Platforms() []Platform {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Platform, 0, len(s.providers))
	for p := range s.providers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Get 取某平台的 provider。
func (s *Service) Get(platform Platform) (Provider, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.providers[platform]
	if !ok {
		return nil, NewError("unknown_platform", platform, "平台 %q 未注册", platform)
	}
	return p, nil
}

// Capabilities 暴露登录方式。
func (s *Service) Capabilities(platform Platform) (Capabilities, error) {
	p, err := s.Get(platform)
	if err != nil {
		return Capabilities{}, err
	}
	return p.Capabilities(), nil
}

// BeginQR 开始扫码登录。
func (s *Service) BeginQR(ctx context.Context, platform Platform) (*Challenge, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if !p.Capabilities().QR {
		return nil, NewError("unsupported", platform, "%s 不支持扫码登录", platform)
	}
	return p.BeginQR(ctx)
}

// PollQR 轮询扫码状态。
func (s *Service) PollQR(ctx context.Context, platform Platform, key string) (*Result, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(key) == "" {
		return nil, NewError("bad_request", platform, "缺少二维码 key")
	}
	return p.PollQR(ctx, key)
}

// Profile 用 cookie 查询账号资料。
func (s *Service) Profile(ctx context.Context, platform Platform, cookie string) (*Profile, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, NewError("unauthorized", platform, "尚未登录 %s", platform)
	}
	return p.Profile(ctx, cookie)
}
