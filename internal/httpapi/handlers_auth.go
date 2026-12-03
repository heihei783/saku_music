package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/session"
)

// authError 把账号域错误翻译成统一的 HTTP 错误信封。
func authError(err error) error {
	if err == nil {
		return nil
	}
	domainErr := &auth.Error{}
	if errors.As(err, &domainErr) {
		code := music.CodeUpstreamError
		status := http.StatusBadGateway
		switch domainErr.Code {
		case "bad_request":
			code, status = music.CodeBadRequest, http.StatusBadRequest
		case "unauthorized":
			code, status = music.CodeUnauthorized, http.StatusUnauthorized
		case "unsupported":
			code, status = music.CodeNotSupported, http.StatusNotImplemented
		case "unknown_platform":
			code, status = music.CodeBadRequest, http.StatusBadRequest
		case "internal":
			code, status = music.CodeInternal, http.StatusInternalServerError
		case "unavailable":
			// sidecar 冷启动/刚崩：503，前端据此自动重试几次
			code, status = music.CodeUpstreamError, http.StatusServiceUnavailable
		case "need_verify":
			// 需要人机/安全验证：400 交给前端走"去验证"分支，而不是"验证码错误"。
			code, status = music.CodeBadRequest, http.StatusBadRequest
		}
		converted := music.NewError(status, code, "%s", domainErr.Message)
		return converted.WithProvider(string(domainErr.Platform))
	}
	return music.WrapError(http.StatusBadGateway, music.CodeUpstreamError, err, "%s", err.Error())
}

// authProvider 解析 {provider} 路径参数并取账号实现。
func (s *Server) authProvider(r *http.Request) (auth.Platform, auth.Provider, error) {
	name := strings.TrimSpace(r.PathValue("provider"))
	if name == "" {
		name = string(auth.Netease)
	}
	platform, ok := catalog.ParsePlatform(name)
	if !ok {
		return "", nil, music.ErrBadRequest("不支持的平台 %q", name)
	}
	if s.auth == nil {
		return "", nil, music.NewError(http.StatusServiceUnavailable, music.CodeInternal, "账号服务未初始化")
	}
	provider, err := s.auth.Get(platform)
	if err != nil {
		return "", nil, authError(err)
	}
	return platform, provider, nil
}

// handleAuthCapabilities 暴露某平台支持的登录方式。
func (s *Server) handleAuthCapabilities(w http.ResponseWriter, r *http.Request) {
	platform, provider, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":     string(platform),
		"capabilities": provider.Capabilities(),
	})
}

// handleQRLogin 开始扫码登录。四家平台统一入口。
func (s *Server) handleQRLogin(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	channel := strings.TrimSpace(r.URL.Query().Get("channel"))
	challenge, err := s.auth.BeginQRWithChannel(r.Context(), platform, channel)
	if err != nil {
		var domainErr *auth.Error
		if errors.As(err, &domainErr) && domainErr.Code == "unavailable" {
			// sidecar 冷启动/刚挂：后台拉起来，这一发先回 503 让前端自动重试
			s.kickSidecar(string(platform))
		}
		writeError(w, r, authError(err))
		return
	}
	writeJSON(w, http.StatusOK, challenge)
}

// handleQRPoll 轮询扫码状态；成功时把 cookie 写进会话。
func (s *Server) handleQRPoll(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeError(w, r, music.ErrBadRequest("缺少二维码 key"))
		return
	}
	sess := sessionFrom(r.Context())
	result, err := s.auth.PollQR(r.Context(), platform, key)
	if err != nil {
		writeError(w, r, authError(err))
		return
	}
	s.fillProfile(r.Context(), platform, result, result.Cookie)
	sess = s.persistLogin(sess, platform, result)
	payload := map[string]any{
		"provider": string(platform),
		"status":   result.Status,
		"message":  result.Message,
		"profile":  result.Profile,
	}
	if result.Profile != nil {
		payload["account"] = toMusicAccount(result.Profile)
	}
	if isTrue(r.URL.Query().Get("debug")) {
		payload["debug"] = string(result.Raw)
	}
	writeJSON(w, http.StatusOK, payload)
}

