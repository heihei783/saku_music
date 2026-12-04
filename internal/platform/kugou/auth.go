// Package kugou 实现酷狗账号。
//
// 两种后端：
//
//   - sidecar（推荐）：MakcRe/KuGouMusicApi，提供扫码、短信验证码、用户资料，
//     签名与设备参数都由它处理；
//   - 纯 Go 回退：music-lib 的扫码 + 用户资料探测，没有短信。
//
// 由 baseURL 决定走哪条：非空 → sidecar。
package kugou

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	mllib "github.com/guohuiyuan/music-lib/kugou"
	"github.com/guohuiyuan/music-lib/model"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

var _ domain.AuthProvider = (*Provider)(nil)

// Provider 是酷狗账号实现。
type Provider struct {
	client  *http.Client
	baseURL string // 非空表示走 KuGouMusicApi sidecar
}

// NewAuth 构造。baseURL 为空时使用纯 Go 回退实现。
func NewAuth(baseURL string, timeout time.Duration) *Provider {
	return &Provider{
		client:  httpx.NewClient(timeout),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
	}
}

func (p *Provider) sidecar() bool { return p.baseURL != "" }

// Platform 实现 domain.AuthProvider。
func (p *Provider) Platform() domain.Platform { return domain.Kugou }

// Capabilities 有 sidecar 时支持扫码 + 短信 + cookie。
func (p *Provider) Capabilities() domain.AuthCapabilities {
	if p.sidecar() {
		return domain.AuthCapabilities{QR: true, Cookie: true, SMS: true}
	}
	return domain.AuthCapabilities{QR: true, Cookie: true}
}

/* ------------------------------------------------------------------ call */

// get 调 sidecar 的一层薄封装：带上破缓存的时间戳与可选 cookie。
//
// KuGouMusicApi 同样挂了 apicache，二维码状态、验证码结果被缓存住就等于"没反应"。
func (p *Provider) get(ctx context.Context, path string, query url.Values, cookie string) ([]byte, http.Header, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("_t", nextStamp())
	headers := map[string]string{}
	if cookie != "" {
		headers["Cookie"] = cookie
	}
	return httpx.DoHeaders(ctx, p.client, httpx.Request{
		Method:  http.MethodGet,
		URL:     p.baseURL + path,
		Query:   query,
		Headers: headers,
	})
}

// reqNonce 让同一毫秒内的多个请求也能拿到不同的 _t（Windows 时钟精度约 15ms）。
var reqNonce uint64

// nextStamp 返回单调递增的请求标识。
func nextStamp() string {
	return strconv.FormatUint(uint64(time.Now().UnixNano())+atomic.AddUint64(&reqNonce, 1), 10)
}

/* ------------------------------------------------------------------- QR */

// BeginQR 实现 domain.AuthProvider。
func (p *Provider) BeginQR(ctx context.Context) (*domain.AuthChallenge, error) {
	if p.sidecar() {
		return p.sidecarQR(ctx)
	}
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "生成二维码失败: %v", err)
	}
	return &domain.AuthChallenge{
		Provider: domain.Kugou, Key: session.Key, URL: session.URL,
		Image: session.ImageURL, ExpiresIn: 300,
	}, nil
}

