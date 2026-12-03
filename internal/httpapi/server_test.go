package httpapi_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/auth"
	authnetease "github.com/heihei783/saku_music/internal/auth/netease"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/config"
	"github.com/heihei783/saku_music/internal/httpapi"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/music/netease"
	"github.com/heihei783/saku_music/internal/session"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeAPI is a miniature api-enhanced: just the endpoints the gateway calls.
type fakeAPI struct {
	server     *httptest.Server
	pollHits   atomic.Int32
	lastCookie atomic.Value
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>api-enhanced</html>"))
	})
	mux.HandleFunc("/login/qr/key", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":200,"data":{"code":200,"unikey":"KEY-1"}}`)
	})
	mux.HandleFunc("/login/qr/create", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"code":200,"data":{"qrurl":"https://music.163.com/login?codekey=KEY-1","qrimg":"data:image/png;base64,AAA"}}`)
	})
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		if f.pollHits.Add(1) == 1 {
			writeJSON(w, `{"code":801,"message":"等待扫码"}`)
			return
		}
		w.Header().Add("Set-Cookie", "MUSIC_U=session-cookie; Path=/")
		writeJSON(w, `{"code":803,"message":"授权登陆成功","cookie":"MUSIC_U=session-cookie"}`)
	})
	mux.HandleFunc("/login/status", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=session-cookie") {
			writeJSON(w, `{"code":301,"msg":"需要登录"}`)
			return
		}
		writeJSON(w, `{"data":{"code":200,"account":{"id":7},"profile":{"userId":7,"nickname":"saku-user","avatarUrl":"https://img.example/a.png","vipType":11}}}`)
	})
	mux.HandleFunc("/cloudsearch", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("keywords") == "" {
			http.Error(w, "missing keywords", http.StatusBadRequest)
			return
		}
		writeJSON(w, `{"code":200,"result":{"songs":[
			{"id":186016,"name":"晴天","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":32,"name":"叶惠美","picUrl":"https://img.example/al.jpg"},"dt":269000,"fee":1},
			{"id":347230,"name":"七里香","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":34,"name":"七里香","picUrl":"https://img.example/q.jpg"},"dt":299000,"fee":0}
		],"songCount":2,"hasMore":false}}`)
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("keywords") == "" {
			http.Error(w, "missing keywords", http.StatusBadRequest)
			return
		}
		writeJSON(w, `{"code":200,"result":{"songs":[
			{"id":186016,"name":"晴天","artists":[{"id":6452,"name":"周杰伦"}],"album":{"id":32,"name":"叶惠美","picUrl":"https://img.example/al.jpg"},"duration":269000,"fee":1}
		],"songCount":1}}`)
	})
	mux.HandleFunc("/song/url/v1", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		writeJSON(w, `{"code":200,"data":[{"id":186016,"url":"https://music.example/186016.mp3","level":"exhigh"}]}`)
	})
	// ---- 个人音乐库 ----
	mux.HandleFunc("/likelist", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		writeJSON(w, `{"code":200,"ids":[347230,186016]}`)
	})
	mux.HandleFunc("/song/detail", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Query().Get("ids"), ",")
		items := make([]string, 0, len(parts))
		for _, part := range parts {
			id, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			items = append(items, fmt.Sprintf(
				`{"id":%d,"name":"歌-%d","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":32,"name":"叶惠美","picUrl":"https://img.example/c.jpg"},"dt":200000,"fee":0}`,
				id, id))
		}
		writeJSON(w, `{"code":200,"songs":[`+strings.Join(items, ",")+`]}`)
	})
	mux.HandleFunc("/user/playlist", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		writeJSON(w, `{"code":200,"more":false,"playlist":[
			{"id":501,"name":"我喜欢的音乐","coverImgUrl":"https://img.example/liked.jpg","trackCount":2,"specialType":5,"subscribed":false,"creator":{"nickname":"saku-user"}},
			{"id":777,"name":"收藏的摇滚","coverImgUrl":"https://img.example/rock.jpg","trackCount":2,"specialType":0,"subscribed":true,"creator":{"nickname":"someone"}}
		]}`)
	})
	mux.HandleFunc("/playlist/detail", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "777" {
			writeJSON(w, `{"code":404,"msg":"歌单不存在","playlist":null}`)
			return
		}
		writeJSON(w, `{"code":200,"playlist":{"id":777,"name":"收藏的摇滚","coverImgUrl":"https://img.example/rock.jpg","trackCount":2,"specialType":0,"creator":{"nickname":"someone"},"tracks":[
			{"id":1,"name":"摇滚一号","ar":[{"id":9,"name":"乐队A"}],"al":{"id":3,"name":"专辑A","picUrl":"https://img.example/a.jpg"},"dt":180000,"fee":0},
			{"id":2,"name":"摇滚二号","ar":[{"id":9,"name":"乐队A"}],"al":{"id":3,"name":"专辑A","picUrl":"https://img.example/a.jpg"},"dt":190000,"fee":1}
		]}}`)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

type harness struct {
	gateway *httptest.Server
	client  *http.Client
	api     *fakeAPI
	store   *session.Store
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	api := newFakeAPI(t)
	log := testLogger()

	store, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, log)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	provider, err := netease.New(api.server.URL, 5*time.Second, "", log)
	if err != nil {
		t.Fatalf("netease provider: %v", err)
	}
	registry := music.NewRegistry()
	registry.Add(provider)

	cfg := config.Config{Addr: "127.0.0.1:0", SessionTTL: time.Hour, MaxRawBody: 1 << 20}
	authService := auth.NewService(authnetease.New(api.server.URL, 0))
	handler := httpapi.New(cfg, registry, store, nil, catalog.NewService(), authService, log).Handler()
	gw := httptest.NewServer(handler)
	t.Cleanup(gw.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &harness{gateway: gw, api: api, store: store, client: &http.Client{Jar: jar, Timeout: 5 * time.Second}}
}

func (h *harness) do(t *testing.T, method, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, h.gateway.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, body
}

func TestHealthEndpoint(t *testing.T) {
	h := newHarness(t)
	status, body := h.do(t, http.MethodGet, "/healthz")
	if status != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", status, body)
	}
	var payload struct {
		Status    string `json:"status"`
		Providers []struct {
			ID      string `json:"id"`
			Healthy bool   `json:"healthy"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Status != "ok" || len(payload.Providers) != 1 || payload.Providers[0].ID != "netease" || !payload.Providers[0].Healthy {
		t.Fatalf("unexpected health payload: %s", body)
	}
}

