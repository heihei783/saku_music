// Package netease 实现网易云账号。
//
// 扫码与账号资料复用已部署的 api-enhanced；没有 sidecar 时退到 music-lib 的纯 Go 扫码。
//
// 两个必须在网关侧兜住的 sidecar 行为（都实测过）：
//
//  1. api-enhanced 对所有 200 响应做 2 分钟 apicache（server.js 的
//     `app.use(cache('2 minutes', …))`）。轮询二维码、登录状态、验证码重试如果
//     命中缓存，用户看到的就是"永远没反应"。所有请求统一带 `_t=<纳秒>`。
//  2. 不传 cookie 时每个请求都是新的匿名设备（NMTID）。而 unikey 按 NMTID 缓存、
//     短信验证码也与会话绑定，所以每个登录流程（qr:<key> / sms:<mobile>）都必须
//     有自己的 cookie 罐，且互不干扰 —— 否则"换一张"或"先扫码再发短信"会把前一个
//     流程冲掉，表现为扫码卡住、验证码报错。
package netease

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/guohuiyuan/music-lib/model"
	mllib "github.com/guohuiyuan/music-lib/netease"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/httpx"
)

var _ domain.AuthProvider = (*AuthProvider)(nil)

// loginCookies 是不该写进匿名罐的登录态 cookie：它们属于具体账号，混进共享罐会串号。
var loginCookies = map[string]bool{
	"MUSIC_U":       true,
	"MUSIC_A":       true,
	"__csrf":        true,
	"__remember_me": true,
}

// jarTTL 是单个登录流程的会话寿命（二维码 5 分钟、验证码 10 分钟）。
const jarTTL = 10 * time.Minute

type cookieJar struct {
	cookies map[string]string
	expires time.Time
}

// Provider 是网易云账号实现。
type AuthProvider struct {
	client  *http.Client
	baseURL string
	timeout time.Duration

	mu   sync.Mutex
	jars map[string]*cookieJar // id: "qr:<unikey>" / "sms:<mobile>"
}

// New 构造。baseURL 为空时使用 music-lib 的纯 Go 扫码。
func NewAuth(baseURL string, timeout time.Duration) *AuthProvider {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &AuthProvider{
		client:  httpx.NewClient(timeout),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		timeout: timeout,
		jars:    map[string]*cookieJar{},
	}
}

// Platform 实现 domain.AuthProvider。
func (p *AuthProvider) Platform() domain.Platform { return domain.Netease }

// Capabilities 有 sidecar 才支持扫码图片与短信；纯 Go 只有扫码。
func (p *AuthProvider) Capabilities() domain.AuthCapabilities {
	if p.baseURL == "" {
		return domain.AuthCapabilities{QR: true, Cookie: true}
	}
	return domain.AuthCapabilities{QR: true, Cookie: true, SMS: true}
}

/* ------------------------------------------------------------- 会话罐 */

// reqNonce 让同一毫秒内的多个请求也能拿到不同的 _t。
//
// Windows 的时钟精度约 15ms，单靠 UnixNano 会出现两次请求时间戳相同的情况；
// 那样 apicache 会把第二个请求当成缓存命中，扫码/登录又变成"没反应"。
var reqNonce uint64

// nextStamp 返回单调递增的请求标识。
func nextStamp() string {
	return strconv.FormatUint(uint64(time.Now().UnixNano())+atomic.AddUint64(&reqNonce, 1), 10)
}

// gcLocked 清掉过期会话；调用方需持有 p.mu。
func (p *AuthProvider) gcLocked() {
	now := time.Now()
	for id, jar := range p.jars {
		if jar == nil || now.After(jar.expires) {
			delete(p.jars, id)
		}
	}
}

func (p *AuthProvider) reset(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gcLocked()
	p.jars[id] = &cookieJar{cookies: map[string]string{}, expires: time.Now().Add(jarTTL)}
}

func (p *AuthProvider) migrate(from, to string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if jar, ok := p.jars[from]; ok {
		jar.expires = time.Now().Add(jarTTL)
		p.jars[to] = jar
		delete(p.jars, from)
	}
}