func (p *Provider) sidecarQR(ctx context.Context) (*domain.AuthChallenge, error) {
	raw, _, err := p.get(ctx, "/login/qr/key", nil, "")
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "生成二维码失败: %v", err)
	}
	var resp struct {
		Data struct {
			QRCode    string `json:"qrcode"`
			QRCodeImg string `json:"qrcode_img"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil || resp.Data.QRCode == "" {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "生成二维码失败：响应缺少 qrcode")
	}
	return &domain.AuthChallenge{
		Provider:  domain.Kugou,
		Key:       resp.Data.QRCode,
		Image:     resp.Data.QRCodeImg,
		URL:       "https://h5.kugou.com/apps/loginQRCode/html/index.html?qrcode=" + url.PathEscape(resp.Data.QRCode),
		ExpiresIn: 300,
	}, nil
}

// PollQR 实现 domain.AuthProvider。
func (p *Provider) PollQR(ctx context.Context, key string) (*domain.AuthResult, error) {
	if p.sidecar() {
		return p.sidecarPoll(ctx, key)
	}
	result, err := mllib.CheckQRLogin(key)
	if err != nil {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "轮询二维码失败: %v", err)
	}
	out := &domain.AuthResult{Platform: domain.Kugou, Status: mapStatus(result.Status), Message: result.Message}
	if out.Status != domain.AuthSuccess {
		return out, nil
	}
	out.Cookie = result.Cookie
	if profile, err := p.Profile(ctx, result.Cookie); err == nil {
		out.Profile = profile
	}
	return out, nil
}

func (p *Provider) sidecarPoll(ctx context.Context, key string) (*domain.AuthResult, error) {
	raw, headers, err := p.get(ctx, "/login/qr/check", url.Values{"key": {key}}, "")
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "轮询二维码失败: %v", err)
	}
	var payload struct {
		Status    int             `json:"status"`
		ErrorCode int             `json:"error_code"`
		Data      json.RawMessage `json:"data"`
	}
	if err := httpx.JSON(raw, &payload); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Kugou, "解析二维码状态失败: %v", err)
	}
	// 顶层 status!=1 表示 sidecar/上游本身出错（例如风控），此时 data 不是状态。
	if payload.Status != 1 && payload.Status != 0 {
		return nil, domain.NewAuthError("upstream", domain.Kugou,
			"轮询二维码失败（code=%d）：%s", payload.ErrorCode, preview(raw))
	}
	if payload.ErrorCode != 0 && payload.Status == 0 {
		return nil, domain.NewAuthError("upstream", domain.Kugou,
			"轮询二维码失败（code=%d）：%s", payload.ErrorCode, preview(raw))
	}
	var resp struct {
		Data struct {
			Status int    `json:"status"`
			Token  string `json:"token"`
			UserID any    `json:"userid"`
		} `json:"data"`
	}
	if len(payload.Data) > 0 {
		if err := json.Unmarshal(payload.Data, &resp.Data); err != nil {
			// data 是字符串（例如"请求过于频繁"）时当成上游错误。
			return nil, domain.NewAuthError("upstream", domain.Kugou,
				"轮询二维码失败：%s", preview(raw))
		}
	}
	out := &domain.AuthResult{Platform: domain.Kugou}
	switch resp.Data.Status {
	case 0:
		out.Status = domain.AuthExpired
	case 1:
		out.Status = domain.AuthWaiting
	case 2:
		out.Status = domain.AuthScanned
	case 4:
		out.Status = domain.AuthSuccess
	default:
		out.Status = domain.AuthFailed
	}
	if out.Status != domain.AuthSuccess {
		return out, nil
	}
	// sidecar 对每个请求都会下发设备 cookie，所以不能拿"整串非空"当成功判据：
	// 必须有 token，否则拿到的是没法用的会话。
	cookie := cookieFromHeaders(headers)
	if cookieValue(cookie, "token") == "" {
		cookie = mergeCookie(cookie, buildCookie(resp.Data.Token, scalar(resp.Data.UserID)))
	}
	if cookieValue(cookie, "token") == "" {
		return nil, domain.NewAuthError("upstream", domain.Kugou,
			"登录成功但没有拿到 token，请重试：%s", preview(raw))
	}
	out.Cookie = cookie
	return out, nil
}

/* ------------------------------------------------------------------ 短信 */

// SendCode 实现 domain.SMSAuthenticator（仅 sidecar 模式）。
func (p *Provider) SendCode(ctx context.Context, mobile, countryCode string) error {
	if !p.sidecar() {
		return domain.NewAuthError("unsupported", domain.Kugou, "酷狗短信登录需要 KuGouMusicApi sidecar")
	}
	raw, _, callErr := p.get(ctx, "/captcha/sent", url.Values{"mobile": {mobile}}, "")
	// sidecar 对参数错误会回 HTTP 502，但 body 里有可读原因，先解析再决定。
	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      any `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		if callErr != nil {
			return domain.NewAuthError("upstream", domain.Kugou, "发送验证码失败: %v", callErr)
		}
		return domain.NewAuthError("upstream", domain.Kugou, "解析发送结果失败: %v", err)
	}
	if resp.Status != 1 {
		message := "发送失败"
		if text, ok := resp.Data.(string); ok && strings.TrimSpace(text) != "" {
			message = strings.TrimSpace(text)
		}
		return domain.NewAuthError("upstream", domain.Kugou, "%s", message)
	}
	return nil
}

