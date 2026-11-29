// Package kuwo 实现酷我账号。
//
// 酷我没有公开的扫码登录接口（music-lib 的表格里 kuwo 的扫码一栏是 ❌），
// 因此这里只提供 cookie 登录：客户端把浏览器 / App 里抓到的 cookie 交给网关，
// 网关用它调 api/www/user/info 校验并取回账号资料。
package kuwo

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ auth.Provider = (*Provider)(nil)

// Provider 是酷我账号实现。
type Provider struct {
	client *http.Client
}

// New 构造。
func New() *Provider { return &Provider{client: httpx.NewClient(0)} }

// Platform 实现 auth.Provider。
func (p *Provider) Platform() auth.Platform { return auth.Kuwo }

// Capabilities 酷我只支持 cookie。
func (p *Provider) Capabilities() auth.Capabilities {
	return auth.Capabilities{QR: false, Cookie: true}
}

// BeginQR 酷我不支持扫码。
func (p *Provider) BeginQR(context.Context) (*auth.Challenge, error) {
	return nil, auth.NewError("unsupported", auth.Kuwo, "酷我暂不支持扫码登录，请用 cookie 登录")
}

// PollQR 酷我不支持扫码。
func (p *Provider) PollQR(context.Context, string) (*auth.Result, error) {
	return nil, auth.NewError("unsupported", auth.Kuwo, "酷我暂不支持扫码登录")
}

// Profile 用 cookie 校验登录态并返回账号资料。
func (p *Provider) Profile(ctx context.Context, cookie string) (*auth.Profile, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, auth.NewError("unauthorized", auth.Kuwo, "缺少 cookie")
	}
	token := p.csrf(cookie)
	headers := map[string]string{
		"Cookie":  cookie,
		"csrf":    token,
		"Referer": "https://www.kuwo.cn/",
		"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/117.0.0.0 Safari/537.36",
	}

	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method:  http.MethodGet,
		URL:     "https://www.kuwo.cn/api/www/user/info",
		Query:   url.Values{"httpsStatus": {"1"}},
		Headers: headers,
	})
	if err != nil {
		return nil, auth.NewError("upstream", auth.Kuwo, "读取账号资料失败: %v", err)
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			UserID    any    `json:"uid"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"pic"`
			VIPType   int    `json:"vipType"`
			IsVIP     bool   `json:"isVip"`
		} `json:"data"`
		Msg string `json:"msg"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, auth.NewError("upstream", auth.Kuwo, "解析账号资料失败: %v", err)
	}
	if resp.Code != 200 && resp.Data.Nickname == "" {
		return nil, auth.NewError("unauthorized", auth.Kuwo, "cookie 无效：%s", firstNonEmpty(resp.Msg, "未登录"))
	}
	profile := &auth.Profile{
		Platform:  auth.Kuwo,
		UserID:    scalar(resp.Data.UserID),
		Nickname:  resp.Data.Nickname,
		AvatarURL: resp.Data.AvatarURL,
	}
	if profile.UserID == "" {
		profile.UserID = cookieValue(cookie, "userid")
	}
	if profile.Nickname == "" {
		profile.Nickname = profile.UserID
	}
	if resp.Data.IsVIP || resp.Data.VIPType != 0 {
		profile.VIP = true
		profile.VIPLabel = "酷我 VIP"
	}
	return profile, nil
}

// csrf 只从调用方 cookie 里取 kw_token；拿不到就让上游自己判定。
func (p *Provider) csrf(cookie string) string { return cookieValue(cookie, "kw_token") }
func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func scalar(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', 0, 64)
	case int64:
		return strconv.FormatInt(value, 10)
	case int:
		return strconv.Itoa(value)
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
