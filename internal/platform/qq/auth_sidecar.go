package qq

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

// 这里的实现走 @yakult-green-tea/qq-music-api sidecar。
//
// 端点契约（实测）：
//
//	GET /login/qr/key                 → {"code":200,"data":{"unikey":"…"}}
//	GET /login/qr/create?key=UNIKEY   → {"code":200,"data":{"qrimg":"data:image/png;base64,…"}}
//	GET /login/qr/check?key=UNIKEY    → {"code":801,"message":"Waiting for QR scan"} / 802 / 803 + data.cookie
//	GET /login/status?cookie=C        → {"code":200,"data":{"nickname","avatarUrl","uin","isVip","vipLevel"}}

// stamp 生成破缓存时间戳（sidecar 也挂了响应缓存）。
func stamp() string {
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

// sidecarQR 生成二维码。channel 为空时用 sidecar 默认通道（qq）。
func (p *Provider) sidecarQR(ctx context.Context, channel string) (*domain.AuthChallenge, error) {
	query := url.Values{"_t": {stamp()}}
	switch channel {
	case "qq", "wechat", "qqmusic":
		query.Set("channel", channel)
	}
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    p.baseURL + "/login/qr/key",
		Query:  query,
	})
	if err != nil && len(raw) == 0 {
		return nil, sidecarUnavailable(err)
	}
	var keyResp struct {
		Data struct {
			Unikey string `json:"unikey"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &keyResp); err != nil || keyResp.Data.Unikey == "" {
		return nil, domain.NewAuthError("upstream", domain.Tencent, "生成二维码 key 失败：%s", previewBody(raw))
	}
	key := keyResp.Data.Unikey

	createRaw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    p.baseURL + "/login/qr/create",
		Query:  url.Values{"key": {key}, "_t": {stamp()}},
	})
	if err != nil && len(createRaw) == 0 {
		return nil, sidecarUnavailable(err)
	}
	var createResp struct {
		Data struct {
			QRImg string `json:"qrimg"`
			QRURL string `json:"qrurl"`
		} `json:"data"`
	}
	if err := httpx.JSON(createRaw, &createResp); err != nil ||
		(createResp.Data.QRImg == "" && createResp.Data.QRURL == "") {
		return nil, domain.NewAuthError("upstream", domain.Tencent, "生成二维码失败：%s", previewBody(createRaw))
	}
	return &domain.AuthChallenge{
		Provider:  domain.Tencent,
		Key:       key,
		URL:       createResp.Data.QRURL,
		Image:     upscaleDataURL(createResp.Data.QRImg, 2),
		ExpiresIn: 120,
	}, nil
}

// sidecarPoll 轮询扫码状态。803 时响应体里带 cookie。
func (p *Provider) sidecarPoll(ctx context.Context, key string) (*domain.AuthResult, error) {
	raw, headers, err := httpx.DoHeaders(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    p.baseURL + "/login/qr/check",
		Query:  url.Values{"key": {key}, "_t": {stamp()}},
	})
	if err != nil && len(raw) == 0 {
		return nil, sidecarUnavailable(err)
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		// 这个 sidecar 的 803 把 cookie 放在**顶层**（body: {code:803, cookie:"qqmusic_session=…"}），
		// 不是 data.cookie —— 之前只读 data.cookie，扫码成功后一直报"没拿到 cookie"。
		Cookie string `json:"cookie"`
		Data   struct {
			Code   int    `json:"code"`
			Cookie string `json:"cookie"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Tencent, "解析二维码状态失败：%s", previewBody(raw))
	}
	code := resp.Code
	if code == 0 {
		code = resp.Data.Code
	}
	out := &domain.AuthResult{Platform: domain.Tencent, Message: resp.Message, Raw: raw}
	switch code {
	case 800:
		out.Status = domain.AuthExpired
	case 801:
		out.Status = domain.AuthWaiting
	case 802:
		out.Status = domain.AuthScanned
	case 803:
		out.Status = domain.AuthSuccess
		out.Cookie = firstNonEmpty(resp.Cookie, resp.Data.Cookie, setCookieFrom(headers))
		if out.Cookie == "" {
			return nil, domain.NewAuthError("upstream", domain.Tencent,
				"扫码已确认但没有拿到 cookie，请重试：%s", previewBody(raw))
		}
	case 200:
		// sidecar 已登录但这次没带 key 的状态，等价于等待。
		out.Status = domain.AuthWaiting
	default:
		out.Status = domain.AuthFailed
		if out.Message == "" {
			out.Message = "扫码状态码 " + strconv.Itoa(code)
		}
	}
	return out, nil
}