// handleQRStream 用 SSE 推送登录进度（四家平台通用）。
func (s *Server) handleQRStream(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if provider, err := s.auth.Get(platform); err == nil && !provider.Capabilities().QR {
		writeError(w, r, music.ErrNotSupported("%s 不支持扫码登录", platform))
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeError(w, r, music.ErrBadRequest("缺少二维码 key"))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, music.NewError(http.StatusInternalServerError, music.CodeInternal, "当前服务器不支持流式响应"))
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream; charset=utf-8")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sess := sessionFrom(r.Context())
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

	lastStatus := auth.Status("")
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
			result, err := s.auth.PollQR(r.Context(), platform, key)
			if err != nil {
				send("error", map[string]any{"message": music.MessageOf(authError(err))})
				return
			}
			if result.Status != lastStatus {
				s.log.Info("qr status changed", "provider", string(platform), "status", string(result.Status), "message", result.Message)
				lastStatus = result.Status
				if !send("status", result) {
					return
				}
			}
			switch result.Status {
			case auth.StatusSuccess:
				s.fillProfile(r.Context(), platform, result, result.Cookie)
				sess = s.persistLogin(sess, platform, result)
				payload := map[string]any{
					"provider": string(platform),
					"status":   result.Status,
					"profile":  result.Profile,
				}
				if result.Profile != nil {
					payload["account"] = toMusicAccount(result.Profile)
				}
				send("login", payload)
				return
			case auth.StatusExpired, auth.StatusFailed:
				send(string(result.Status), map[string]any{"message": result.Message})
				return
			}
		}
	}
}

// handleAuthStatus 返回登录态与账号资料。
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	sess := sessionFrom(r.Context())
	cookie := sess.Cookie(string(platform))
	payload := map[string]any{"provider": string(platform), "loggedIn": false}
	if strings.TrimSpace(cookie) == "" {
		writeJSON(w, http.StatusOK, payload)
		return
	}
	// sidecar 挂起时不能让 /status 一直挂着：给它一个硬超时。
	profileCtx, cancelProfile := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancelProfile()
	profile, err := s.auth.Profile(profileCtx, platform, cookie)
	if err != nil {
		domainErr := &auth.Error{}
		if errors.As(err, &domainErr) && domainErr.Code == "unauthorized" {
			// 上游明确说这份 cookie 已经无效：清掉它，别让状态栏一直"看似已登录"。
			// （QQ 的 qqmusic_session 是 sidecar 内存里的会话，sidecar 一重启就失效。）
			s.sessions.ClearProvider(sess.ID, string(platform))
			if saveErr := s.sessions.Save(); saveErr != nil {
				s.log.Warn("persist session after stale cookie", "err", saveErr, "provider", string(platform))
			}
			writeJSON(w, http.StatusOK, payload)
			return
		}
		// 上游抖动/解析失败：既不能把已登录用户判成未登录，也不能直接 5xx。
		// cookie 还在 = 登录态还在，只是暂时取不到昵称（sidecar 刚重启时很常见）。
		payload["degraded"] = true
		payload["loggedIn"] = true
		if cached := sess.Account(string(platform)); cached != nil {
			payload["account"] = cached
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	if profile.UserID != "" {
		s.sessions.SetAccount(sess.ID, string(platform), toMusicAccount(profile))
	}
	payload["loggedIn"] = true
	payload["profile"] = profile
	payload["account"] = toMusicAccount(profile)
	writeJSON(w, http.StatusOK, payload)
}

type cookieLoginRequest struct {
	Cookie string `json:"cookie"`
}

// handleCookieLogin 用 cookie 登录（任何平台都可以用这条兜底）。
func (s *Server) handleCookieLogin(w http.ResponseWriter, r *http.Request) {
	platform, provider, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if !provider.Capabilities().Cookie {
		writeError(w, r, music.ErrNotSupported("%s 不支持 cookie 登录", platform))
		return
	}
	var body cookieLoginRequest
	if err := decodeJSON(r, 64<<10, &body); err != nil {
		writeError(w, r, err)
		return
	}
	cookie := strings.TrimSpace(body.Cookie)
	if cookie == "" {
		writeError(w, r, music.ErrBadRequest("缺少 cookie"))
		return
	}
	// sidecar 挂起时不能让 /status 一直挂着：给它一个硬超时。
	profileCtx, cancelProfile := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancelProfile()
	profile, err := s.auth.Profile(profileCtx, platform, cookie)
	if err != nil {
		writeError(w, r, authError(err))
		return
	}
	sess := sessionFrom(r.Context())
	sess = s.sessions.SetCookie(sess.ID, string(platform), cookie)
	s.sessions.SetAccount(sess.ID, string(platform), toMusicAccount(profile))
	if err := s.sessions.Save(); err != nil {
		s.log.Warn("persist session after cookie login", "err", err, "provider", string(platform))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": string(platform), "status": "success", "profile": profile,
	})
}

