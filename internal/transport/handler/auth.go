package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/transport/response"
	"github.com/heihei783/saku_music/internal/transport/middleware"
	"github.com/heihei783/saku_music/internal/infra/session"
)

// authProvider 解析 {provider} 路径参数并取账号实现。
func (h *Handler) authProvider(r *http.Request) (domain.Platform, domain.AuthProvider, error) {
	name := strings.TrimSpace(r.PathValue("provider"))
	if name == "" {
		name = string(domain.Netease)
	}
	platform, ok := domain.ParsePlatform(name)
	if !ok {
		return "", nil, domain.ErrBadRequest("不支持的平台 %q", name)
	}
	if h.Auth == nil {
		return "", nil, domain.NewError(http.StatusServiceUnavailable, domain.CodeInternal, "账号服务未初始化")
	}
	provider, err := h.Auth.Get(platform)
	if err != nil {
		return "", nil, response.AuthError(err)
	}
	return platform, provider, nil
}

// handleAuthCapabilities 暴露某平台支持的登录方式。
func (h *Handler) HandleAuthCapabilities(w http.ResponseWriter, r *http.Request) {
	platform, provider, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"provider":     string(platform),
		"capabilities": provider.Capabilities(),
	})
}

// handleQRLogin 开始扫码登录。四家平台统一入口。
func (h *Handler) HandleQRLogin(w http.ResponseWriter, r *http.Request) {
	platform, _, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	channel := strings.TrimSpace(r.URL.Query().Get("channel"))
	challenge, err := h.Auth.BeginQRWithChannel(r.Context(), platform, channel)
	if err != nil {
		var domainErr *domain.AuthError
		if errors.As(err, &domainErr) && domainErr.Code == "unavailable" {
			// sidecar 冷启动/刚挂：后台拉起来，这一发先回 503 让前端自动重试
			h.kickSidecar(string(platform))
		}
		response.Error(w, r, response.AuthError(err))
		return
	}
	response.JSON(w, http.StatusOK, challenge)
}

// handleQRPoll 轮询扫码状态；成功时把 cookie 写进会话。
func (h *Handler) HandleQRPoll(w http.ResponseWriter, r *http.Request) {
	platform, _, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少二维码 key"))
		return
	}
	sess := middleware.SessionFrom(r.Context())
	result, err := h.Auth.PollQR(r.Context(), platform, key)
	if err != nil {
		response.Error(w, r, response.AuthError(err))
		return
	}
	h.fillProfile(r.Context(), platform, result, result.Cookie)
	sess = h.persistLogin(sess, platform, result)
	payload := map[string]any{
		"provider": string(platform),
		"status":   result.Status,
		"message":  result.Message,
		"profile":  result.Profile,
	}
	if result.Profile != nil {
		payload["account"] = toDomainAccount(result.Profile)
	}
	if isTrue(r.URL.Query().Get("debug")) {
		payload["debug"] = string(result.Raw)
	}
	response.JSON(w, http.StatusOK, payload)
}

// handleQRStream 用 SSE 推送登录进度（四家平台通用）。
func (h *Handler) HandleQRStream(w http.ResponseWriter, r *http.Request) {
	platform, _, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	if provider, err := h.Auth.Get(platform); err == nil && !provider.Capabilities().QR {
		response.Error(w, r, domain.ErrNotSupported("%s 不支持扫码登录", platform))
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少二维码 key"))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		response.Error(w, r, domain.NewError(http.StatusInternalServerError, domain.CodeInternal, "当前服务器不支持流式响应"))
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream; charset=utf-8")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sess := middleware.SessionFrom(r.Context())
	send := func(event string, payload any) bool {
		data, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send("open", map[string]any{"provider": string(platform), "key": key}) {
		return
	}

	deadline := time.NewTimer(5 * time.Minute)
	defer deadline.Stop()
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	lastStatus := domain.AuthStatus("")
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			send("timeout", map[string]any{"message": "二维码监听超时，请重新生成"})
			return
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-poll.C:
			result, err := h.Auth.PollQR(r.Context(), platform, key)
			if err != nil {
				send("error", map[string]any{"message": domain.MessageOf(response.AuthError(err))})
				return
			}
			if result.Status != lastStatus {
				h.Log.Info("qr status changed", "provider", string(platform), "status", string(result.Status), "message", result.Message)
				lastStatus = result.Status
				if !send("status", result) {
					return
				}
			}
			switch result.Status {
			case domain.AuthSuccess:
				h.fillProfile(r.Context(), platform, result, result.Cookie)
				sess = h.persistLogin(sess, platform, result)
				payload := map[string]any{
					"provider": string(platform),
					"status":   result.Status,
					"profile":  result.Profile,
				}
				if result.Profile != nil {
					payload["account"] = toDomainAccount(result.Profile)
				}
				send("login", payload)
				return
			case domain.AuthExpired, domain.AuthFailed:
				send(string(result.Status), map[string]any{"message": result.Message})
				return
			}
		}
	}
}