// LoginBySMS 实现 domain.SMSAuthenticator（仅 sidecar 模式）。
func (p *Provider) LoginBySMS(ctx context.Context, mobile, code, countryCode string) (*domain.AuthResult, error) {
	if !p.sidecar() {
		return nil, domain.NewAuthError("unsupported", domain.Kugou, "酷狗短信登录需要 KuGouMusicApi sidecar")
	}
	raw, headers, callErr := p.get(ctx, "/login/cellphone", url.Values{"mobile": {mobile}, "code": {code}}, "")
	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      any `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		if callErr != nil {
			return nil, domain.NewAuthError("upstream", domain.Kugou, "登录失败: %v", callErr)
		}
		return nil, domain.NewAuthError("upstream", domain.Kugou, "解析登录结果失败: %v", err)
	}
	if resp.Status != 1 {
		message := "验证码错误或登录被拒绝"
		if text, ok := resp.Data.(string); ok && strings.TrimSpace(text) != "" {
			message = strings.TrimSpace(text)
		}
		return nil, domain.NewAuthError("unauthorized", domain.Kugou, "%s", message)
	}
	cookie := cookieFromHeaders(headers)
	if cookie == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Kugou, "登录响应里没有 cookie")
	}
	out := &domain.AuthResult{Platform: domain.Kugou, Status: domain.AuthSuccess, Cookie: cookie}
	if profile, err := p.Profile(ctx, cookie); err == nil {
		out.Profile = profile
	}
	return out, nil
}

/* --------------------------------------------------------------- profile */

// Profile 读取酷狗账号资料。
func (p *Provider) Profile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Kugou, "未登录")
	}
	if p.sidecar() {
		return p.sidecarProfile(ctx, cookie)
	}
	return p.fallbackProfile(ctx, cookie)
}

func (p *Provider) sidecarProfile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	userID := firstNonEmpty(cookieValue(cookie, "userid"), cookieValue(cookie, "KugooID"))
	raw, _, callErr := p.get(ctx, "/user/detail", url.Values{"userid": {userID}}, cookie)
	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      struct {
			Nickname string `json:"nickname"`
			Pic      string `json:"pic"`
			VIPType  int    `json:"vip_type"`
			IsVIP    bool   `json:"is_vip"`
			UserID   any    `json:"userid"`
			Mobile   string `json:"mobile"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		if callErr != nil {
			return nil, domain.NewAuthError("upstream", domain.Kugou, "读取账号资料失败: %v", callErr)
		}
		return nil, domain.NewAuthError("upstream", domain.Kugou, "解析账号资料失败: %v", err)
	}
	if resp.ErrorCode == 20018 || (resp.ErrorCode == 0 && resp.Data.Nickname == "" && resp.Data.UserID == nil) {
		return nil, domain.NewAuthError("unauthorized", domain.Kugou, "登录态无效")
	}
	if resp.ErrorCode != 0 {
		return nil, domain.NewAuthError("upstream", domain.Kugou,
			"读取账号资料失败（code=%d）：%s", resp.ErrorCode, preview(raw))
	}
	profile := &domain.AuthProfile{
		Platform:  domain.Kugou,
		UserID:    firstNonEmpty(scalar(resp.Data.UserID), userID),
		Nickname:  resp.Data.Nickname,
		AvatarURL: resp.Data.Pic,
	}
	if profile.Nickname == "" {
		profile.Nickname = profile.UserID
	}
	if resp.Data.IsVIP || resp.Data.VIPType != 0 {
		profile.VIP = true
		profile.VIPLabel = "酷狗 VIP"
	} else if vipRaw, _, vipErr := p.get(ctx, "/user/vip/detail", nil, cookie); vipErr == nil && len(vipRaw) > 0 {
		var vipResp struct {
			Data struct {
				IsVIP   any `json:"is_vip"`
				VIPType int `json:"vip_type"`
				BusiVIP []struct {
					IsVIP    any    `json:"is_vip"`
					VIPType  int    `json:"vip_type"`
					BusiType string `json:"busi_type"`
				} `json:"busi_vip"`
			} `json:"data"`
		}
		if httpx.JSON(vipRaw, &vipResp) == nil {
			isTruthy := func(v any) bool {
				switch x := v.(type) {
				case bool:
					return x
				case float64:
					return x != 0
				case string:
					return x == "1" || strings.EqualFold(x, "true")
				}
				return false
			}
			active := isTruthy(vipResp.Data.IsVIP) || vipResp.Data.VIPType != 0
			if !active {
				for _, b := range vipResp.Data.BusiVIP {
					if isTruthy(b.IsVIP) || b.VIPType != 0 {
						active = true
						break
					}
				}
			}
			if active {
				profile.VIP = true
				profile.VIPLabel = "酷狗 VIP"
			}
		}
	}
	return profile, nil
}