// handleLogout 清除该平台的登录态。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	platform, _, err := s.authProvider(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	sess := sessionFrom(r.Context())
	// QQ 的登录态在 sidecar 里（现在是加密落盘的）：只清网关这一侧，重启后
	// 又会从文件里恢复回来，所以退出时要顺手让 sidecar 也登出。
	if platform == auth.Tencent && s.qq != nil && s.qq.Enabled() {
		if cookie := sess.Cookie(string(platform)); strings.TrimSpace(cookie) != "" {
			if err := s.qq.Logout(r.Context(), cookie); err != nil {
				s.log.Warn("qq sidecar logout failed", "err", err)
			}
		}
	}
	s.sessions.ClearProvider(sess.ID, string(platform))
	if err := s.sessions.Save(); err != nil {
		s.log.Warn("persist session after logout", "err", err, "provider", string(platform))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": string(platform)})
}

// handlePasswordLogin 保留网易云的账号密码登录（走 api-enhanced）。
func (s *Server) handlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	provider, providerID, err := s.providerFor(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	authProvider, ok := provider.(music.PasswordAuthenticator)
	if !ok {
		writeError(w, r, music.ErrNotSupported("%s 不支持账号密码登录", providerID))
		return
	}
	var body passwordLoginRequest
	if err := decodeJSON(r, 64<<10, &body); err != nil {
		writeError(w, r, err)
		return
	}
	if strings.TrimSpace(body.Password) == "" && strings.TrimSpace(body.MD5Password) == "" {
		writeError(w, r, music.ErrBadRequest("缺少密码"))
		return
	}
	sess := sessionFrom(r.Context())
	result, err := authProvider.LoginByPassword(r.Context(), sess.Cookie(providerID), music.Credential{
		Phone: strings.TrimSpace(body.Phone), Email: strings.TrimSpace(body.Email),
		Password: body.Password, MD5Password: strings.TrimSpace(body.MD5Password),
		CountryCode: strings.TrimSpace(body.CountryCode),
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	if result.Cookie != "" {
		sess = s.sessions.SetCookie(sess.ID, providerID, result.Cookie)
	}
	if result.Account != nil {
		sess = s.sessions.SetAccount(sess.ID, providerID, result.Account)
	}
	if err := s.sessions.Save(); err != nil {
		s.log.Warn("persist session after password login", "err", err, "provider", providerID)
	}
	writeJSON(w, http.StatusOK, result)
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
func (s *Server) fillProfile(ctx context.Context, platform auth.Platform, result *auth.Result, cookie string) {
	if result == nil || result.Status != auth.StatusSuccess || result.Profile != nil {
		return
	}
	if cookie != "" {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if profile, err := s.auth.Profile(probeCtx, platform, cookie); err == nil && profile != nil {
			result.Profile = profile
			return
		}
	}
	result.Profile = &auth.Profile{
		Platform: platform,
		Nickname: "已登录",
	}
}

// persistLogin 把扫码结果里的 cookie / 资料写进会话。
func (s *Server) persistLogin(sess *session.Session, platform auth.Platform, result *auth.Result) *session.Session {
	if result.Cookie != "" {
		sess = s.sessions.SetCookie(sess.ID, string(platform), result.Cookie)
	}
	// 兜底 profile 的 UserID 可能为空：写进会话会让 /me/* 的缓存永远不命中。
	if result.Profile != nil && result.Profile.UserID != "" {
		s.sessions.SetAccount(sess.ID, string(platform), toMusicAccount(result.Profile))
	}
	if result.Status == auth.StatusSuccess {
		if err := s.sessions.Save(); err != nil {
			s.log.Warn("persist session after login", "err", err)
		}
	}
	return sess
}

// toMusicAccount 把账号资料转成会话里存的结构（保持与旧接口兼容）。
func toMusicAccount(profile *auth.Profile) *music.Account {
	if profile == nil {
		return nil
	}
	account := &music.Account{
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
