package netease

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heihei783/saku_music/internal/domain"
)

// tierSidecar 模拟 api-enhanced /song/url/v1：按 level 返回不同结果。
func tierSidecar(t *testing.T, byLevel map[string]string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/song/url/v1", func(w http.ResponseWriter, r *http.Request) {
		body, ok := byLevel[r.URL.Query().Get("level")]
		if !ok {
			body = `{"data":[]}`
		}
		_, _ = w.Write([]byte(body))
	})
	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw
}

func newSidecarAdapter(t *testing.T, gw *httptest.Server) *Adapter {
	t.Helper()
	adapter := NewAdapter(gw.Client(), gw.URL)
	return adapter
}

// TestTrialOnlyReturnsExplicitError 回归：只有 30 秒试听时必须明确报错，
// 而不是把试听地址当正常播放地址返回（用户会以为播放器坏了）。
func TestTrialOnlyReturnsExplicitError(t *testing.T) {
	trial := `{"data":[{"url":"https://x/trial.mp3","size":240000,"br":128000,"freeTrialInfo":{"start":0,"end":30}}]}`
	gw := tierSidecar(t, map[string]string{
		"exhigh":   trial,
		"lossless": trial,
		"hires":    trial,
	})
	adapter := newSidecarAdapter(t, gw)

	_, err := adapter.Fetch(context.Background(), domain.CatalogURL, "1", domain.CatalogOptions{BR: 320})
	if err == nil {
		t.Fatal("trial-only response must not be returned as a playable url")
	}
	if !strings.Contains(err.Error(), "试听") {
		t.Fatalf("expected a trial/permission error, got %v", err)
	}
}

// TestUpgradeTierFindsFullTrack 低档位只给试听时，升档要到完整地址。
func TestUpgradeTierFindsFullTrack(t *testing.T) {
	trial := `{"data":[{"url":"https://x/trial.mp3","size":240000,"br":128000,"freeTrialInfo":{"start":0,"end":30}}]}`
	full := `{"data":[{"url":"https://x/full.flac","size":30000000,"br":999000}]}`
	gw := tierSidecar(t, map[string]string{
		"exhigh":   trial,
		"lossless": full,
	})
	adapter := newSidecarAdapter(t, gw)

	result, err := adapter.Fetch(context.Background(), domain.CatalogURL, "1", domain.CatalogOptions{BR: 320})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if result.Media == nil || result.Media.URL != "https://x/full.flac" {
		t.Fatalf("expected the lossless url, got %+v", result.Media)
	}
	if result.Media.BR != 999 {
		t.Fatalf("unexpected br: %d", result.Media.BR)
	}
}

// TestSidecarSendsSessionCookieToURL 播放请求必须带登录 cookie。
func TestSidecarSendsSessionCookieToURL(t *testing.T) {
	var gotCookie string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`{"data":[{"url":"https://x/a.mp3","size":1,"br":320000}]}`))
	}))
	defer gw.Close()

	adapter := newSidecarAdapter(t, gw)
	if _, err := adapter.Fetch(context.Background(), domain.CatalogURL, "1",
		domain.CatalogOptions{BR: 320, Cookie: "MUSIC_U=abc; MUSIC_A=def"}); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if !strings.Contains(gotCookie, "MUSIC_U=abc") || !strings.Contains(gotCookie, "MUSIC_A=def") {
		t.Fatalf("session cookie missing: %q", gotCookie)
	}
}

// TestOnCookieReceivesRotation 上游轮换的 Set-Cookie 必须回传给调用方写回会话。
func TestOnCookieReceivesRotation(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "MUSIC_A", Value: "rotated"})
		_, _ = w.Write([]byte(`{"data":[{"url":"https://x/a.mp3","size":1,"br":320000}]}`))
	}))
	defer gw.Close()

	var captured []string
	adapter := newSidecarAdapter(t, gw)
	_, err := adapter.Fetch(context.Background(), domain.CatalogURL, "1", domain.CatalogOptions{
		BR: 320, Cookie: "MUSIC_U=abc",
		OnCookie: func(values []string) { captured = append(captured, values...) },
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(captured) == 0 || !strings.Contains(strings.Join(captured, ";"), "MUSIC_A=rotated") {
		t.Fatalf("rotated cookie not reported: %v", captured)
	}
}
