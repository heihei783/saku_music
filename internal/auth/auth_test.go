package auth_test

import (
	"context"
	"testing"

	"github.com/heihei783/saku_music/internal/auth"
)

type fakeProvider struct {
	platform auth.Platform
	caps     auth.Capabilities
}

func (f *fakeProvider) Platform() auth.Platform         { return f.platform }
func (f *fakeProvider) Capabilities() auth.Capabilities { return f.caps }

func (f *fakeProvider) BeginQR(context.Context) (*auth.Challenge, error) {
	if !f.caps.QR {
		return nil, auth.NewError("unsupported", f.platform, "%s 不支持扫码", f.platform)
	}
	return &auth.Challenge{Provider: f.platform, Key: "k", URL: "https://qr", ExpiresIn: 300}, nil
}

func (f *fakeProvider) PollQR(context.Context, string) (*auth.Result, error) {
	return &auth.Result{Platform: f.platform, Status: auth.StatusSuccess, Cookie: "token=1", Profile: &auth.Profile{
		Platform: f.platform, UserID: "42", Nickname: "tester",
	}}, nil
}

func (f *fakeProvider) Profile(context.Context, string) (*auth.Profile, error) {
	return &auth.Profile{Platform: f.platform, UserID: "42", Nickname: "tester"}, nil
}

func TestServiceRoutesPlatforms(t *testing.T) {
	svc := auth.NewService(
		&fakeProvider{platform: auth.Netease, caps: auth.Capabilities{QR: true, Cookie: true}},
		&fakeProvider{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}},
	)
	platforms := svc.Platforms()
	if len(platforms) != 2 || platforms[0] != auth.Kugou || platforms[1] != auth.Netease {
		t.Fatalf("unexpected platforms: %v", platforms)
	}

	if _, err := svc.BeginQR(context.Background(), auth.Netease); err != nil {
		t.Fatalf("netease qr: %v", err)
	}
	// 声明了 Cookie-only 的平台，服务层直接拒绝扫码。
	if _, err := svc.BeginQR(context.Background(), auth.Kugou); err == nil {
		t.Fatal("kugou qr should be rejected")
	}
	if _, err := svc.Get("qq"); err == nil {
		t.Fatal("unknown platform should error")
	}

	result, err := svc.PollQR(context.Background(), auth.Netease, "k")
	if err != nil || result.Status != auth.StatusSuccess || result.Cookie != "token=1" {
		t.Fatalf("poll: %v %+v", err, result)
	}
	if _, err := svc.Profile(context.Background(), auth.Netease, ""); err == nil {
		t.Fatal("empty cookie should be rejected")
	}
}

func TestCapabilities(t *testing.T) {
	svc := auth.NewService(&fakeProvider{platform: auth.Kugou, caps: auth.Capabilities{Cookie: true}})
	caps, err := svc.Capabilities(auth.Kugou)
	if err != nil || caps.QR || !caps.Cookie {
		t.Fatalf("unexpected capabilities: %+v err=%v", caps, err)
	}
}
