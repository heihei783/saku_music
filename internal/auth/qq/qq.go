// Package qq 实现 QQ 音乐账号：扫码用 music-lib 的 ptlogin 流程，
// 账号资料用 musicu 的 music.UserInfo.userInfo（需要 uin + qm_keyst）。
package qq

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/guohuiyuan/music-lib/model"
	mllib "github.com/guohuiyuan/music-lib/qq"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/httpx"
)

var _ auth.Provider = (*Provider)(nil)

// Provider 是 QQ 音乐账号实现。
type Provider struct {
	client  *http.Client
	baseURL string // 非空 = qq-music-api sidecar（完整的 ptlogin/微信/musicu 链路）
}

func (p *Provider) sidecar() bool { return p.baseURL != "" }

// New 构造。baseURL 非空表示走 @yakult-green-tea/qq-music-api sidecar。
//
// 为什么要 sidecar：music-lib 的 ptlogin 流程（graph.qq.com OAuth → musicu）在
// QQ 改版后经常停在"确认成功但拿不到 cookie"，而 sidecar 自己维护了完整链路，
// 扫码确认后能直接换出 qm_keyst。
func New(baseURL string, timeout time.Duration) *Provider {
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	return &Provider{
		client:  httpx.NewClient(timeout),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
	}
}

// Platform 实现 auth.Provider。
func (p *Provider) Platform() auth.Platform { return auth.Tencent }

// Capabilities QQ 支持扫码（QQ / 微信）与 cookie。
func (p *Provider) Capabilities() auth.Capabilities {
	return auth.Capabilities{QR: true, Cookie: true}
}

// BeginQR 实现 auth.Provider（默认 QQ 扫码；loginType=wx 走微信）。
func (p *Provider) BeginQR(ctx context.Context) (*auth.Challenge, error) {
	return p.BeginQRWithChannel(ctx, "")
}

// BeginQRWithChannel 指定扫码通道：qq（手机QQ）/ wechat（微信）/ qqmusic（QQ音乐 App）。
//
// 通道与二维码是绑定的：拿 qq 通道的码去微信扫，QQ 会直接判"二维码已失效"（800）。
func (p *Provider) BeginQRWithChannel(ctx context.Context, channel string) (*auth.Challenge, error) {
	if p.sidecar() {
		return p.sidecarQR(ctx, channel)
	}
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, auth.NewError("upstream", auth.Tencent, "生成二维码失败: %v", err)
	}
	return &auth.Challenge{
		Provider: auth.Tencent,
		Key:      session.Key,
		URL:      session.URL,
		// QQ ptlogin 只给 111×111 的图，被前端 CSS 拉大就会糊、扫不动；
		// 先在网关侧整数倍放大（最近邻，不做插值）。
		Image:     upscaleDataURL(session.ImageURL, 3),
		ExpiresIn: 300,
	}, nil
}

// upscaleDataURL 把 data:image/png 按整数倍最近邻放大。
func upscaleDataURL(dataURL string, factor int) string {
	const prefix = "data:image/png;base64,"
	if factor <= 1 || !strings.HasPrefix(dataURL, prefix) {
		return dataURL
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[len(prefix):])
	if err != nil {
		return dataURL
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return dataURL
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w*factor, h*factor))
	for y := 0; y < h*factor; y++ {
		for x := 0; x < w*factor; x++ {
			dst.Set(x, y, src.At(bounds.Min.X+x/factor, bounds.Min.Y+y/factor))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return dataURL
	}
	return prefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// PollQR 实现 auth.Provider。
func (p *Provider) PollQR(ctx context.Context, key string) (*auth.Result, error) {
	if p.sidecar() {
		return p.sidecarPoll(ctx, key)
	}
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
	if p.sidecar() {
		return p.sidecarProfile(ctx, cookie)
	}
	uin := firstNonEmpty(cookieValue(cookie, "uin"), cookieValue(cookie, "qqmusic_uin"), cookieValue(cookie, "wxuin"))
	if uin == "" {
		return nil, auth.NewError("unauthorized", auth.Tencent, "cookie 里没有 uin")
	}
	// ptlogin 的 uin 形如 "o12345"：musicu 需要纯数字，否则会当成未登录。
	uin = normalizeUIN(uin)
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
			Code int `json:"code"`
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
	if resp.Req0.Code != 0 || resp.Req0.Data.Creator == nil {
		return nil, auth.NewError("unauthorized", auth.Tencent,
			"登录态无效（musicu code=%d）", resp.Req0.Code)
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

// normalizeUIN 把 ptlogin 的 "o12345" / "012345" 归一成 "12345"。
func normalizeUIN(uin string) string {
	uin = strings.TrimSpace(uin)
	uin = strings.TrimPrefix(uin, "o")
	uin = strings.TrimPrefix(uin, "O")
	uin = strings.TrimLeft(uin, "0")
	if uin == "" {
		return ""
	}
	return uin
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

// sidecarUnavailable 把"连不上 QQ sidecar"翻成人话。
//
// QQ sidecar 是 ts-node 起的，冷启动要编译十几到几十秒；这段时间里端口是拒绝
// 连接的。直接抛 dial tcp … refused 只会让人以为"QQ 又坏了"，所以单独给一条
// 可重试的提示，前端看到 unavailable 会自动重试几次。
func sidecarUnavailable(err error) error {
	return auth.NewError("unavailable", auth.Tencent,
		"QQ 登录服务还在启动，请稍等几秒再试（%v）", err)
}
