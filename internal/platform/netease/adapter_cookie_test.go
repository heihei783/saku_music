package netease

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heihei783/saku_music/internal/domain"
)

// decryptParams 解开 eapi 的 params，拿到真实的 body（用来断言请求内容）。
func decryptParams(t *testing.T, upperHex string) string {
	t.Helper()
	raw, err := hex.DecodeString(strings.ToLower(upperHex))
	if err != nil {
		t.Fatalf("decode hex: %v", err)
	}
	block, err := aes.NewCipher([]byte(eapiKey))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	out := make([]byte, len(raw))
	for i := 0; i < len(raw); i += block.BlockSize() {
		block.Decrypt(out[i:i+block.BlockSize()], raw[i:i+block.BlockSize()])
	}
	// PKCS7 unpad
	pad := int(out[len(out)-1])
	if pad <= 0 || pad > len(out) {
		return string(out)
	}
	return string(out[:len(out)-pad])
}

// TestMediaURLCarriesSessionCookie 回归：播放地址必须带会话 cookie，
// 否则登录用户也会被当成匿名用户（"需要登录后才能播放"）。
func TestMediaURLCarriesSessionCookie(t *testing.T) {
	var gotCookie, gotBody string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		_ = r.ParseForm()
		gotBody = decryptParams(t, r.PostForm.Get("params"))
		_, _ = w.Write([]byte(`{"code":200,"data":[{"url":"https://domain.example/a.mp3","size":1024,"br":320000}]}`))
	}))
	defer gw.Close()

	adapter := NewAdapter(gw.Client(), "")
	adapter.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(gw.URL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	})}

	result, err := adapter.Fetch(context.Background(), domain.CatalogURL, "347230", domain.CatalogOptions{
		BR: 320, Cookie: "MUSIC_U=session-value",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if result.Media == nil || result.Media.URL != "https://domain.example/a.mp3" {
		t.Fatalf("unexpected media: %+v", result.Media)
	}
	if !strings.Contains(gotCookie, "MUSIC_U=session-value") {
		t.Fatalf("session cookie missing from upstream request: %q", gotCookie)
	}
	if !strings.Contains(gotBody, "/api/song/enhance/player/url") {
		t.Fatalf("unexpected signed body: %q", gotBody)
	}
}

// TestAnonymousRequestHasNoSessionCookie 未登录时不要凭空塞 cookie。
func TestAnonymousRequestHasNoSessionCookie(t *testing.T) {
	var gotCookie string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer gw.Close()

	adapter := NewAdapter(gw.Client(), "")
	adapter.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(gw.URL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	})}

	if _, err := adapter.Fetch(context.Background(), domain.CatalogURL, "1", domain.CatalogOptions{BR: 128}); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if strings.Contains(gotCookie, "MUSIC_U") {
		t.Fatalf("anonymous request must not carry MUSIC_U: %q", gotCookie)
	}
	if !strings.Contains(gotCookie, "osver=android") {
		t.Fatalf("device cookie should still be present: %q", gotCookie)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestCleanCookieStringPreservesVIPToken 回归：扫码/短信返回的原始 Set-Cookie 串带
// Max-Age/Expires/Path 和 `;;` 分隔符，必须清洗成标准 `k=v; k2=v2`，否则 sidecar
// 的 `split(/;\s+/)` 会吞掉 `MUSIC_U`，导致 VIP 账号也只能试听 30 秒。
func TestCleanCookieStringPreservesVIPToken(t *testing.T) {
	raw := "MUSIC_R_T=123; Max-Age=2147483647; Path=/neapi/feedback;;__csrf=abc; Expires=Fri, 18 Dec 2026 04:16:33 GMT; Path=/;;MUSIC_U=vip-token-value; Max-Age=15552000; Path=/; HttpOnly"
	got := CleanCookieString(raw)
	want := "MUSIC_R_T=123; __csrf=abc; MUSIC_U=vip-token-value"
	if got != want {
		t.Fatalf("CleanCookieString() = %q, want %q", got, want)
	}
}

var _ = md5.Sum