func TestQRLoginThenStatusThenSearch(t *testing.T) {
	h := newHarness(t)

	// 1. 会话建立：任何一次 API 调用都会下发 saku_sid。
	status, body := h.do(t, http.MethodGet, "/api/v1/auth/netease/status")
	if status != http.StatusOK {
		t.Fatalf("status: %d %s", status, body)
	}
	var statusPayload struct {
		LoggedIn bool `json:"loggedIn"`
	}
	_ = json.Unmarshal(body, &statusPayload)
	if statusPayload.LoggedIn {
		t.Fatalf("fresh session should not be logged in: %s", body)
	}

	// 2. 生成二维码
	status, body = h.do(t, http.MethodPost, "/api/v1/auth/netease/qr")
	if status != http.StatusOK {
		t.Fatalf("qr: %d %s", status, body)
	}
	var qr struct {
		Key     string `json:"key"`
		QRImage string `json:"qrImage"`
	}
	if err := json.Unmarshal(body, &qr); err != nil {
		t.Fatalf("decode qr: %v", err)
	}
	if qr.Key != "KEY-1" || !strings.HasPrefix(qr.QRImage, "data:image/png;base64,") {
		t.Fatalf("unexpected qr payload: %s", body)
	}

	// 3. 轮询：等待 → 成功
	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/qr/check?key=KEY-1")
	if status != http.StatusOK {
		t.Fatalf("poll: %d %s", status, body)
	}
	var poll struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(body, &poll)
	if poll.Status != music.LoginWaiting {
		t.Fatalf("expected waiting, got %s", body)
	}

	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/qr/check?key=KEY-1")
	if status != http.StatusOK {
		t.Fatalf("poll: %d %s", status, body)
	}
	if err := json.Unmarshal(body, &poll); err != nil {
		t.Fatalf("decode poll: %v", err)
	}
	if poll.Status != music.LoginSuccess {
		t.Fatalf("expected success, got %s", body)
	}

	// 4. 登录态被写进会话，后续调用带上 MUSIC_U
	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/status")
	if status != http.StatusOK {
		t.Fatalf("status: %d %s", status, body)
	}
	var statusOK struct {
		LoggedIn bool `json:"loggedIn"`
		Account  struct {
			Nickname string `json:"nickname"`
			UserID   string `json:"userId"`
			VIPLabel string `json:"vipLabel"`
		} `json:"account"`
	}
	if err := json.Unmarshal(body, &statusOK); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !statusOK.LoggedIn || statusOK.Account.Nickname != "saku-user" || statusOK.Account.UserID != "7" {
		t.Fatalf("expected logged-in account, got %s", body)
	}

	// 5. 搜索
	status, body = h.do(t, http.MethodGet, "/api/v1/search?q=%E6%99%B4%E5%A4%A9&type=song&limit=10")
	if status != http.StatusOK {
		t.Fatalf("search: %d %s", status, body)
	}
	var result music.SearchResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	if result.Provider != "netease" || result.Total != 2 || len(result.Tracks) != 2 {
		t.Fatalf("unexpected search result: %s", body)
	}
	if result.Tracks[0].Title != "晴天" || result.Tracks[0].Artists[0].Name != "周杰伦" {
		t.Fatalf("unexpected track: %+v", result.Tracks[0])
	}

	// 6. 原始路由转发（带登录 cookie）
	status, body = h.do(t, http.MethodGet, "/api/netease/song/url/v1?id=186016&level=exhigh")
	if status != http.StatusOK {
		t.Fatalf("raw: %d %s", status, body)
	}
	if !strings.Contains(string(body), "https://music.example/186016.mp3") {
		t.Fatalf("unexpected raw body: %s", body)
	}
	if cookie, _ := h.api.lastCookie.Load().(string); !strings.Contains(cookie, "MUSIC_U=session-cookie") {
		t.Fatalf("raw call should carry the session cookie, got %q", cookie)
	}

	// 7. 退出登录后会话清空
	status, body = h.do(t, http.MethodPost, "/api/v1/auth/netease/logout")
	if status != http.StatusOK {
		t.Fatalf("logout: %d %s", status, body)
	}
	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/status")
	if status != http.StatusOK {
		t.Fatalf("status after logout: %d %s", status, body)
	}
	_ = json.Unmarshal(body, &statusOK)
	if statusOK.LoggedIn {
		t.Fatalf("expected logged out, got %s", body)
	}
}