func (p *AuthProvider) jarCookie(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gcLocked()
	jar, ok := p.jars[id]
	if !ok || len(jar.cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(jar.cookies))
	for k, v := range jar.cookies {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (p *AuthProvider) remember(id string, headers http.Header) {
	if headers == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	jar, ok := p.jars[id]
	if !ok {
		jar = &cookieJar{cookies: map[string]string{}}
		p.jars[id] = jar
	}
	jar.expires = time.Now().Add(jarTTL)
	for _, line := range headers.Values("Set-Cookie") {
		pair, _, _ := strings.Cut(line, ";")
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || loginCookies[key] {
			continue
		}
		jar.cookies[key] = strings.TrimSpace(value)
	}
}

// call 带指定会话罐调 sidecar：自动加破缓存时间戳、回传 cookie、回收新 cookie。
func (p *AuthProvider) call(ctx context.Context, id, method, path string, query url.Values) ([]byte, http.Header, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("_t", nextStamp())

	headers := map[string]string{}
	if cookie := p.jarCookie(id); cookie != "" {
		query.Set("cookie", cookie)
		headers["Cookie"] = cookie
	}
	req := httpx.Request{Method: method, URL: p.baseURL + path, Query: query, Headers: headers}
	raw, respHeaders, err := httpx.DoHeaders(ctx, p.client, req)
	p.remember(id, respHeaders)
	// 网易云的 CDN 偶发 ETIMEDOUT（sidecar 会透传成 502）。GET 是幂等的，
	// 立刻重试一次能把"偶发失败"变成"用户无感"。
	if err != nil && len(raw) == 0 && method == http.MethodGet {
		select {
		case <-ctx.Done():
		case <-time.After(150 * time.Millisecond):
			raw, respHeaders, err = httpx.DoHeaders(ctx, p.client, req)
			p.remember(id, respHeaders)
		}
	}
	return raw, respHeaders, err
}

/* ------------------------------------------------------------------- QR */

// BeginQR 生成二维码。
func (p *AuthProvider) BeginQR(ctx context.Context) (*domain.AuthChallenge, error) {
	if p.baseURL != "" {
		return p.sidecarQR(ctx)
	}
	session, err := mllib.CreateQRLogin()
	if err != nil {
		return nil, domain.NewAuthError("upstream", domain.Netease, "生成二维码失败: %v", err)
	}
	return &domain.AuthChallenge{
		Provider: domain.Netease, Key: session.Key, URL: session.URL,
		Image: session.ImageURL, ExpiresIn: 300,
	}, nil
}

func (p *AuthProvider) sidecarQR(ctx context.Context) (*domain.AuthChallenge, error) {
	// 先在一个临时会话里取 unikey，拿到后把会话改挂到 qr:<unikey>，
	// 保证「同一张二维码的 create / check」共享同一个匿名设备。
	pending := "qr:pending:" + nextStamp()
	p.reset(pending)

	raw, _, err := p.call(ctx, pending, http.MethodGet, "/login/qr/key", url.Values{"type": {"3"}})
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Netease, "生成二维码失败: %v", err)
	}
	var keyResp struct {
		Data struct {
			Unikey string `json:"unikey"`
			Code   int    `json:"code"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &keyResp); err != nil || keyResp.Data.Unikey == "" {
		return nil, domain.NewAuthError("upstream", domain.Netease, "生成二维码 key 失败：%s", preview(raw))
	}
	key := keyResp.Data.Unikey
	p.migrate(pending, "qr:"+key)

	createRaw, _, err := p.call(ctx, "qr:"+key, http.MethodGet, "/login/qr/create", url.Values{
		"key": {key}, "qrimg": {"true"}, "platform": {"web"},
	})
	if err != nil && len(createRaw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Netease, "生成二维码失败: %v", err)
	}
	var createResp struct {
		Data struct {
			QRURL string `json:"qrurl"`
			QRImg string `json:"qrimg"`
		} `json:"data"`
	}
	if err := httpx.JSON(createRaw, &createResp); err != nil || createResp.Data.QRURL == "" {
		return nil, domain.NewAuthError("upstream", domain.Netease, "生成二维码失败：%s", preview(createRaw))
	}
	return &domain.AuthChallenge{
		Provider: domain.Netease, Key: key, URL: createResp.Data.QRURL,
		Image: createResp.Data.QRImg, ExpiresIn: 300,
	}, nil
}

// PollQR 轮询扫码状态。只读 qr:<key> 的会话，不受其它登录流程影响。
func (p *AuthProvider) PollQR(ctx context.Context, key string) (*domain.AuthResult, error) {
	if p.baseURL == "" {
		return p.mllibPoll(ctx, key)
	}
	raw, _, err := p.call(ctx, "qr:"+key, http.MethodGet, "/login/qr/check", url.Values{"key": {key}})
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Netease, "轮询二维码失败: %v", err)
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Cookie  string `json:"cookie"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Netease, "解析二维码状态失败：%s", preview(raw))
	}
	out := &domain.AuthResult{
		Platform: domain.Netease,
		Message:  firstNonEmpty(resp.Message, resp.Msg),
		Raw:      raw,
	}
	switch resp.Code {
	case 800:
		out.Status = domain.AuthExpired
	case 801:
		out.Status = domain.AuthWaiting
	case 802:
		out.Status = domain.AuthScanned
	case 803:
		out.Status = domain.AuthSuccess
		out.Cookie = CleanCookieString(resp.Cookie)
		if out.Cookie == "" {
			return nil, domain.NewAuthError("upstream", domain.Netease,
				"扫码已确认但 sidecar 没有返回 cookie，请重试：%s", preview(raw))
		}
	default:
		out.Status = domain.AuthFailed
		if out.Message == "" {
			out.Message = "扫码状态码 " + strconv.Itoa(resp.Code)
		}
	}
	return out, nil
}

