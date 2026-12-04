package transport

import (
	"github.com/heihei783/saku_music/internal/domain"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// TestSMSSendRequiresMobile 校验参数校验。
func TestSMSSendRequiresMobile(t *testing.T) {
	gw, _ := newAuthGateway(t, stubSMS{platform: domain.Netease})
	body := bytes.NewBufferString(`{"mobile":""}`)
	resp, err := http.Post(gw.URL+"/api/v1/auth/netease/sms/send", "application/json", body)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
}

// TestSMSSendAndLogin 校验发送与登录的成功路径（假 provider）。
func TestSMSSendAndLogin(t *testing.T) {
	gw, store := newAuthGateway(t, stubSMS{platform: domain.Netease})

	resp, err := http.Post(gw.URL+"/api/v1/auth/netease/sms/send", "application/json",
		bytes.NewBufferString(`{"mobile":"13800001111","countryCode":"86"}`))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send: %d", resp.StatusCode)
	}
	var sent struct {
		Sent   bool   `json:"sent"`
		Mobile string `json:"mobile"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sent); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !sent.Sent || sent.Mobile != "138****1111" {
		t.Fatalf("unexpected send response: %+v", sent)
	}

	loginResp, err := http.Post(gw.URL+"/api/v1/auth/netease/sms/login", "application/json",
		bytes.NewBufferString(`{"mobile":"13800001111","code":"123456","countryCode":"86"}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", loginResp.StatusCode)
	}
	var payload struct {
		Status  string `json:"status"`
		Account *struct {
			Nickname string `json:"nickname"`
		} `json:"account"`
	}
	if err := json.NewDecoder(loginResp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if payload.Status != "success" || payload.Account == nil || payload.Account.Nickname != "sms-user" {
		t.Fatalf("unexpected login payload: %+v", payload)
	}

	sid := loginResp.Header.Get("X-Session-Id")
	sess, ok := store.Get(sid)
	if !ok {
		t.Fatal("session missing")
	}
	if sess.Cookie("netease") != "MUSIC_U=sms-cookie" {
		t.Fatalf("cookie not persisted: %+v", sess.Cookies)
	}
}

// TestSMSUnsupportedPlatform 校验没实现短信的平台返回 501。
func TestSMSUnsupportedPlatform(t *testing.T) {
	gw, _ := newAuthGateway(t,
		stubAuth{platform: domain.Kugou, caps: domain.AuthCapabilities{Cookie: true}},
	)
	resp, err := http.Post(gw.URL+"/api/v1/auth/kugou/sms/send", "application/json",
		bytes.NewBufferString(`{"mobile":"13800001111"}`))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d", resp.StatusCode)
	}
}

// stubSMS 同时实现 QR/Cookie 与短信登录。
type stubSMS struct {
	platform domain.Platform
}

func (s stubSMS) Platform() domain.Platform { return s.platform }

func (s stubSMS) Capabilities() domain.AuthCapabilities {
	return domain.AuthCapabilities{QR: true, Cookie: true, SMS: true}
}

func (s stubSMS) BeginQR(ctx context.Context) (*domain.AuthChallenge, error) {
	return &domain.AuthChallenge{Provider: s.platform, Key: "k"}, nil
}

func (s stubSMS) PollQR(ctx context.Context, key string) (*domain.AuthResult, error) {
	return &domain.AuthResult{Platform: s.platform, Status: domain.AuthWaiting}, nil
}

func (s stubSMS) Profile(ctx context.Context, cookie string) (*domain.AuthProfile, error) {
	return &domain.AuthProfile{Platform: s.platform, UserID: "7", Nickname: "sms-user"}, nil
}

func (s stubSMS) SendCode(ctx context.Context, mobile, countryCode string) error { return nil }

func (s stubSMS) LoginBySMS(ctx context.Context, mobile, code, countryCode string) (*domain.AuthResult, error) {
	if code != "123456" {
		return nil, domain.NewAuthError("unauthorized", s.platform, "验证码错误")
	}
	return &domain.AuthResult{
		Platform: s.platform, Status: domain.AuthSuccess, Cookie: "MUSIC_U=sms-cookie",
		Profile: &domain.AuthProfile{Platform: s.platform, UserID: "7", Nickname: "sms-user"},
	}, nil
}
