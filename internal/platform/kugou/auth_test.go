package kugou

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heihei783/saku_music/internal/domain"
)

// fakeSidecar 只实现酷狗账号需要的四个端点。
func fakeSidecar(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/login/qr/key", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":{"qrcode":"QR-1","qrcode_img":"data:image/png;base64,AAA"}}`))
	})

	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("key") {
		case "QR-DONE":
			http.SetCookie(w, &http.Cookie{Name: "token", Value: "T1"})
			http.SetCookie(w, &http.Cookie{Name: "userid", Value: "42"})
			_, _ = w.Write([]byte(`{"status":1,"data":{"status":4}}`))
		case "QR-EXPIRED":
			_, _ = w.Write([]byte(`{"status":1,"data":{"status":0}}`))
		default:
			_, _ = w.Write([]byte(`{"status":1,"data":{"status":1}}`))
		}
	})

	mux.HandleFunc("/captcha/sent", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("mobile") == "" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"status":0,"error_code":20010,"data":"手机格式不正确"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"data":{"count":5}}`))
	})

	mux.HandleFunc("/login/cellphone", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("code") != "123456" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"status":0,"error_code":20010,"data":"验证码错误"}`))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "token", Value: "T1"})
		http.SetCookie(w, &http.Cookie{Name: "userid", Value: "42"})
		_, _ = w.Write([]byte(`{"status":1,"data":{"userid":42}}`))
	})

	mux.HandleFunc("/user/detail", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "token=T1") {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"status":0,"error_code":20018,"data":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"error_code":0,"data":{"nickname":"酷狗用户","pic":"http://img/x.jpg","vip_type":1}}`))
	})

	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw
}

func TestSidecarCapabilities(t *testing.T) {
	adapter := NewAuth("http://127.0.0.1:1", 0)
	caps := adapter.Capabilities()
	if !caps.QR || !caps.SMS || !caps.Cookie {
		t.Fatalf("sidecar mode should support qr+sms+cookie: %+v", caps)
	}
	if fallback := NewAuth("", 0); fallback.Capabilities().SMS {
		t.Fatal("pure Go fallback must not claim sms")
	}
}

func TestBeginQRFromSidecar(t *testing.T) {
	gw := fakeSidecar(t)
	adapter := NewAuth(gw.URL, 0)

	challenge, err := adapter.BeginQR(context.Background())
	if err != nil {
		t.Fatalf("begin qr: %v", err)
	}
	if challenge.Key != "QR-1" || !strings.HasPrefix(challenge.Image, "data:image/png") {
		t.Fatalf("unexpected challenge: %+v", challenge)
	}
	var _ = json.Valid
}

func TestPollQRSuccessCarriesCookie(t *testing.T) {
	gw := fakeSidecar(t)
	adapter := NewAuth(gw.URL, 0)

	pending, err := adapter.PollQR(context.Background(), "QR-1")
	if err != nil || pending.Status != domain.AuthWaiting {
		t.Fatalf("pending: %v %+v", err, pending)
	}

	done, err := adapter.PollQR(context.Background(), "QR-DONE")
	if err != nil {
		t.Fatalf("done: %v", err)
	}
	if done.Status != domain.AuthSuccess {
		t.Fatalf("expected success, got %+v", done)
	}
	if !strings.Contains(done.Cookie, "token=T1") || !strings.Contains(done.Cookie, "userid=42") {
		t.Fatalf("cookie not captured: %q", done.Cookie)
	}
	// Profile 由 handler 的 fillProfile 统一补，PollQR 只负责状态与 cookie。
	if done.Profile != nil {
		t.Fatalf("PollQR should not fetch profile, got %+v", done.Profile)
	}

	expired, err := adapter.PollQR(context.Background(), "QR-EXPIRED")
	if err != nil || expired.Status != domain.AuthExpired {
		t.Fatalf("expired: %v %+v", err, expired)
	}
}

func TestSendCodeAndLoginBySMS(t *testing.T) {
	gw := fakeSidecar(t)
	adapter := NewAuth(gw.URL, 0)
	ctx := context.Background()

	if err := adapter.SendCode(ctx, "", ""); err == nil || !strings.Contains(err.Error(), "手机格式不正确") {
		t.Fatalf("expected upstream reason, got %v", err)
	}
	if err := adapter.SendCode(ctx, "13800000000", "86"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err := adapter.LoginBySMS(ctx, "13800000000", "000000", "86"); err == nil || !strings.Contains(err.Error(), "验证码错误") {
		t.Fatalf("expected code error, got %v", err)
	}
	result, err := adapter.LoginBySMS(ctx, "13800000000", "123456", "86")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if result.Status != domain.AuthSuccess || result.Cookie == "" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Profile == nil || result.Profile.UserID != "42" {
		t.Fatalf("profile: %+v", result.Profile)
	}
}

func TestProfileRejectsInvalidCookie(t *testing.T) {
	gw := fakeSidecar(t)
	adapter := NewAuth(gw.URL, 0)

	if _, err := adapter.Profile(context.Background(), ""); err == nil {
		t.Fatal("empty cookie should fail")
	}
	if _, err := adapter.Profile(context.Background(), "token=bad; userid=42"); err == nil {
		t.Fatal("invalid cookie should fail")
	}
	profile, err := adapter.Profile(context.Background(), "token=T1; userid=42")
	if err != nil || profile.Nickname != "酷狗用户" || !profile.VIP {
		t.Fatalf("profile: %v %+v", err, profile)
	}
}

// TestPollQRWithoutTokenFails 回归 P1：sidecar 对每个请求都下发设备 cookie，
// 若只有设备 cookie 没有 token，必须报错而不是当成登录成功。
func TestPollQRWithoutTokenFails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "KUGOU_API_MID", Value: "device-only"})
		_, _ = w.Write([]byte(`{"status":1,"error_code":0,"data":{"status":4}}`))
	})
	gw := httptest.NewServer(mux)
	defer gw.Close()

	adapter := NewAuth(gw.URL, 0)
	if _, err := adapter.PollQR(context.Background(), "KEY"); err == nil {
		t.Fatal("status=4 without token must fail")
	}
}

// TestPollQRPropagatesUpstreamError 回归 P2：顶层 status != 1 时不能当作过期。
func TestPollQRPropagatesUpstreamError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":0,"error_code":20010,"data":"请求过于频繁"}`))
	})
	gw := httptest.NewServer(mux)
	defer gw.Close()

	adapter := NewAuth(gw.URL, 0)
	if _, err := adapter.PollQR(context.Background(), "KEY"); err == nil ||
		!strings.Contains(err.Error(), "轮询二维码失败") {
		t.Fatalf("expected upstream error, got %v", err)
	}
}
