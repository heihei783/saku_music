package httpapi_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// loginQR drives the QR login flow to the success state on the given harness.
func loginQR(t *testing.T, h *harness) {
	t.Helper()
	status, body := h.do(t, http.MethodPost, "/api/v1/auth/netease/qr")
	if status != http.StatusOK {
		t.Fatalf("qr: %d %s", status, body)
	}
	var qr struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(body, &qr)

	// 第一次 waiting，第二次 success（假上游的行为）
	h.do(t, http.MethodGet, "/api/v1/auth/netease/qr/check?key="+qr.Key)
	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/qr/check?key="+qr.Key)
	if status != http.StatusOK {
		t.Fatalf("qr check: %d %s", status, body)
	}
	var poll struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(body, &poll)
	if poll.Status != "success" {
		t.Fatalf("login did not succeed: %s", body)
	}
}

func TestLibraryEndpointsRequireLogin(t *testing.T) {
	h := newHarness(t)

	for _, path := range []string{"/api/v1/me/liked", "/api/v1/me/playlists"} {
		status, body := h.do(t, http.MethodGet, path)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s: expected 401, got %d: %s", path, status, body)
		}
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &envelope)
		if envelope.Error.Code != "unauthorized" {
			t.Fatalf("%s: unexpected code %q", path, envelope.Error.Code)
		}
	}
}

func TestLibraryEndpointsAfterLogin(t *testing.T) {
	h := newHarness(t)
	loginQR(t, h)

	// 我喜欢的音乐
	status, body := h.do(t, http.MethodGet, "/api/v1/me/liked?limit=10")
	if status != http.StatusOK {
		t.Fatalf("me/liked: %d %s", status, body)
	}
	var liked struct {
		Provider string `json:"provider"`
		Kind     string `json:"kind"`
		Total    int    `json:"total"`
		Tracks   []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(body, &liked); err != nil {
		t.Fatalf("decode liked: %v", err)
	}
	if liked.Kind != "liked" || liked.Total != 2 || len(liked.Tracks) != 2 {
		t.Fatalf("unexpected liked payload: %s", body)
	}
	if liked.Tracks[0].ID != "347230" || liked.Tracks[0].Title != "歌-347230" {
		t.Fatalf("unexpected liked track: %+v", liked.Tracks[0])
	}

	// 我的歌单
	status, body = h.do(t, http.MethodGet, "/api/v1/me/playlists")
	if status != http.StatusOK {
		t.Fatalf("me/playlists: %d %s", status, body)
	}
	var playlists struct {
		UserID    string `json:"userId"`
		Playlists []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			SpecialType int    `json:"specialType"`
			Subscribed  bool   `json:"subscribed"`
			CoverURL    string `json:"coverUrl"`
		} `json:"playlists"`
	}
	if err := json.Unmarshal(body, &playlists); err != nil {
		t.Fatalf("decode playlists: %v", err)
	}
	if playlists.UserID != "7" || len(playlists.Playlists) != 2 {
		t.Fatalf("unexpected playlists payload: %s", body)
	}
	if playlists.Playlists[0].SpecialType != 5 {
		t.Fatalf("我喜欢的音乐 should keep specialType=5: %+v", playlists.Playlists[0])
	}
	if !playlists.Playlists[1].Subscribed || playlists.Playlists[1].CoverURL == "" {
		t.Fatalf("subscribed playlist not normalised: %+v", playlists.Playlists[1])
	}

	// 歌单详情
	status, body = h.do(t, http.MethodGet, "/api/v1/playlists/777?limit=1")
	if status != http.StatusOK {
		t.Fatalf("playlists/777: %d %s", status, body)
	}
	var detail struct {
		Playlist struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"playlist"`
		Total   int  `json:"total"`
		HasMore bool `json:"hasMore"`
		Tracks  []struct {
			ID string `json:"id"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Playlist.ID != "777" || detail.Total != 2 || len(detail.Tracks) != 1 || !detail.HasMore {
		t.Fatalf("unexpected playlist detail: %s", body)
	}
}

// 扫码登录的实时监听：SSE 必须在登录成功后立刻推 login 事件。
func TestQRStreamPushesLogin(t *testing.T) {
	h := newHarness(t)

	status, body := h.do(t, http.MethodPost, "/api/v1/auth/netease/qr")
	if status != http.StatusOK {
		t.Fatalf("qr: %d %s", status, body)
	}
	var qr struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(body, &qr)

	// 用同一个 cookie jar，但关掉 client 超时（SSE 是长连接）。
	streamClient := &http.Client{Jar: h.client.Jar}
	req, err := http.NewRequest(http.MethodGet, h.gateway.URL+"/api/v1/auth/netease/qr/stream?key="+qr.Key, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := streamClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected SSE content type, got %q", ct)
	}

	type event struct{ name, data string }
	events := make(chan event, 16)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
		name := ""
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				events <- event{name: name, data: strings.TrimPrefix(line, "data: ")}
			}
		}
	}()

	deadline := time.After(15 * time.Second)
	var sawOpen, sawLogin bool
	var loginData string
	for !sawLogin {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("stream closed early (open=%v login=%v)", sawOpen, sawLogin)
			}
			switch ev.name {
			case "open":
				sawOpen = true
			case "login":
				sawLogin = true
				loginData = ev.data
			case "error":
				t.Logf("stream error event: %s", ev.data)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for login event (open=%v)", sawOpen)
		}
	}

	if !strings.HasPrefix(loginData, "{") {
		t.Fatalf("unexpected login payload: %s", loginData)
	}
	var payload struct {
		Account struct {
			Nickname string `json:"nickname"`
			UserID   string `json:"userId"`
		} `json:"account"`
	}
	if err := json.Unmarshal([]byte(loginData), &payload); err != nil {
		t.Fatalf("decode login payload: %v", err)
	}
	if payload.Account.Nickname != "saku-user" {
		t.Fatalf("login event missing account: %s", loginData)
	}

	// 登录态已经写进会话：随后的 status 应该直接是已登录。
	status, body = h.do(t, http.MethodGet, "/api/v1/auth/netease/status")
	if status != http.StatusOK {
		t.Fatalf("status: %d %s", status, body)
	}
	var st struct {
		LoggedIn bool `json:"loggedIn"`
	}
	_ = json.Unmarshal(body, &st)
	if !st.LoggedIn {
		t.Fatalf("session should be logged in after SSE login: %s", body)
	}
}

func TestImageProxyGuards(t *testing.T) {
	h := newHarness(t)

	cases := []struct {
		name string
		path string
	}{
		{"missing url", "/api/v1/image"},
		{"bad scheme", "/api/v1/image?url=ftp%3A%2F%2Fp1.music.126.net%2Fa.jpg"},
		{"foreign host", "/api/v1/image?url=http%3A%2F%2Fevil.example%2Fa.jpg"},
		{"literal ip", "/api/v1/image?url=http%3A%2F%2F127.0.0.1%2Fa.jpg"},
	}
	for _, tc := range cases {
		status, body := h.do(t, http.MethodGet, tc.path)
		if status != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, status, body)
		}
	}
}