// sidecarProfile 读取账号资料。
func (p *Provider) sidecarProfile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Tencent, "未登录")
	}
	raw, err := httpx.Do(ctx, p.client, httpx.Request{
		Method:  http.MethodGet,
		URL:     p.baseURL + "/login/status",
		Query:   url.Values{"cookie": {cookie}, "_t": {stamp()}},
		Headers: map[string]string{"Cookie": cookie},
	})
	if err != nil && len(raw) == 0 {
		return nil, sidecarUnavailable(err)
	}
	// 这个 sidecar 的 /login/status 是 {code:200, data:{profile:{…}}}；
	// 早期版本把字段直接摊在 data 下。两种都认，字段名也兼容 nick/nickname 之类。
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Profile  map[string]any `json:"profile"`
			Nickname string         `json:"nickname"`
			Nick     string         `json:"nick"`
			Avatar   string         `json:"avatarUrl"`
			Logo     string         `json:"logo"`
			UIN      any            `json:"uin"`
			MusicID  any            `json:"musicid"`
			IsVIP    bool           `json:"isVip"`
			VIPLevel string         `json:"vipLevel"`
			VIPType  any            `json:"vipType"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Tencent, "解析账号资料失败：%s", previewBody(raw))
	}

	src := resp.Data.Profile
	if len(src) == 0 {
		src = map[string]any{
			"nickname":  resp.Data.Nickname,
			"nick":      resp.Data.Nick,
			"avatarUrl": firstNonEmpty(resp.Data.Avatar, resp.Data.Logo),
			"uin":       resp.Data.UIN,
			"musicid":   resp.Data.MusicID,
			"isVip":     resp.Data.IsVIP,
			"vipLevel":  resp.Data.VIPLevel,
			"vipType":   resp.Data.VIPType,
		}
	}
	if info, ok := src["info"].(map[string]any); ok {
		for k, v := range info {
			if _, exists := src[k]; !exists {
				src[k] = v
			}
		}
	}

	nickname := firstNonEmpty(scalar(src["nickname"]), scalar(src["nick"]))
	userID := firstNonEmpty(scalar(src["musicid"]), scalar(src["str_musicid"]), scalar(src["uin"]),
		cookieValue(cookie, "uin"), cookieValue(cookie, "qqmusic_uin"))
	if nickname == "" && userID == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Tencent, "登录态无效：%s", previewBody(raw))
	}

	profile := &domain.AuthProfile{
		Platform:  domain.Tencent,
		UserID:    userID,
		Nickname:  nickname,
		AvatarURL: firstNonEmpty(scalar(src["avatarUrl"]), scalar(src["logo"])),
	}
	if profile.Nickname == "" {
		profile.Nickname = firstNonEmpty(userID, "已登录")
	}

	vipLevel := scalar(src["vipLevel"])
	vipType := scalar(src["vipType"])
	isVIP := scalar(src["isVip"]) == "true" || vipLevel != "" && vipLevel != "free" || (vipType != "" && vipType != "0")
	if isVIP {
		profile.VIP = true
		if vipLevel == "super" {
			profile.VIPLabel = "超级会员"
		} else {
			profile.VIPLabel = "绿钻 VIP"
		}
	}
	return profile, nil
}

// setCookieFrom 合并响应头里的 Set-Cookie。
func setCookieFrom(headers http.Header) string {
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

// previewBody 截断上游响应，便于把真实原因带回前端。
func previewBody(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "空响应"
	}
	if len(text) > 240 {
		return text[:240] + "…"
	}
	return text
}
