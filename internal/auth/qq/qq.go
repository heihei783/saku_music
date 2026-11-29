// Package qq 实现 QQ 音乐账号：扫码用 music-lib 的 ptlogin 流程，
// 账号资料用 musicu 的 music.UserInfo.userInfo（需要 uin + qm_keyst）。
package qq

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/guohuiyuan/music-lib/model"
	mllib "github.com/guohuiyuan/music-lib/qq"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ auth.Provider = (*Provider)(nil)

// Provider 是 QQ 音乐账号实现。
type Provider struct{ client *http.Client }

// New 构造。
func New() *Provider { return &Provider{client: httpx.NewClient(0)} }

// Platform 实现 auth.Provider。
func (p *Provider) Platform() auth.Platform { return auth.Tencent }

// Capabilities QQ 支持扫码（QQ / 微信）与 cookie。
func (p *Provider) Capabilities() auth.Capabilities {
	return auth.Capabilities{QR: true, Cookie: true}
}

// BeginQR 实现 auth.Provider（默认 QQ 扫码；loginType=wx 走微信）。
func (p *Provider) BeginQR(context.Context) (*auth.Challenge, error) {
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, auth.NewError("upstream", auth.Tencent, "生成二维码失败: %v", err)
	}
	return &auth.Challenge{
		Provider:  auth.Tencent,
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
		return nil, auth.NewError("upstream", auth.Tencent, "轮询二维码失败: %v", err)
	}
	out := &auth.Result{Platform: auth.Tencent, Status: mapStatus(result.Status), Message: result.Message}
	if out.Status != auth.StatusSuccess {
		return out, nil
	}
	out.Cookie = result.Cookie
	if profile, err := p.Profile(ctx, result.Cookie); err == nil {
		out.Profile = profile
	}
	return out, nil
}

// Profile 读取 QQ 音乐账号资料。
//
// musicu 的 userInfo 需要 uin（cookie）+ qm_keyst；缺一个就会返回未登录。
func (p *Provider) Profile(ctx context.Context, cookie string) (*auth.Profile, error) {
	uin := firstNonEmpty(cookieValue(cookie, "uin"), cookieValue(cookie, "qqmusic_uin"), cookieValue(cookie, "wxuin"))
	if uin == "" {
		return nil, auth.NewError("unauthorized", auth.Tencent, "cookie 里没有 uin")
	}
	payload, err := httpx.MarshalNoEscape(map[string]any{
		"comm": map[string]any{"ct": 24, "cv": 0, "uin": uin},
		"req_0": map[string]any{
			"module": "music.UserInfo.userInfo",
			"method": "GetLoginUserInfo",
			"param":  map[string]any{},
		},
	})
	if err != nil {
		return nil, auth.NewError("internal", auth.Tencent, "构造请求失败: %v", err)
	}
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    "https://u.y.qq.com/cgi-bin/musicu.fcg",
		Query: url.Values{
			"format": {"json"}, "platform": {"yqq.json"}, "needNewCode": {"0"},
			"data": {string(payload)},
		},
		Headers: map[string]string{"Cookie": cookie, "Referer": "https://y.qq.com/"},
	})
	if err != nil {
		return nil, auth.NewError("upstream", auth.Tencent, "读取账号资料失败: %v", err)
	}
	var resp struct {
		Req0 struct {
			Data struct {
				Creator *struct {
					Nick    string `json:"nick"`
					HeadPic string `json:"headpic"`
					UIN     any    `json:"uin"`
				} `json:"creator"`
				VIPInfo *struct {
					VIPType int    `json:"vipType"`
					IconURL string `json:"iconurl"`
				} `json:"vipInfo"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, auth.NewError("upstream", auth.Tencent, "解析账号资料失败: %v", err)
	}
	profile := &auth.Profile{Platform: auth.Tencent, UserID: uin}
	if creator := resp.Req0.Data.Creator; creator != nil {
		profile.Nickname = creator.Nick
		profile.AvatarURL = creator.HeadPic
		if id := scalar(creator.UIN); id != "" {
			profile.UserID = id
		}
	}
	if info := resp.Req0.Data.VIPInfo; info != nil && info.VIPType != 0 {
		profile.VIP = true
		profile.VIPLabel = "绿钻 VIP"
	}
	if profile.Nickname == "" {
		profile.Nickname = profile.UserID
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

func scalar(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return fmt.Sprintf("%.0f", value)
	default:
		return fmt.Sprintf("%v", value)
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

var _ = json.Number("")
