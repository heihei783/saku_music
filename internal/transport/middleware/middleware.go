// Package middleware provides HTTP session, CORS, request-ID logging, and panic recovery.
package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/config"
	"github.com/heihei783/saku_music/internal/infra/session"
	"github.com/heihei783/saku_music/internal/transport/response"
)

const (
	SessionCookieName = "saku_sid"
	SessionHeader     = "X-Session-Id"
)

var sessionIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type ctxKey int

const ctxKeySession ctxKey = iota

// SessionFrom extracts the resolved session from ctx.
func SessionFrom(ctx context.Context) *session.Session {
	if v, ok := ctx.Value(ctxKeySession).(*session.Session); ok {
		return v
	}
	return nil
}

// Recover catches panics and responds with the unified 500 error envelope.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					if rec == http.ErrAbortHandler {
						panic(rec)
					}
					if log != nil {
						log.Error("panic in handler",
							"path", r.URL.Path,
							"panic", rec,
							"stack", string(debug.Stack()),
						)
					}
					response.Error(w, r, domain.NewError(http.StatusInternalServerError, domain.CodeInternal, "服务内部错误"))
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Log assigns a RequestID and logs request duration and status.
func Log(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := response.RandomID(8)
			ctx := response.WithRequestID(r.Context(), requestID)
			r = r.WithContext(ctx)
			w.Header().Set("X-Request-Id", requestID)

			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)

			if log == nil {
				return
			}
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			} else if rec.status >= 400 {
				level = slog.LevelWarn
			}
			log.Log(ctx, level, "http",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"bytes", rec.bytes,
				"ms", time.Since(start).Milliseconds(),
				"req", requestID,
			)
		})
	}
}

// CORS enforces the origin allowlist for credentialed cross-origin requests.
func CORS(cfg config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			allowed := origin != "" && originAllowed(cfg.AllowedOrigins, origin)
			if allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Expose-Headers", SessionHeader+", X-Request-Id")
			}
			if origin != "" {
				w.Header().Add("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				if allowed {
					w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization,"+SessionHeader+",X-Requested-With")
					w.Header().Set("Access-Control-Max-Age", "600")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Session resolves or issues saku_sid for API endpoints.
func Session(cfg config.Config, store *session.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sid := sessionIDFromRequest(r)
			issued := false
			if sid == "" {
				if !needsSession(r.URL.Path) {
					next.ServeHTTP(w, r)
					return
				}
				sid = response.RandomID(16)
				issued = true
			}
			sess := store.Ensure(sid)
			if issued {
				http.SetCookie(w, &http.Cookie{
					Name:     SessionCookieName,
					Value:    sid,
					Path:     "/",
					HttpOnly: true,
					Secure:   cookieSecure(cfg, r),
					SameSite: http.SameSiteLaxMode,
					MaxAge:   int(cfg.SessionTTL.Seconds()),
				})
			}
			if shouldEchoSession(r) {
				w.Header().Set(SessionHeader, sid)
			}
			ctx := context.WithValue(r.Context(), ctxKeySession, sess)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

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

func needsSession(path string) bool {
	return strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/meting") || path == "/api.php"
}

func shouldEchoSession(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get(SessionHeader)) != "" || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return true
	}
	ua := strings.ToLower(r.UserAgent())
	return !strings.Contains(ua, "mozilla") && ua != ""
}

func cookieSecure(cfg config.Config, r *http.Request) bool {
	if cfg.CookieSecure {
		return true
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func originAllowed(extra []string, origin string) bool {
	normalized := strings.TrimRight(strings.ToLower(origin), "/")
	for _, allowed := range extra {
		if strings.TrimRight(strings.ToLower(allowed), "/") == normalized {
			return true
		}
	}
	rest, ok := strings.CutPrefix(normalized, "http://")
	if !ok {
		rest, ok = strings.CutPrefix(normalized, "https://")
	}
	if !ok {
		return false
	}
	host := rest
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	if h, _, found := strings.Cut(host, ":"); found {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
