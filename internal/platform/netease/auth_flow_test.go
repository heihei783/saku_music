package netease

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// flowSidecar 覆盖扫码成功/失败、短信参数、status 三态。
type flowSidecar struct {
	mu       sync.Mutex
	queries  []url.Values
	qrCode   int
	cookie   string
	profiles string // status 响应体
}

func (f *flowSidecar) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, r.URL.Query())
}

func (f *flowSidecar) lastQuery() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		return nil
	}
	return f.queries[len(f.queries)-1]
}

func newFlowSidecar(t *testing.T, f *flowSidecar) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/qr/key", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		_, _ = w.Write([]byte(`{"code":200,"data":{"code":200,"unikey":"KEY"}}`))
	})
	mux.HandleFunc("/login/qr/create", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		_, _ = w.Write([]byte(`{"code":200,"data":{"qrurl":"https://music.163.com/login?codekey=KEY","qrimg":"data:image/png;base64,AAA"}}`))
	})
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		code, cookie := f.qrCode, f.cookie
		f.mu.Unlock()
		payload := map[string]any{"code": code, "message": "m"}
		if cookie != "" {
			payload["cookie"] = cookie
		}
		_ = json.NewEncoder(w).Encode(payload)
	})
	mux.HandleFunc("/captcha/sent", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		_, _ = w.Write([]byte(`{"code":200}`))
	})
	mux.HandleFunc("/login/cellphone", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		_, _ = w.Write([]byte(`{"code":200,"cookie":"MUSIC_U=abc; __csrf=xyz"}`))
	})
	mux.HandleFunc("/login/status", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		body := f.profiles
		f.mu.Unlock()
		_, _ = w.Write([]byte(body))
	})
	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw
}

func TestPollQRSucceedsWithCookie(t *testing.T) {
	f := &flowSidecar{qrCode: 803, cookie: "MUSIC_U=abc",
		profiles: `{"data":{"code":200,"profile":{"userId":7,"nickname":"n","vipType":11}}}`}
	gw := newFlowSidecar(t, f)
	provider := NewAuth(gw.URL, 0)

	result, err := provider.PollQR(context.Background(), "KEY")
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if result.Status != "success" || result.Cookie != "MUSIC_U=abc" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestPollQRSucceedsWithoutCookieFails(t *testing.T) {
	f := &flowSidecar{qrCode: 803, cookie: ""}
	gw := newFlowSidecar(t, f)
	provider := NewAuth(gw.URL, 0)

	if _, err := provider.PollQR(context.Background(), "KEY"); err == nil ||
		!strings.Contains(err.Error(), "没有返回 cookie") {
		t.Fatalf("expected explicit cookie error, got %v", err)
	}
}

func TestPollQRStatusMapping(t *testing.T) {
	cases := map[int]string{800: "expired", 802: "scanned", 799: "failed"}
	for code, want := range cases {
		f := &flowSidecar{qrCode: code}
		gw := newFlowSidecar(t, f)
		provider := NewAuth(gw.URL, 0)
		result, err := provider.PollQR(context.Background(), "KEY")
		if err != nil {
			t.Fatalf("code %d: %v", code, err)
		}
		if string(result.Status) != want {
			t.Fatalf("code %d: want %s got %s", code, want, result.Status)
		}
	}
}

func TestSMSContractUsesExpectedParams(t *testing.T) {
	f := &flowSidecar{}
	gw := newFlowSidecar(t, f)
	provider := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if err := provider.SendCode(ctx, "13800000000", "86"); err != nil {
		t.Fatalf("send: %v", err)
	}
	q := f.lastQuery()
	if q.Get("phone") != "13800000000" || q.Get("ctcode") != "86" {
		t.Fatalf("send params wrong: %v", q)
	}

	if _, err := provider.LoginBySMS(ctx, "13800000000", "123456", "86"); err != nil {
		t.Fatalf("login: %v", err)
	}
	q = f.lastQuery()
	if q.Get("phone") != "13800000000" || q.Get("captcha") != "123456" || q.Get("countrycode") != "86" {
		t.Fatalf("login params wrong: %v", q)
	}
}

func TestProfileThreeStates(t *testing.T) {
	ctx := context.Background()

	okSide := &flowSidecar{profiles: `{"data":{"code":200,"profile":{"userId":7,"nickname":"n"}}}`}
	gw := newFlowSidecar(t, okSide)
	profile, err := NewAuth(gw.URL, 0).Profile(ctx, "MUSIC_U=abc")
	if err != nil || profile.UserID != "7" {
		t.Fatalf("ok state: %v %+v", err, profile)
	}

	unauthSide := &flowSidecar{profiles: `{"data":{"code":301}}`}
	gw2 := newFlowSidecar(t, unauthSide)
	if _, err := NewAuth(gw2.URL, 0).Profile(ctx, "MUSIC_U=abc"); err == nil ||
		!strings.Contains(err.Error(), "失效") {
		t.Fatalf("301 should be unauthorized, got %v", err)
	}

	brokenSide := &flowSidecar{profiles: `<html>bad gateway</html>`}
	gw3 := newFlowSidecar(t, brokenSide)
	if _, err := NewAuth(gw3.URL, 0).Profile(ctx, "MUSIC_U=abc"); err == nil ||
		!strings.Contains(err.Error(), "解析账号资料失败") {
		t.Fatalf("broken body should be upstream error, got %v", err)
	}
}

// TestQRAndSMSUseSeparateSessions 回归 P0：两个登录流程的会话不能互相覆盖。
func TestQRAndSMSUseSeparateSessions(t *testing.T) {
	f := &flowSidecar{qrCode: 801}
	gw := newFlowSidecar(t, f)
	provider := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if _, err := provider.BeginQR(ctx); err != nil {
		t.Fatalf("qr: %v", err)
	}
	if err := provider.SendCode(ctx, "13800000000", "86"); err != nil {
		t.Fatalf("send: %v", err)
	}
	// 发码不应该清掉二维码会话：随后的 poll 仍要带 qr 会话（这里只验证不报错、状态正常）。
	if _, err := provider.PollQR(ctx, "KEY"); err != nil {
		t.Fatalf("poll after send: %v", err)
	}
}
