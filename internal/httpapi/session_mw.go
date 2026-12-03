package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/heihei783/saku_music/internal/session"
)

// SessionCookieName is the browser-facing session cookie.
const SessionCookieName = "saku_sid"

// SessionHeader lets non-browser clients (Flutter / 小程序 / agent) carry the
// session without cookies, and echoes the resolved id back on every response.
const SessionHeader = "X-Session-Id"

var sessionIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type ctxKey int

const (
	ctxKeyRequestID ctxKey = iota
	ctxKeySession
)

func requestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

func sessionFrom(ctx context.Context) *session.Session {
	if v, ok := ctx.Value(ctxKeySession).(*session.Session); ok {
		return v
	}
	return nil
}

// rule: cookie first, then X-Session-Id, then Authorization: Bearer.
func sessionIDFromRequest(r *http.Request) string {
	if c, err := r.Cookie(SessionCookieName); err == nil {
		if sessionIDPattern.MatchString(c.Value) {
			return c.Value
		}
	}
	if v := strings.TrimSpace(r.Header.Get(SessionHeader)); sessionIDPattern.MatchString(v) {
		return v
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		if bearer, ok := strings.CutPrefix(auth, "Bearer "); ok {
			bearer = strings.TrimSpace(bearer)
			if sessionIDPattern.MatchString(bearer) {
				return bearer
			}
		}
	}
	return ""
}

// sessionMiddleware guarantees a session for API calls and exposes it in the
// request context.
//
// 两条纪律（都来自审查结论）：
//  1. 静态资源与探活不建会话：否则 /healthz 每次被轮询都会新建一条会话并触发写盘。
//  2. 浏览器请求不回显 X-Session-Id：cookie 已经 HttpOnly，再把它写到响应头
//     等于把"脚本读不到"的保护重新打开（还被 CORS 暴露出去）。
func (s *Server) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sid := sessionIDFromRequest(r)
		issued := false
		if sid == "" {
			if !needsSession(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			sid = randomID(16)
			issued = true
		}
		sess := s.sessions.Ensure(sid)
		if issued {
			http.SetCookie(w, &http.Cookie{
				Name:     SessionCookieName,
				Value:    sid,
				Path:     "/",
				HttpOnly: true,
				Secure:   s.cookieSecure(r),
				SameSite: http.SameSiteLaxMode,
				MaxAge:   int(s.cfg.SessionTTL.Seconds()),
			})
		}
		// 只在"API 客户端"场景回显 sid：请求显式带了 header/Bearer，或 UA 明显不是浏览器。
		if shouldEchoSession(r) {
			w.Header().Set(SessionHeader, sid)
		}
		ctx := context.WithValue(r.Context(), ctxKeySession, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// needsSession 决定哪些路径需要会话。
func needsSession(path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/"), strings.HasPrefix(path, "/meting"), path == "/api.php":
		return true
	default:
		return false
	}
}

// shouldEchoSession 判断是否把 sid 回显给调用方。
func shouldEchoSession(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get(SessionHeader)) != "" || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return true
	}
	ua := strings.ToLower(r.UserAgent())
	return !strings.Contains(ua, "mozilla") && ua != ""
}

// cookieSecure 在 HTTPS（或反代声明 https）时给 cookie 加 Secure。
func (s *Server) cookieSecure(r *http.Request) bool {
	if s.cfg.CookieSecure {
		return true
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
