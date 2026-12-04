package transport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/service"
	"github.com/heihei783/saku_music/internal/domain"
	"github.com/heihei783/saku_music/internal/infra/config"
	"github.com/heihei783/saku_music/internal/infra/session"
)

// TestMetingPassesSessionCookie 回归：登录态必须从会话传进曲库层，
// 否则播放地址会按匿名请求，登录用户也拿不到可播放链接。
func TestMetingPassesSessionCookie(t *testing.T) {
	adapter := &recordingAdapter{caps: domain.CatalogCapabilities{
		domain.CatalogURL: true, domain.CatalogSearch: true,
	}}
	log := testLogger()
	store, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, log)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", SessionTTL: time.Hour, MaxRawBody: 1 << 20}
	server := newTestServer(cfg, domain.NewRegistry(), store, nil,
		service.NewCatalogService(adapter),
		service.NewAuthService(stubAuth{platform: domain.Kugou, caps: domain.AuthCapabilities{Cookie: true}}),
		log)
	gw := httptest.NewServer(server.Handler())
	defer gw.Close()

	// 建立会话 + 用 cookie 登录（stub 会接受 token= 开头的 cookie）。
	// /healthz 不建会话，改用 API 路径拿 sid。
	resp, err := http.Get(gw.URL + "/api/v1/providers")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	sid := resp.Header.Get("X-Session-Id")
	if sid == "" {
		t.Fatal("missing session id")
	}

	req, _ := http.NewRequest(http.MethodPost, gw.URL+"/api/v1/auth/kugou/cookie",
		strings.NewReader(`{"cookie":"kw_token=abc; token=xyz; userid=1"}`))
	req.Header.Set("X-Session-Id", sid)
	req.Header.Set("Content-Type", "application/json")
	loginResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("cookie login: %v", err)
	}
	body, _ := io.ReadAll(loginResp.Body)
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("cookie login failed: %d %s", loginResp.StatusCode, body)
	}

	req2, _ := http.NewRequest(http.MethodGet, gw.URL+"/meting?server=kugou&type=url&id=1&br=320", nil)
	req2.Header.Set("X-Session-Id", sid)
	res, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("meting: %v", err)
	}
	defer res.Body.Close()
	var media struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(res.Body).Decode(&media); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(adapter.lastCookie, "kw_token=abc") {
		t.Fatalf("session cookie not forwarded to catalog: %q", adapter.lastCookie)
	}
}

// recordingAdapter 记录 domain.CatalogOptions.Cookie。
type recordingAdapter struct {
	caps       domain.CatalogCapabilities
	lastCookie string
}

func (r *recordingAdapter) Platform() domain.Platform         { return domain.Kugou }
func (r *recordingAdapter) Capabilities() domain.CatalogCapabilities { return r.caps }

func (r *recordingAdapter) Search(_ context.Context, _ string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	r.lastCookie = opt.Cookie
	return domain.CatalogResult{}, nil
}

func (r *recordingAdapter) Fetch(_ context.Context, _ domain.CatalogKind, _ string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	r.lastCookie = opt.Cookie
	return domain.CatalogResult{Media: &domain.CatalogMedia{URL: "https://x/a.mp3", BR: 320}}, nil
}