// handleAuthStatus 返回登录态与账号资料。
func (h *Handler) HandleAuthStatus(w http.ResponseWriter, r *http.Request) {
	platform, _, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	sess := middleware.SessionFrom(r.Context())
	cookie := sess.Cookie(string(platform))
	payload := map[string]any{"provider": string(platform), "loggedIn": false}
	if strings.TrimSpace(cookie) == "" {
		response.JSON(w, http.StatusOK, payload)
		return
	}
	// sidecar 挂起时不能让 /status 一直挂着：给它一个硬超时。
	profileCtx, cancelProfile := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancelProfile()
	profile, err := h.Auth.Profile(profileCtx, platform, cookie)
	if err != nil {
		domainErr := &domain.AuthError{}
		if errors.As(err, &domainErr) && domainErr.Code == "unauthorized" {
			// 上游明确说这份 cookie 已经无效：清掉它，别让状态栏一直"看似已登录"。
			// （QQ 的 qqmusic_session 是 sidecar 内存里的会话，sidecar 一重启就失效。）
			h.Sessions.ClearProvider(sess.ID, string(platform))
			if saveErr := h.Sessions.Save(); saveErr != nil {
				h.Log.Warn("persist session after stale cookie", "err", saveErr, "provider", string(platform))
			}
			response.JSON(w, http.StatusOK, payload)
			return
		}
		// 上游抖动/解析失败：既不能把已登录用户判成未登录，也不能直接 5xx。
		// cookie 还在 = 登录态还在，只是暂时取不到昵称（sidecar 刚重启时很常见）。
		payload["degraded"] = true
		payload["loggedIn"] = true
		if cached := sess.Account(string(platform)); cached != nil {
			payload["account"] = cached
		}
		response.JSON(w, http.StatusOK, payload)
		return
	}
	if profile.UserID != "" {
		h.Sessions.SetAccount(sess.ID, string(platform), toDomainAccount(profile))
	}
	payload["loggedIn"] = true
	payload["profile"] = profile
	payload["account"] = toDomainAccount(profile)
	response.JSON(w, http.StatusOK, payload)
}

type cookieLoginRequest struct {
	Cookie string `json:"cookie"`
}

// handleCookieLogin 用 cookie 登录（任何平台都可以用这条兜底）。
func (h *Handler) HandleCookieLogin(w http.ResponseWriter, r *http.Request) {
	platform, provider, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	if !provider.Capabilities().Cookie {
		response.Error(w, r, domain.ErrNotSupported("%s 不支持 cookie 登录", platform))
		return
	}
	var body cookieLoginRequest
	if err := response.DecodeJSON(r, 64<<10, &body); err != nil {
		response.Error(w, r, err)
		return
	}
	cookie := strings.TrimSpace(body.Cookie)
	if cookie == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少 cookie"))
		return
	}
	// sidecar 挂起时不能让 /status 一直挂着：给它一个硬超时。
	profileCtx, cancelProfile := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancelProfile()
	profile, err := h.Auth.Profile(profileCtx, platform, cookie)
	if err != nil {
		response.Error(w, r, response.AuthError(err))
		return
	}
	sess := middleware.SessionFrom(r.Context())
	sess = h.Sessions.SetCookie(sess.ID, string(platform), cookie)
	h.Sessions.SetAccount(sess.ID, string(platform), toDomainAccount(profile))
	if err := h.Sessions.Save(); err != nil {
		h.Log.Warn("persist session after cookie login", "err", err, "provider", string(platform))
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"provider": string(platform), "status": "success", "profile": profile,
	})
}

