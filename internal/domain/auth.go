package domain

import (
	"context"
	"errors"
	"fmt"
)

// AuthStatus 是扫码状态。
type AuthStatus string

const (
	AuthWaiting AuthStatus = "waiting"
	AuthScanned AuthStatus = "scanned"
	AuthSuccess AuthStatus = "success"
	AuthExpired AuthStatus = "expired"
	AuthFailed  AuthStatus = "failed"
)

// AuthCapabilities 描述平台支持哪种登录方式。
type AuthCapabilities struct {
	QR       bool `json:"qr"`
	Cookie   bool `json:"cookie"`
	Password bool `json:"password"`
	SMS      bool `json:"sms"`
}

// AuthChallenge 是二维码挑战。
type AuthChallenge struct {
	Provider  Platform `json:"provider"`
	Key       string   `json:"key"`
	URL       string   `json:"qrUrl,omitempty"`
	Image     string   `json:"qrImage,omitempty"`
	ExpiresIn int      `json:"expiresIn"`
}

// AuthProfile 是归一化的账号资料。
type AuthProfile struct {
	Platform  Platform          `json:"platform"`
	UserID    string            `json:"userId"`
	Nickname  string            `json:"nickname"`
	AvatarURL string            `json:"avatarUrl,omitempty"`
	VIP       bool              `json:"vip,omitempty"`
	VIPLabel  string            `json:"vipLabel,omitempty"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// AuthResult 是一次轮询或短信登录的结果。Cookie 只交给会话层，不对外序列化。
type AuthResult struct {
	Platform Platform     `json:"platform"`
	Status   AuthStatus   `json:"status"`
	Message  string       `json:"message,omitempty"`
	Profile  *AuthProfile `json:"profile,omitempty"`
	Cookie   string       `json:"-"`
	Raw      []byte       `json:"-"`
}

// SMSAuthenticator 是可选能力：手机号 + 短信验证码登录。
type SMSAuthenticator interface {
	SendCode(ctx context.Context, mobile, countryCode string) error
	LoginBySMS(ctx context.Context, mobile, code, countryCode string) (*AuthResult, error)
}

// AuthProvider 是一个平台的登录实现。
type AuthProvider interface {
	Platform() Platform
	Capabilities() AuthCapabilities
	BeginQR(ctx context.Context) (*AuthChallenge, error)
	PollQR(ctx context.Context, key string) (*AuthResult, error)
	Profile(ctx context.Context, cookie string) (*AuthProfile, error)
}

// ChanneledAuthProvider 是可指定扫码通道的实现（如 QQ 三通道）。
type ChanneledAuthProvider interface {
	BeginQRWithChannel(ctx context.Context, channel string) (*AuthChallenge, error)
}

// ErrAuthUnsupported 表示平台不支持该登录方式。
var ErrAuthUnsupported = errors.New("auth: unsupported")

// AuthError 是账号域错误。
type AuthError struct {
	Code     string
	Message  string
	Platform Platform
	cause    error
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("%s/%s: %s", e.Platform, e.Code, e.Message)
}

func (e *AuthError) Unwrap() error { return e.cause }

func NewAuthError(code string, platform Platform, format string, args ...any) *AuthError {
	return &AuthError{Code: code, Platform: platform, Message: fmt.Sprintf(format, args...)}
}
