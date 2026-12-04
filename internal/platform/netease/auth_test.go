package netease

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// recorder 记录每次请求的 _t 与 cookie，用来断言"破缓存 + 会话延续"。
type recorder struct {
	mu      sync.Mutex
	times   []string
	cookies []string
}

func (r *recorder) snapshot() ([]string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.times...), append([]string{}, r.cookies...)
}

func fakeNeteaseSidecar(t *testing.T) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{}
	mux := http.NewServeMux()

	record := func(r *http.Request) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		rec.times = append(rec.times, r.URL.Query().Get("_t"))
		rec.cookies = append(rec.cookies, r.Header.Get("Cookie"))
	}

	mux.HandleFunc("/login/qr/key", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		http.SetCookie(w, &http.Cookie{Name: "NMTID", Value: "anon-1"})
		_, _ = w.Write([]byte(`{"code":200,"data":{"code":200,"unikey":"KEY-1"}}`))
	})
	mux.HandleFunc("/login/qr/create", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"code":200,"data":{"qrurl":"https://music.163.com/login?codekey=KEY-1","qrimg":"data:image/png;base64,AAA"}}`))
	})
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"code":801,"message":"等待扫码","cookie":""}`))
	})
	mux.HandleFunc("/captcha/sent", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"code":200}`))
	})
	mux.HandleFunc("/login/status", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"data":{"code":200,"profile":{"userId":42,"nickname":"tester","vipType":11}}}`))
	})

	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw, rec
}

// TestRequestsCarryFreshTimestamp 防回归：每个请求都必须带唯一 _t，
// 否则 api-enhanced 的 2 分钟 apicache 会让扫码/登录"没反应"。
func TestRequestsCarryFreshTimestamp(t *testing.T) {
	gw, rec := fakeNeteaseSidecar(t)
	provider := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if err := provider.SendCode(ctx, "13800000000", "86"); err != nil {
		t.Fatalf("send code: %v", err)
	}
	if err := provider.SendCode(ctx, "13800000000", "86"); err != nil {
		t.Fatalf("send code #2: %v", err)
	}

	times, _ := rec.snapshot()
	if len(times) != 2 {
		t.Fatalf("expected 2 upstream hits, got %d", len(times))
	}
	for i, stamp := range times {
		if strings.TrimSpace(stamp) == "" {
			t.Fatalf("request %d missing _t", i)
		}
	}
	if times[0] == times[1] {
		t.Fatalf("_t must be unique, both were %q", times[0])
	}
}

// TestAnonCookieContinuity 发码与登录必须共用同一个匿名会话。
func TestAnonCookieContinuity(t *testing.T) {
	gw, rec := fakeNeteaseSidecar(t)
	provider := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if _, err := provider.BeginQR(ctx); err != nil {
		t.Fatalf("begin qr: %v", err)
	}
	if _, err := provider.PollQR(ctx, "KEY-1"); err != nil {
		t.Fatalf("poll: %v", err)
	}

	_, cookies := rec.snapshot()
	if len(cookies) < 2 {
		t.Fatalf("expected at least 2 requests, got %d", len(cookies))
	}
	// /login/qr/key 建立会话，/login/qr/create 与 /login/qr/check 必须带上它。
	for i, cookie := range cookies[1:] {
		if !strings.Contains(cookie, "NMTID=anon-1") {
			t.Fatalf("request %d did not reuse anon cookie: %q", i+1, cookie)
		}
	}
}

// TestBeginQRStartsNewSession 每次生成二维码都要换会话，避免复用已消费的 unikey。
func TestBeginQRStartsNewSession(t *testing.T) {
	gw, rec := fakeNeteaseSidecar(t)
	provider := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if _, err := provider.BeginQR(ctx); err != nil {
		t.Fatalf("first qr: %v", err)
	}
	if _, err := provider.BeginQR(ctx); err != nil {
		t.Fatalf("second qr: %v", err)
	}

	_, cookies := rec.snapshot()
	// 第二次的 /login/qr/key（下标 2：key, create, key, create）必须不带旧 cookie。
	if len(cookies) < 3 {
		t.Fatalf("unexpected request count: %d", len(cookies))
	}
	if strings.Contains(cookies[2], "NMTID=anon-1") {
		t.Fatalf("second BeginQR reused the old session: %q", cookies[2])
	}
}

// TestPollQRMapsStatuses 校验状态码映射与显式错误。
func TestPollQRMapsStatuses(t *testing.T) {
	gw, _ := fakeNeteaseSidecar(t)
	provider := NewAuth(gw.URL, 0)

	result, err := provider.PollQR(context.Background(), "KEY-1")
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if result.Status != "waiting" || result.Message != "等待扫码" {
		t.Fatalf("unexpected result: %+v", result)
	}
}
