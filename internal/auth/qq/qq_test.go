package qq

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeMusicu 返回可控的 musicu 响应。
func fakeMusicu(t *testing.T, body string) *httptest.Server {
	t.Helper()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(gw.Close)
	return gw
}

func TestNormalizeUIN(t *testing.T) {
	cases := map[string]string{
		"o12345":   "12345",
		"O12345":   "12345",
		"012345":   "12345",
		"12345":    "12345",
		"":         "",
		"o0000001": "1",
	}
	for input, want := range cases {
		if got := normalizeUIN(input); got != want {
			t.Fatalf("normalizeUIN(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestProfileNormalisesUIN 回归 P0：ptlogin 的 uin 带 o 前缀，必须归一化后再请求。
func TestProfileNormalisesUIN(t *testing.T) {
	var gotQuery string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("data")
		_, _ = w.Write([]byte(`{"req_0":{"code":0,"data":{"creator":{"nick":"阿Q","headpic":"http://img","uin":12345}}}}`))
	}))
	defer gw.Close()

	provider := &Provider{client: gw.Client()}
	// 把 baseURL 指向假服务：Profile 里写死了域名，这里用 Transport 改写。
	provider.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(gw.URL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	})}

	profile, err := provider.Profile(context.Background(), "uin=o12345; qm_keyst=abc")
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if profile.Nickname != "阿Q" || profile.UserID != "12345" {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	if !strings.Contains(gotQuery, `"uin":"12345"`) {
		t.Fatalf("musicu payload should carry normalised uin: %s", gotQuery)
	}
}

// TestProfileRejectsEmptyCreator 回归 P0：musicu 没给 creator 时必须判未登录。
func TestProfileRejectsEmptyCreator(t *testing.T) {
	gw := fakeMusicu(t, `{"req_0":{"code":0,"data":{}}}`)
	provider := &Provider{client: gw.Client()}
	provider.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(gw.URL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	})}

	if _, err := provider.Profile(context.Background(), "uin=o1; qm_keyst=abc"); err == nil {
		t.Fatal("empty creator should be unauthorized")
	}
}

// TestProfileNonZeroCode 非 0 code 也要判未登录。
func TestProfileNonZeroCode(t *testing.T) {
	gw := fakeMusicu(t, `{"req_0":{"code":1000,"data":{"creator":{"nick":"x","uin":1}}}}`)
	provider := &Provider{client: gw.Client()}
	provider.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(gw.URL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	})}

	if _, err := provider.Profile(context.Background(), "uin=o1; qm_keyst=abc"); err == nil {
		t.Fatal("non-zero req_0.code should be unauthorized")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var _ = json.Marshal
