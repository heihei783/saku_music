package transport

import (
	"github.com/heihei783/saku_music/internal/transport/middleware"
	"net/http"
	"testing"
)

// TestHealthzDoesNotCreateSession 回归 P1：探活不该制造会话（否则每次探测都写盘）。
func TestHealthzDoesNotCreateSession(t *testing.T) {
	h := newHarness(t)

	for i := 0; i < 5; i++ {
		resp, err := h.client.Get(h.gateway.URL + "/healthz")
		if err != nil {
			t.Fatalf("healthz: %v", err)
		}
		resp.Body.Close()
		if sid := resp.Header.Get(middleware.SessionHeader); sid != "" {
			t.Fatalf("healthz should not issue a session, got %q", sid)
		}
		for _, c := range resp.Cookies() {
			if c.Name == middleware.SessionCookieName {
				t.Fatalf("healthz should not set %s", middleware.SessionCookieName)
			}
		}
	}
}

// TestBrowserDoesNotGetSessionHeader 浏览器 UA 的响应不回显 sid（HttpOnly 才有意义）。
func TestBrowserDoesNotGetSessionHeader(t *testing.T) {
	h := newHarness(t)

	req, _ := http.NewRequest(http.MethodGet, h.gateway.URL+"/api/v1/providers", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/120")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get(middleware.SessionHeader); sid != "" {
		t.Fatalf("browser response must not expose %s, got %q", middleware.SessionHeader, sid)
	}
}

// TestCORSRejectsForeignOrigin 回归 P1：非白名单 Origin 不给凭据。
func TestCORSRejectsForeignOrigin(t *testing.T) {
	h := newHarness(t)

	req, _ := http.NewRequest(http.MethodGet, h.gateway.URL+"/api/v1/providers", nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("foreign origin must not be allowed, got %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("credentials must not be allowed for foreign origin, got %q", got)
	}
}

// TestCORSAllowsLoopbackOrigin 本机回环仍然放行（studio 之外的本地调试）。
func TestCORSAllowsLoopbackOrigin(t *testing.T) {
	h := newHarness(t)

	req, _ := http.NewRequest(http.MethodGet, h.gateway.URL+"/api/v1/providers", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("loopback origin should be allowed, got %q", got)
	}
}
