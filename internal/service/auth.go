package service

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/heihei783/saku_music/internal/domain"
)

// AuthService 是账号应用服务：按平台路由登录挑战、轮询与资料查询。
type AuthService struct {
	providers map[domain.Platform]domain.AuthProvider
	mu        sync.RWMutex
}

// NewAuthService 用显式装配的 provider 构造账号服务。
func NewAuthService(providers ...domain.AuthProvider) *AuthService {
	svc := &AuthService{providers: make(map[domain.Platform]domain.AuthProvider, len(providers))}
	for _, p := range providers {
		if p != nil {
			svc.providers[p.Platform()] = p
		}
	}
	return svc
}

// Platforms 返回已注册平台。
func (s *AuthService) Platforms() []domain.Platform {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Platform, 0, len(s.providers))
	for p := range s.providers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Get 取某平台的 AuthProvider。
func (s *AuthService) Get(platform domain.Platform) (domain.AuthProvider, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.providers[platform]
	if !ok {
		return nil, domain.NewAuthError("unknown_platform", platform, "平台 %q 未注册", platform)
	}
	return p, nil
}

// Capabilities 暴露登录方式。
func (s *AuthService) Capabilities(platform domain.Platform) (domain.AuthCapabilities, error) {
	p, err := s.Get(platform)
	if err != nil {
		return domain.AuthCapabilities{}, err
	}
	return p.Capabilities(), nil
}

// BeginQR 开始扫码登录。
func (s *AuthService) BeginQR(ctx context.Context, platform domain.Platform) (*domain.AuthChallenge, error) {
	return s.BeginQRWithChannel(ctx, platform, "")
}

// BeginQRWithChannel 生成指定通道的二维码；channel 为空时用平台默认通道。
func (s *AuthService) BeginQRWithChannel(ctx context.Context, platform domain.Platform, channel string) (*domain.AuthChallenge, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if channel != "" {
		if channeled, ok := p.(domain.ChanneledAuthProvider); ok {
			return channeled.BeginQRWithChannel(ctx, channel)
		}
	}
	if !p.Capabilities().QR {
		return nil, domain.NewAuthError("unsupported", platform, "%s 不支持扫码登录", platform)
	}
	return p.BeginQR(ctx)
}

// PollQR 轮询扫码状态。
func (s *AuthService) PollQR(ctx context.Context, platform domain.Platform, key string) (*domain.AuthResult, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if !p.Capabilities().QR {
		return nil, domain.NewAuthError("unsupported", platform, "%s 不支持扫码登录", platform)
	}
	if strings.TrimSpace(key) == "" {
		return nil, domain.NewAuthError("bad_request", platform, "缺少二维码 key")
	}
	return p.PollQR(ctx, key)
}

// SendCode 发送短信验证码。
func (s *AuthService) SendCode(ctx context.Context, platform domain.Platform, mobile, countryCode string) error {
	p, err := s.Get(platform)
	if err != nil {
		return err
	}
	sms, ok := p.(domain.SMSAuthenticator)
	if !ok {
		return domain.NewAuthError("unsupported", platform, "%s 暂不支持手机号登录", platform)
	}
	if strings.TrimSpace(mobile) == "" {
		return domain.NewAuthError("bad_request", platform, "缺少手机号")
	}
	return sms.SendCode(ctx, strings.TrimSpace(mobile), strings.TrimSpace(countryCode))
}

// LoginBySMS 用手机号 + 验证码登录。
func (s *AuthService) LoginBySMS(ctx context.Context, platform domain.Platform, mobile, code, countryCode string) (*domain.AuthResult, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	sms, ok := p.(domain.SMSAuthenticator)
	if !ok {
		return nil, domain.NewAuthError("unsupported", platform, "%s 暂不支持手机号登录", platform)
	}
	if strings.TrimSpace(mobile) == "" || strings.TrimSpace(code) == "" {
		return nil, domain.NewAuthError("bad_request", platform, "缺少手机号或验证码")
	}
	return sms.LoginBySMS(ctx, strings.TrimSpace(mobile), strings.TrimSpace(code), strings.TrimSpace(countryCode))
}

// Profile 用 cookie 查询账号资料。
func (s *AuthService) Profile(ctx context.Context, platform domain.Platform, cookie string) (*domain.AuthProfile, error) {
	p, err := s.Get(platform)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.NewAuthError("unauthorized", platform, "尚未登录 %s", platform)
	}
	return p.Profile(ctx, cookie)
}