func (p *AuthProvider) mllibPoll(_ context.Context, key string) (*domain.AuthResult, error) {
	result, err := mllib.CheckQRLogin(key)
	if err != nil {
		return nil, domain.NewAuthError("upstream", domain.Netease, "轮询二维码失败: %v", err)
	}
	out := &domain.AuthResult{Platform: domain.Netease, Status: mapStatus(result.Status), Message: result.Message}
	if out.Status != domain.AuthSuccess {
		return out, nil
	}
	out.Cookie = CleanCookieString(result.Cookie)
	return out, nil
}

/* ------------------------------------------------------------------ 短信 */

// SendCode 发送短信验证码。每次重新发码都换一个新会话。
func (p *AuthProvider) SendCode(ctx context.Context, mobile, countryCode string) error {
	if p.baseURL == "" {
		return domain.NewAuthError("unsupported", domain.Netease, "未配置 api-enhanced，无法发送验证码")
	}
	if countryCode == "" {
		countryCode = "86"
	}
	id := "sms:" + mobile
	p.reset(id)

	raw, _, err := p.call(ctx, id, http.MethodGet, "/captcha/sent", url.Values{
		"phone":  {mobile},
		"ctcode": {countryCode},
	})
	if err != nil && len(raw) == 0 {
		return domain.NewAuthError("upstream", domain.Netease, "发送验证码失败: %v", err)
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return domain.NewAuthError("upstream", domain.Netease, "解析发送结果失败：%s", preview(raw))
	}
	if resp.Code != 200 {
		return domain.NewAuthError("upstream", domain.Netease, "%s",
			firstNonEmpty(resp.Message, resp.Msg, "发送失败（code="+strconv.Itoa(resp.Code)+"）"))
	}
	return nil
}

