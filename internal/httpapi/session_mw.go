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

// sessionMiddleware guarantees a session for every API call and exposes it in
// the request context.
func (s *Server) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sid := sessionIDFromRequest(r)
		issued := false
		if sid == "" {
			sid = randomID(16)
			issued = true
		}
		sess := s.sessions.Ensure(sid)
		w.Header().Set(SessionHeader, sid)
		if issued {
			http.SetCookie(w, &http.Cookie{
				Name:     SessionCookieName,
				Value:    sid,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				MaxAge:   int(s.cfg.SessionTTL.Seconds()),
			})
		}
		ctx := context.WithValue(r.Context(), ctxKeySession, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
