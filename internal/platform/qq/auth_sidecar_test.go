package qq

import "github.com/heihei783/saku_music/internal/domain"

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeSidecar 起一个只回答固定 body 的假 sidecar，provider 直接指向它。
func fakeSidecar(t *testing.T, handler http.HandlerFunc) *Provider {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewAuth(srv.URL, 3*time.Second)
}

// 回归：qq-music-api 的 /login/qr/check 在 803 时把 cookie 放在**顶层**，
// 不是 data.cookie。之前只读 data.cookie，扫码成功后一直被当成"没拿到 cookie"。
func TestSidecarPollReadsTopLevelCookie(t *testing.T) {
	p := fakeSidecar(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login/qr/check" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":803,"message":"Authorization login successful","cookie":"qqmusic_session=tok-123"}`))
	})

	res, err := p.PollQR(context.Background(), "unikey")
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if res.Cookie != "qqmusic_session=tok-123" {
		t.Fatalf("cookie = %q, want qqmusic_session=tok-123", res.Cookie)
	}
	if res.Status != domain.AuthSuccess {
		t.Fatalf("status = %q, want success", res.Status)
	}
}

// 兼容 data.cookie 的老写法。
func TestSidecarPollReadsNestedCookie(t *testing.T) {
	p := fakeSidecar(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":803,"data":{"cookie":"qqmusic_session=old"}}`))
	})
	res, err := p.PollQR(context.Background(), "k")
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if res.Cookie != "qqmusic_session=old" {
		t.Fatalf("cookie = %q", res.Cookie)
	}
}

func TestSidecarPollExpired(t *testing.T) {
	p := fakeSidecar(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":800,"message":"QR code expired"}`))
	})
	res, err := p.PollQR(context.Background(), "k")
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if res.Status != domain.AuthExpired {
		t.Fatalf("status = %q, want expired", res.Status)
	}
}

// 回归：/login/status 是 {code:200, data:{profile:{…}}}，之前按扁平字段解析，
// 昵称和 musicid 都读成空串，于是把已登录判成"登录态无效"。
func TestSidecarProfileNested(t *testing.T) {
	p := fakeSidecar(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login/status" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"profile":{"musicid":12345,"str_musicid":"12345","nickname":"阿Q","avatarUrl":"http://img","vipLevel":"super"}}}`))
	})

	profile, err := p.Profile(context.Background(), "qqmusic_session=tok")
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if profile.Nickname != "阿Q" {
		t.Fatalf("nickname = %q", profile.Nickname)
	}
	if profile.UserID != "12345" {
		t.Fatalf("userID = %q", profile.UserID)
	}
	if !profile.VIP || profile.VIPLabel != "超级会员" {
		t.Fatalf("vip = %v / %q", profile.VIP, profile.VIPLabel)
	}
}

// 空 data（sidecar 认为没登录）必须明确报 unauthorized，方便 /status 判成未登录。
func TestSidecarProfileEmptyIsUnauthorized(t *testing.T) {
	p := fakeSidecar(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"data":{}}`))
	})
	if _, err := p.Profile(context.Background(), "qqmusic_session=tok"); err == nil {
		t.Fatal("want unauthorized error")
	}
}