// LoginBySMS 用手机号 + 验证码登录，复用 SendCode 建立的会话。
func (p *AuthProvider) LoginBySMS(ctx context.Context, mobile, code, countryCode string) (*domain.AuthResult, error) {
	if p.baseURL == "" {
		return nil, domain.NewAuthError("unsupported", domain.Netease, "未配置 api-enhanced，无法用验证码登录")
	}
	if countryCode == "" {
		countryCode = "86"
	}
	raw, headers, err := p.call(ctx, "sms:"+mobile, http.MethodGet, "/login/cellphone", url.Values{
		"phone":       {mobile},
		"captcha":     {code},
		"countrycode": {countryCode},
	})
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Netease, "登录失败: %v", err)
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Cookie  string `json:"cookie"`
		Sca     string `json:"sca"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Netease, "解析登录结果失败：%s", preview(raw))
	}
	if resp.Code != 200 {
		message := firstNonEmpty(resp.Message, resp.Msg)
		if message == "" {
			message = "登录失败（code=" + strconv.Itoa(resp.Code) + "）"
		}
		if resp.Sca != "" {
			return nil, domain.NewAuthError("need_verify", domain.Netease,
				"%s；需要在网易云完成安全验证（sca=%s）", message, resp.Sca)
		}
		return nil, domain.NewAuthError("unauthorized", domain.Netease, "%s", message)
	}
	cookie := CleanCookieString(firstNonEmpty(resp.Cookie, cookiesFromHeader(headers)))
	if cookie == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Netease, "登录响应里没有 cookie")
	}
	return &domain.AuthResult{Platform: domain.Netease, Status: domain.AuthSuccess, Cookie: cookie, Raw: raw}, nil
}

/* --------------------------------------------------------------- profile */

// Profile 通过 api-enhanced 的 /login/status 读取账号资料。
//
// 需要区分三种返回：
//   - 正常 profile          → 已登录
//   - data.code == 301      → 未登录（unauthorized）
//   - 解析失败 / 空 body    → 上游异常（upstream），不能当成"未登录"
func (p *AuthProvider) Profile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	if strings.TrimSpace(cookie) == "" {
		return nil, domain.NewAuthError("unauthorized", domain.Netease, "未登录")
	}
	if p.baseURL == "" {
		return &domain.AuthProfile{Platform: domain.Netease, UserID: cookieValue(cookie, "MUSIC_U")}, nil
	}
	raw, respHeaders, err := httpx.DoHeaders(ctx, p.client, httpx.Request{
		Method: http.MethodGet,
		URL:    p.baseURL + "/login/status",
		Query: url.Values{
			"cookie": {cookie},
			"_t":     {nextStamp()},
		},
		Headers: map[string]string{"Cookie": cookie},
	})
	p.remember("anon", respHeaders)
	if err != nil && len(raw) == 0 {
		return nil, domain.NewAuthError("upstream", domain.Netease, "读取账号资料失败: %v", err)
	}
	var resp struct {
		Data struct {
			Code    int `json:"code"`
			Profile *struct {
				UserID    int64  `json:"userId"`
				Nickname  string `json:"nickname"`
				AvatarURL string `json:"avatarUrl"`
				VipType   int    `json:"vipType"`
			} `json:"profile"`
		} `json:"data"`
	}
	if err := httpx.JSON(raw, &resp); err != nil {
		return nil, domain.NewAuthError("upstream", domain.Netease, "解析账号资料失败：%s", preview(raw))
	}
	if resp.Data.Code == 301 {
		return nil, domain.NewAuthError("unauthorized", domain.Netease, "登录态已失效")
	}
	if resp.Data.Profile == nil || resp.Data.Profile.UserID == 0 {
		return nil, domain.NewAuthError("unauthorized", domain.Netease, "登录态无效：%s", preview(raw))
	}
	return &domain.AuthProfile{
		Platform:  domain.Netease,
		UserID:    strconv.FormatInt(resp.Data.Profile.UserID, 10),
		Nickname:  resp.Data.Profile.Nickname,
		AvatarURL: resp.Data.Profile.AvatarURL,
		VIP:       resp.Data.Profile.VipType != 0,
		VIPLabel:  vipLabel(resp.Data.Profile.VipType),
	}, nil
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

func cookiesFromHeader(headers http.Header) string {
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

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// preview 截断上游原始响应，方便把真实原因带回前端与日志。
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

var _ = fmt.Sprintf