// fallbackProfile 无 sidecar 时的资料探测：两个入口依次尝试，失败只回 userid。
func (p *Provider) fallbackProfile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	userID := firstNonEmpty(cookieValue(cookie, "userid"), cookieValue(cookie, "KugooID"))
	if userID == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Kugou, "cookie 里没有 userid")
	}
	profile := &domain.AuthProfile{Platform: domain.Kugou, UserID: userID, Nickname: userID}

	for _, endpoint := range []string{
		"https://wwwapi.kugou.com/user/detail",
		"http://mobilecdn.kugou.com/api/v3/user/detail",
	} {
		raw, err := httpx.Do(ctx, p.client, httpx.Request{
			Method: http.MethodGet, URL: endpoint,
			Query: url.Values{"userid": {userID}, "plat": {"0"}},
			Headers: map[string]string{
				"Cookie":     cookie,
				"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/117.0.0.0 Safari/537.36",
				"Referer":    "https://www.kugou.com/",
			},
		})
		if err != nil || len(raw) == 0 {
			continue
		}
		var resp struct {
			Data struct {
				Nickname string `json:"nickname"`
				Pic      string `json:"pic"`
				VIPType  int    `json:"vip_type"`
				IsVIP    bool   `json:"is_vip"`
			} `json:"data"`
		}
		if httpx.JSON(raw, &resp) != nil {
			continue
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
		break
	}
	return profile, nil
}

/* ------------------------------------------------------------------ 工具 */

func mapStatus(status model.QRLoginStatus) domain.AuthStatus {
	switch status {
	case model.QRLoginStatusWaiting:
		return domain.AuthWaiting
	case model.QRLoginStatusScanned:
		return domain.AuthScanned
	case model.QRLoginStatusSuccess:
		return domain.AuthSuccess
	case model.QRLoginStatusExpired:
		return domain.AuthExpired
	default:
		return domain.AuthFailed
	}
}

func cookieFromHeaders(headers http.Header) string {
	if headers == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	for _, line := range headers.Values("Set-Cookie") {
		pair, _, _ := strings.Cut(line, ";")
		if pair = strings.TrimSpace(pair); pair != "" {
			parts = append(parts, pair)
		}
	}
	return strings.Join(parts, "; ")
}

// mergeCookie 把补充 cookie 合并进已有串（同名以补充的为准）。
func mergeCookie(base, extra string) string {
	if extra == "" {
		return base
	}
	if base == "" {
		return extra
	}
	pairs := map[string]string{}
	order := make([]string, 0, 8)
	add := func(raw string) {
		for _, part := range strings.Split(raw, ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				continue
			}
			if _, seen := pairs[key]; !seen {
				order = append(order, key)
			}
			pairs[key] = strings.TrimSpace(value)
		}
	}
	add(base)
	add(extra)
	parts := make([]string, 0, len(order))
	for _, key := range order {
		parts = append(parts, key+"="+pairs[key])
	}
	return strings.Join(parts, "; ")
}

func buildCookie(token, userID string) string {
	parts := make([]string, 0, 2)
	if token != "" {
		parts = append(parts, "token="+token)
	}
	if userID != "" {
		parts = append(parts, "userid="+userID)
	}
	return strings.Join(parts, "; ")
}

func preview(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "空响应"
	}
	if len(text) > 240 {
		return text[:240] + "…"
	}
	return text
}