func TestRawRoutesCatalog(t *testing.T) {
	h := newHarness(t)
	status, body := h.do(t, http.MethodGet, "/api/netease/_routes")
	if status != http.StatusOK {
		t.Fatalf("routes: %d %s", status, body)
	}
	var payload struct {
		Provider string   `json:"provider"`
		Count    int      `json:"count"`
		Routes   []string `json:"routes"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode routes: %v", err)
	}
	if payload.Count < 400 || len(payload.Routes) != payload.Count {
		t.Fatalf("unexpected route catalog size: %d", payload.Count)
	}
}

func TestSearchValidation(t *testing.T) {
	h := newHarness(t)

	status, body := h.do(t, http.MethodGet, "/api/v1/search")
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing q, got %d: %s", status, body)
	}
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	if envelope.Error.Code != music.CodeBadRequest {
		t.Fatalf("unexpected error code: %s", body)
	}

	status, body = h.do(t, http.MethodGet, "/api/v1/search?q=x&type=nope")
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown kind, got %d: %s", status, body)
	}
}

func TestSessionCookieIssuedOnce(t *testing.T) {
	h := newHarness(t)
	// /healthz 不再建会话（探活不该制造垃圾会话），用 API 路径拿首个会话。
	resp, err := h.client.Get(h.gateway.URL + "/api/v1/providers")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	sid := resp.Header.Get(httpapi.SessionHeader)
	if len(sid) != 32 {
		t.Fatalf("expected a 32-char session id header, got %q", sid)
	}
	u, _ := url.Parse(h.gateway.URL)
	cookies := h.client.Jar.Cookies(u)
	found := false
	for _, c := range cookies {
		if c.Name == httpapi.SessionCookieName && c.Value == sid {
			found = true
		}
	}
	if !found {
		t.Fatalf("session cookie %q not issued", httpapi.SessionCookieName)
	}
}
