package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/config"
	"github.com/heihei783/saku_music/internal/httpapi"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/session"
)

// stubAuth 是可注入的账号实现。
type stubAuth struct {
	platform auth.Platform
	caps     auth.Capabilities
}

func (s stubAuth) Platform() auth.Platform         { return s.platform }
func (s stubAuth) Capabilities() auth.Capabilities { return s.caps }

func (s stubAuth) BeginQR(context.Context) (*auth.Challenge, error) {
	return &auth.Challenge{Provider: s.platform, Key: "key-1", URL: "https://qr", Image: "data:image/png;base64,AAA"}, nil
}

func (s stubAuth) PollQR(context.Context, string) (*auth.Result, error) {
	return &auth.Result{
		Platform: s.platform, Status: auth.StatusSuccess, Cookie: "token=abc",
		Profile: &auth.Profile{Platform: s.platform, UserID: "7", Nickname: "saku-user"},
	}, nil
}

func (s stubAuth) Profile(_ context.Context, cookie string) (*auth.Profile, error) {
	if !strings.Contains(cookie, "token=") {
		return nil, auth.NewError("unauthorized", s.platform, "cookie 无效")
	}
	return &auth.Profile{Platform: s.platform, UserID: "7", Nickname: "saku-user", VIP: true, VIPLabel: "VIP"}, nil
}

func newAuthGateway(t *testing.T, providers ...auth.Provider) (*httptest.Server, *session.Store) {
	t.Helper()
	log := testLogger()
	store, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, log)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", SessionTTL: time.Hour, MaxRawBody: 1 << 20}
	server := httpapi.New(cfg, music.NewRegistry(), store, nil,
		catalog.NewService(), auth.NewService(providers...), log)
	gw := httptest.NewServer(server.Handler())
	t.Cleanup(gw.Close)
	return gw, store
}

func TestAuthCapabilitiesAndQRRouting(t *testing.T) {
	gw, _ := newAuthGateway(t,
		stubAuth{platform: auth.Netease, caps: auth.Capabilities{QR: true, Cookie: true}},
		stubAuth{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}},
	)

	var caps struct {
		Provider     string `json:"provider"`
		Capabilities struct {
			QR     bool `json:"qr"`
			Cookie bool `json:"cookie"`
		} `json:"capabilities"`
	}
	if code := getJSON(t, gw, "/api/v1/auth/kugou/capabilities", &caps); code != http.StatusOK {
		t.Fatalf("capabilities: %d", code)
	}
	if caps.Provider != "kugou" || caps.Capabilities.QR || !caps.Capabilities.Cookie {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	var challenge struct {
		Provider string `json:"provider"`
		Key      string `json:"key"`
		Image    string `json:"qrImage"`
	}
	if code := getJSON(t, gw, "/api/v1/auth/netease/qr-dummy", nil); code != http.StatusNotFound {
		t.Fatalf("unexpected route should 404, got %d", code)
	}
	resp, err := http.Post(gw.URL+"/api/v1/auth/netease/qr", "application/json", nil)
	if err != nil {
		t.Fatalf("post qr: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("qr: %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&challenge); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	if challenge.Provider != "netease" || challenge.Key != "key-1" || challenge.Image == "" {
		t.Fatalf("unexpected challenge: %+v", challenge)
	}
}

func TestAuthCookieLoginPersistsSession(t *testing.T) {
	gw, store := newAuthGateway(t, stubAuth{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}})

	body := bytes.NewBufferString(`{"cookie":"kw_token=abc; userid=7"}`)
	resp, err := http.Post(gw.URL+"/api/v1/auth/kugou/cookie", "application/json", body)
	if err != nil {
		t.Fatalf("cookie login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cookie login: %d", resp.StatusCode)
	}
	sid := resp.Header.Get("X-Session-Id")
	if sid == "" {
		t.Fatal("missing session id")
	}
	sess, ok := store.Get(sid)
	if !ok {
		t.Fatal("session not stored")
	}
	if sess.Cookie("kugou") != "kw_token=abc; userid=7" {
		t.Fatalf("cookie not persisted: %+v", sess.Cookies)
	}
	if account := sess.Account("kugou"); account == nil || account.Nickname != "saku-user" {
		t.Fatalf("account not persisted: %+v", account)
	}
}

func TestAuthCookieLoginRejectsEmpty(t *testing.T) {
	gw, _ := newAuthGateway(t, stubAuth{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}})
	body := bytes.NewBufferString(`{"cookie":""}`)
	resp, err := http.Post(gw.URL+"/api/v1/auth/kugou/cookie", "application/json", body)
	if err != nil {
		t.Fatalf("cookie login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
}

func TestAuthStatusUnauthorizedIs200(t *testing.T) {
	gw, _ := newAuthGateway(t, stubAuth{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}})
	var payload struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if code := getJSON(t, gw, "/api/v1/auth/kugou/status", &payload); code != http.StatusOK {
		t.Fatalf("status: %d", code)
	}
	if payload.LoggedIn {
		t.Fatal("fresh session should not be logged in")
	}
}