// handleLogout 清除该平台的登录态。
func (h *Handler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	platform, _, err := h.authProvider(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	sess := middleware.SessionFrom(r.Context())
	// QQ 的登录态在 sidecar 里（加密落盘）：退出时通知业务层顺手让 sidecar 也登出。
	if h.Music != nil {
		if cookie := sess.Cookie(string(platform)); strings.TrimSpace(cookie) != "" {
			if err := h.Music.Logout(r.Context(), platform, cookie); err != nil {
				h.Log.Warn("sidecar logout failed", "provider", string(platform), "err", err)
			}
		}
	}
	h.Sessions.ClearProvider(sess.ID, string(platform))
	if err := h.Sessions.Save(); err != nil {
		h.Log.Warn("persist session after logout", "err", err, "provider", string(platform))
	}
	response.JSON(w, http.StatusOK, map[string]any{"ok": true, "provider": string(platform)})
}

// handlePasswordLogin 保留网易云的账号密码登录（走 api-enhanced）。
func (h *Handler) HandlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	provider, providerID, err := h.providerFor(r)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	authProvider, ok := provider.(domain.PasswordAuthenticator)
	if !ok {
		response.Error(w, r, domain.ErrNotSupported("%s 不支持账号密码登录", providerID))
		return
	}
	var body passwordLoginRequest
	if err := response.DecodeJSON(r, 64<<10, &body); err != nil {
		response.Error(w, r, err)
		return
	}
	if strings.TrimSpace(body.Password) == "" && strings.TrimSpace(body.MD5Password) == "" {
		response.Error(w, r, domain.ErrBadRequest("缺少密码"))
		return
	}
	sess := middleware.SessionFrom(r.Context())
	result, err := authProvider.LoginByPassword(r.Context(), sess.Cookie(providerID), domain.Credential{
		Phone: strings.TrimSpace(body.Phone), Email: strings.TrimSpace(body.Email),
		Password: body.Password, MD5Password: strings.TrimSpace(body.MD5Password),
		CountryCode: strings.TrimSpace(body.CountryCode),
	})
	if err != nil {
		response.Error(w, r, err)
		return
	}
	if result.Cookie != "" {
		sess = h.Sessions.SetCookie(sess.ID, providerID, result.Cookie)
	}
	if result.Account != nil {
		sess = h.Sessions.SetAccount(sess.ID, providerID, result.Account)
	}
	if err := h.Sessions.Save(); err != nil {
		h.Log.Warn("persist session after password login", "err", err, "provider", providerID)
	}
	response.JSON(w, http.StatusOK, result)
}

type passwordLoginRequest struct {
	Phone       string `json:"phone"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	MD5Password string `json:"md5Password"`
	CountryCode string `json:"countryCode"`
}

// fillProfile 保证登录成功时一定有 profile。
//
// 有些平台扫码成功后没有可用接口立刻取到昵称（或上游抖动），但"已登录"这件事
// 已经成立：cookie 已经拿到。此时给一个最小 profile，避免前端因 account 为空
// 而认为"扫码没反应"。
func (h *Handler) fillProfile(ctx context.Context, platform domain.Platform, result *domain.AuthResult, cookie string) {
	if result == nil || result.Status != domain.AuthSuccess || result.Profile != nil {
		return
	}
	if cookie != "" {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if profile, err := h.Auth.Profile(probeCtx, platform, cookie); err == nil && profile != nil {
			result.Profile = profile
			return
		}
	}
	result.Profile = &domain.AuthProfile{
		Platform: platform,
		Nickname: "已登录",
	}
}

// persistLogin 把扫码结果里的 cookie / 资料写进会话。
func (h *Handler) persistLogin(sess *session.Session, platform domain.Platform, result *domain.AuthResult) *session.Session {
	if result.Cookie != "" {
		sess = h.Sessions.SetCookie(sess.ID, string(platform), result.Cookie)
	}
	// 兜底 profile 的 UserID 可能为空：写进会话会让 /me/* 的缓存永远不命中。
	if result.Profile != nil && result.Profile.UserID != "" {
		h.Sessions.SetAccount(sess.ID, string(platform), toDomainAccount(result.Profile))
	}
	if result.Status == domain.AuthSuccess {
		if err := h.Sessions.Save(); err != nil {
			h.Log.Warn("persist session after login", "err", err)
		}
	}
	return sess
}

// toDomainAccount 把账号资料转成会话里存的结构（保持与旧接口兼容）。
func toDomainAccount(profile *domain.AuthProfile) *domain.Account {
	if profile == nil {
		return nil
	}
	account := &domain.Account{
		Provider:  string(profile.Platform),
		UserID:    profile.UserID,
		Nickname:  profile.Nickname,
		AvatarURL: profile.AvatarURL,
		VIPLabel:  profile.VIPLabel,
	}
	if profile.VIP {
		account.VIPType = 1
	}
	return account
}
