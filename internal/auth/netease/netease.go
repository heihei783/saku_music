// Package netease 实现网易云账号。
//
// 扫码与账号资料复用已部署的 api-enhanced（它已经处理好 eapi 设备/风控，
// 并且能直接返回二维码图片），music-lib 的纯 Go 扫码作为无 sidecar 时的兜底。
package netease

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/guohuiyuan/music-lib/model"
	mllib "github.com/guohuiyuan/music-lib/netease"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ auth.Provider = (*Provider)(nil)

// Provider 是网易云账号实现。
type Provider struct {
	client  *http.Client
	baseURL string // api-enhanced 地址；为空则退化为 music-lib 扫码
}

// New 构造。
func New(baseURL string) *Provider {
	return &Provider{client: httpx.NewClient(0), baseURL: strings.TrimRight(baseURL, "/")}
}

// Platform 实现 auth.Provider。
func (p *Provider) Platform() auth.Platform { return auth.Netease }

// Capabilities 网易云支持扫码与 cookie。
func (p *Provider) Capabilities() auth.Capabilities {
	return auth.Capabilities{QR: true, Cookie: true}
}

// BeginQR 生成二维码。
func (p *Provider) BeginQR(ctx context.Context) (*auth.Challenge, error) {
	if p.baseURL != "" {
		if challenge, err := p.sidecarQR(ctx); err == nil {
			return challenge, nil
		}
	}
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "生成二维码失败: %v", err)
	}
	return &auth.Challenge{
		Provider: auth.Netease, Key: session.Key, URL: session.URL,
		Image: session.ImageURL, ExpiresIn: 300,
	}, nil
}

func (p *Provider) sidecarQR(ctx context.Context) (*auth.Challenge, error) {
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet, URL: p.baseURL + "/login/qr/key",
		Query: url.Values{"type": {"3"}},
	})
	if err != nil {
		return nil, err
	}
	var keyResp struct {
		Data struct {
			Unikey string `json:"unikey"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &keyResp); err != nil || keyResp.Data.Unikey == "" {
		return nil, auth.NewError("upstream", auth.Netease, "生成二维码 key 失败")
	}
	createRaw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet, URL: p.baseURL + "/login/qr/create",
		Query: url.Values{"key": {keyResp.Data.Unikey}, "qrimg": {"true"}, "platform": {"pc"}},
	})
	if err != nil {
		return nil, err
	}
	var createResp struct {
		Data struct {
			QRURL string `json:"qrurl"`
			QRImg string `json:"qrimg"`
		} `json:"data"`
	}
	if err := httpx.JSON(createRaw, &createResp); err != nil || createResp.Data.QRURL == "" {
		return nil, auth.NewError("upstream", auth.Netease, "生成二维码失败")
	}
	return &auth.Challenge{
		Provider: auth.Netease, Key: keyResp.Data.Unikey, URL: createResp.Data.QRURL,
		Image: createResp.Data.QRImg, ExpiresIn: 300,
	}, nil
}

// PollQR 轮询扫码状态。
func (p *Provider) PollQR(ctx context.Context, key string) (*auth.Result, error) {
	if p.baseURL != "" {
		return p.sidecarPoll(ctx, key)
	}
	result, err := mllib.CheckQRLogin(key)
	if err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "轮询二维码失败: %v", err)
	}
	out := &auth.Result{Platform: auth.Netease, Status: mapStatus(result.Status), Message: result.Message}
	if out.Status != auth.StatusSuccess {
		return out, nil
	}
	out.Cookie = result.Cookie
	if profile, err := p.Profile(ctx, result.Cookie); err == nil {
		out.Profile = profile
	}
	return out, nil
}

func (p *Provider) sidecarPoll(ctx context.Context, key string) (*auth.Result, error) {
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet, URL: p.baseURL + "/login/qr/check",
		Query: url.Values{"key": {key}},
	})
	if err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "轮询二维码失败: %v", err)
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Cookie  string `json:"cookie"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "解析二维码状态失败: %v", err)
	}
	out := &auth.Result{Platform: auth.Netease, Message: firstNonEmpty(resp.Message, resp.Msg)}
	switch resp.Code {
	case 800:
		out.Status = auth.StatusExpired
	case 801:
		out.Status = auth.StatusWaiting
	case 802:
		out.Status = auth.StatusScanned
	case 803:
		out.Status = auth.StatusSuccess
		out.Cookie = resp.Cookie
		if profile, err := p.Profile(ctx, resp.Cookie); err == nil {
			out.Profile = profile
		}
	default:
		out.Status = auth.StatusFailed
	}
	return out, nil
}

// Profile 通过 api-enhanced 的 /login/status 读取账号资料。
func (p *Provider) Profile(ctx context.Context, cookie string) (*auth.Profile, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, auth.NewError("unauthorized", auth.Netease, "未登录")
	}
	if p.baseURL == "" {
		return &auth.Profile{Platform: auth.Netease, UserID: cookieValue(cookie, "MUSIC_U")}, nil
	}
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet, URL: p.baseURL + "/login/status",
		Headers: map[string]string{"Cookie": cookie},
	})
	if err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "读取账号资料失败: %v", err)
	}
	var resp struct {
		Data struct {
			Profile *struct {
				UserID    int64  `json:"userId"`
				Nickname  string `json:"nickname"`
				AvatarURL string `json:"avatarUrl"`
				VipType   int    `json:"vipType"`
			} `json:"profile"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, auth.NewError("upstream", auth.Netease, "解析账号资料失败: %v", err)
	}
	if resp.Data.Profile == nil || resp.Data.Profile.UserID == 0 {
		return nil, auth.NewError("unauthorized", auth.Netease, "登录态无效")
	}
	profile := &auth.Profile{
		Platform:  auth.Netease,
		UserID:    strconv.FormatInt(resp.Data.Profile.UserID, 10),
		Nickname:  resp.Data.Profile.Nickname,
		AvatarURL: resp.Data.Profile.AvatarURL,
		VIP:       resp.Data.Profile.VipType != 0,
		VIPLabel:  vipLabel(resp.Data.Profile.VipType),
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

func vipLabel(vipType int) string {
	switch vipType {
	case 0:
		return ""
	case 10:
		return "音乐包"
	case 11:
		return "黑胶VIP"
	case 100, 111:
		return "黑胶SVIP"
	default:
		return "VIP"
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
