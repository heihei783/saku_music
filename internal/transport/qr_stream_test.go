package transport

import (
	"github.com/heihei783/saku_music/internal/domain"
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sequenceAuth 按固定顺序返回二维码状态，用来验证 SSE 的事件序列。
type sequenceAuth struct {
	platform domain.Platform
	caps     domain.AuthCapabilities
	steps    []domain.AuthStatus
	idx      int32
}

func (s *sequenceAuth) Platform() domain.Platform { return s.platform }

func (s *sequenceAuth) Capabilities() domain.AuthCapabilities { return s.caps }

func (s *sequenceAuth) BeginQR(context.Context) (*domain.AuthChallenge, error) {
	return &domain.AuthChallenge{Provider: s.platform, Key: "KEY", URL: "https://example.com/qr", ExpiresIn: 60}, nil
}

func (s *sequenceAuth) PollQR(context.Context, string) (*domain.AuthResult, error) {
	i := int(atomic.AddInt32(&s.idx, 1)) - 1
	if i >= len(s.steps) {
		i = len(s.steps) - 1
	}
	status := s.steps[i]
	out := &domain.AuthResult{Platform: s.platform, Status: status}
	switch status {
	case domain.AuthWaiting:
		out.Message = "等待扫码"
	case domain.AuthScanned:
		out.Message = "已扫码，请在手机上确认"
	case domain.AuthSuccess:
		out.Message = "登录成功"
		out.Cookie = "MUSIC_U=test-cookie"
	}
	return out, nil
}

func (s *sequenceAuth) Profile(context.Context, string) (*domain.AuthProfile, error) {
	return &domain.AuthProfile{Platform: s.platform, UserID: "42", Nickname: "扫码用户"}, nil
}

// TestQRStreamPushesEveryStatusChange 回归：扫码 → 待确认 → 成功，
// 三个状态都必须作为独立 SSE 事件推给前端（前端据此显示"请确认"）。
func TestQRStreamPushesEveryStatusChange(t *testing.T) {
	provider := &sequenceAuth{
		platform: domain.Netease,
		caps:     domain.AuthCapabilities{QR: true, Cookie: true},
		steps:    []domain.AuthStatus{domain.AuthWaiting, domain.AuthScanned, domain.AuthSuccess},
	}
	gw, store := newAuthGateway(t, provider)

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		gw.URL+"/api/v1/auth/netease/qr/stream?key=KEY", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status: %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("unexpected content type: %s", ct)
	}

	// 逐行读事件，收集 event 名称。
	scanner := bufio.NewScanner(resp.Body)
	events := make([]string, 0, 8)
	deadline := time.Now().Add(10 * time.Second)
	for scanner.Scan() && time.Now().Before(deadline) {
		line := strings.TrimSpace(scanner.Text())
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			events = append(events, name)
			if name == "login" {
				break
			}
		}
	}

	joined := strings.Join(events, ",")
	for _, want := range []string{"open", "status", "login"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q event in %v", want, events)
		}
	}
	// waiting 与 scanned 必须各推一次（不是只在最后推一次）。
	if strings.Count(joined, "status") < 2 {
		t.Fatalf("expected at least 2 status events (waiting, scanned), got %v", events)
	}

	// login 之后会话里必须已有该平台的 cookie。
	sid := ""
	for _, c := range resp.Cookies() {
		if c.Name == "saku_sid" {
			sid = c.Value
		}
	}
	if sid == "" {
		// 没下发新 cookie 说明请求复用了已有会话（httptest client 无 jar 时不会发生）。
		t.Fatalf("missing session cookie")
	}
	sess, ok := store.Get(sid)
	if !ok {
		t.Fatalf("session %s not found", sid)
	}
	if sess.Cookie("netease") != "MUSIC_U=test-cookie" {
		t.Fatalf("login cookie not persisted: %+v", sess.Cookies)
	}
}

// TestQRStreamRejectsNonQRProvider 无扫码能力的平台不该进长连接。
func TestQRStreamRejectsNonQRProvider(t *testing.T) {
	gw, _ := newAuthGateway(t, stubAuth{platform: domain.Kugou, caps: domain.AuthCapabilities{Cookie: true}})

	resp, err := http.Get(gw.URL + "/api/v1/auth/kugou/qr/stream?key=x")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d", resp.StatusCode)
	}
}

var _ = httptest.NewServer
