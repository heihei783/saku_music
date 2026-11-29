// Package kugou 实现酷狗账号：扫码用 music-lib 的二维码流程，
// 账号资料走酷狗的 user/detail。
package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	mllib "github.com/guohuiyuan/music-lib/kugou"
	"github.com/guohuiyuan/music-lib/model"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ auth.Provider = (*Provider)(nil)

// Provider 是酷狗账号实现。
type Provider struct{ client *http.Client }

// New 构造。
func New() *Provider { return &Provider{client: httpx.NewClient(0)} }

// Platform 实现 auth.Provider。
func (p *Provider) Platform() auth.Platform { return auth.Kugou }

// Capabilities 酷狗支持扫码与 cookie。
func (p *Provider) Capabilities() auth.Capabilities {
	return auth.Capabilities{QR: true, Cookie: true}
}

// BeginQR 实现 auth.Provider。
func (p *Provider) BeginQR(context.Context) (*auth.Challenge, error) {
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, auth.NewError("upstream", auth.Kugou, "生成二维码失败: %v", err)
	}
	return &auth.Challenge{
		Provider:  auth.Kugou,
		Key:       session.Key,
		URL:       session.URL,
		Image:     session.ImageURL,
		ExpiresIn: 300,
	}, nil
}

// PollQR 实现 auth.Provider。
func (p *Provider) PollQR(ctx context.Context, key string) (*auth.Result, error) {
	result, err := mllib.CheckQRLogin(key)
	if err != nil {
		return nil, auth.NewError("upstream", auth.Kugou, "轮询二维码失败: %v", err)
	}
	out := &auth.Result{Platform: auth.Kugou, Status: mapStatus(result.Status), Message: result.Message}
	if out.Status != auth.StatusSuccess {
		return out, nil
	}
	out.Cookie = result.Cookie
	if profile, err := p.Profile(ctx, result.Cookie); err == nil {
		out.Profile = profile
	}
	return out, nil
}

// Profile 读取酷狗账号资料。
//
// 酷狗的 user/detail 需要 userid + token；两个都拿不到时退化成只回 userid，
// 保证 /status 至少能告诉调用方"已登录的是谁"。
func (p *Provider) Profile(ctx context.Context, cookie string) (*auth.Profile, error) {
	userID := firstNonEmpty(cookieValue(cookie, "userid"), cookieValue(cookie, "KugooID"))
	if userID == "" {
		return nil, auth.NewError("unauthorized", auth.Kugou, "cookie 里没有 userid")
	}
	profile := &auth.Profile{Platform: auth.Kugou, UserID: userID, Nickname: userID}

	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    "https://wwwapi.kugou.com/user/detail",
		Query:  url.Values{"userid": {userID}, "plat": {"0"}},
		Headers: map[string]string{
			"Cookie":     cookie,
			"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/117.0.0.0 Safari/537.36",
			"Referer":    "https://www.kugou.com/",
		},
	})
	if err != nil {
		return profile, nil // 资料接口失败不影响"已登录"判定
	}
	var resp struct {
		Data struct {
			Nickname string `json:"nickname"`
			Pic      string `json:"pic"`
			VIPType  int    `json:"vip_type"`
			UserID   any    `json:"userid"`
			IsVIP    bool   `json:"is_vip"`
		} `json:"data"`
	}
	if httpx.JSON(raw, &resp) != nil {
		return profile, nil
	}
	if resp.Data.Nickname != "" {
		profile.Nickname = resp.Data.Nickname
	}
	if resp.Data.Pic != "" {
		profile.AvatarURL = resp.Data.Pic
	}
	if resp.Data.IsVIP || resp.Data.VIPType != 0 {
		profile.VIP = true
		profile.VIPLabel = "酷狗 VIP"
	}
	return profile, nil
}

func mapStatus(status model.QRLoginStatus) auth.Status {
	switch status {
	case model.QRLoginStatusWaiting:
		return auth.StatusWaiting
	case model.QRLoginStatusScanned:
		return auth.StatusScanned
	case model.QRLoginStatusSuccess:
		return auth.StatusSuccess
	case model.QRLoginStatusExpired:
		return auth.StatusExpired
	default:
		return auth.StatusFailed
	}
}

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

var _ = fmt.Sprint
