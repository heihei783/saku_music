package httpapi_test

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

	"github.com/heihei783/saku_music/internal/auth"
	"github.com/heihei783/saku_music/internal/catalog"
	"github.com/heihei783/saku_music/internal/config"
	"github.com/heihei783/saku_music/internal/httpapi"
	"github.com/heihei783/saku_music/internal/meting"
	"github.com/heihei783/saku_music/internal/music"
	"github.com/heihei783/saku_music/internal/session"
)

// stubAdapter 是只实现接口的假平台，用来验证 handler 与协议层。
type stubAdapter struct {
	risk bool
	kind catalog.Capabilities
	last catalog.Options
}

func newStub(platform catalog.Platform) stubAdapter {
	return stubAdapter{kind: catalog.Capabilities{
		catalog.KindSearch: true, catalog.KindSong: true, catalog.KindURL: true,
		catalog.KindLyric: true, catalog.KindPic: true,
	}}
}

func (stubAdapter) Platform() catalog.Platform { return catalog.Netease }

func (s stubAdapter) Capabilities() catalog.Capabilities { return s.kind }

func (s stubAdapter) item() catalog.Item {
	return catalog.Item{
		ID: "35847388", Name: "Hello", Artists: []string{"Adele"}, Album: "25",
		PicID: "1099", URLID: "35847388", LyricID: "35847388", Source: catalog.Netease,
	}
}

func (s stubAdapter) rawBody() []byte {
	return []byte(`{"code":200,"result":{"songs":[]}}`)
}

func (s stubAdapter) Search(_ context.Context, _ string, opt catalog.Options) (catalog.Result, error) {
	s.last = opt
	if s.risk {
		e := catalog.NewError(catalog.CodeRisk, catalog.Netease, "网易云要求完成人机验证")
		e.Link = "https://st.music.163.com/encrypt-pages"
		return catalog.Result{Raw: []byte(`{"code":-462}`)}, e
	}
	return catalog.Result{Raw: s.rawBody(), Items: []catalog.Item{s.item()}}, nil
}

func (s stubAdapter) Fetch(_ context.Context, kind catalog.Kind, _ string, opt catalog.Options) (catalog.Result, error) {
	s.last = opt
	if !s.kind[kind] {
		return catalog.Result{}, catalog.Unsupported(catalog.Netease, kind)
	}
	switch kind {
	case catalog.KindURL:
		return catalog.Result{Raw: s.rawBody(), Media: &catalog.Media{URL: "https://music.example/a.mp3", Size: 1024, BR: 320}}, nil
	case catalog.KindLyric:
		return catalog.Result{Raw: s.rawBody(), Lyrics: &catalog.Lyrics{Lyric: "[00:00]hi"}}, nil
	case catalog.KindPic:
		return catalog.Result{Raw: s.rawBody(), Picture: &catalog.Picture{URL: "https://p1.music.126.net/a.jpg"}}, nil
	default:
		return catalog.Result{Raw: s.rawBody(), Items: []catalog.Item{s.item()}}, nil
	}
}

func newMetingGateway(t *testing.T, adapter catalog.Adapter) *httptest.Server {
	t.Helper()
	log := testLogger()
	store, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, log)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", SessionTTL: time.Hour, MaxRawBody: 1 << 20}
	svc := catalog.NewService(adapter).WithLogger(log)
	server := httpapi.New(cfg, music.NewRegistry(), store, nil, svc, auth.NewService(), log)
	gw := httptest.NewServer(server.Handler())
	t.Cleanup(gw.Close)
	return gw
}

func getJSON(t *testing.T, gw *httptest.Server, path string, target any) int {
	t.Helper()
	resp, err := http.Get(gw.URL + path)
	if err != nil {
		t.Fatalf("get %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if target != nil && resp.StatusCode < 400 {
		if err := json.Unmarshal(body, target); err != nil {
			t.Fatalf("decode %s: %v (body=%s)", path, err, body)
		}
	}
	return resp.StatusCode
}

func TestMetingSearchReturnsTracks(t *testing.T) {
	gw := newMetingGateway(t, newStub(catalog.Netease))

	var tracks []meting.Track
	if code := getJSON(t, gw, "/meting?server=netease&type=search&id=Hello&limit=5", &tracks); code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if len(tracks) != 1 || tracks[0].Name != "Hello" || tracks[0].Source != "netease" {
		t.Fatalf("unexpected tracks: %+v", tracks)
	}
	if tracks[0].URLID != tracks[0].ID || tracks[0].LyricID != tracks[0].ID {
		t.Fatalf("url_id/lyric_id should mirror id: %+v", tracks[0])
	}
}

func TestMetingURLAndLyricAndPicShapes(t *testing.T) {
	gw := newMetingGateway(t, newStub(catalog.Netease))

	var media meting.MediaURL
	if code := getJSON(t, gw, "/meting?server=netease&type=url&id=1&br=320", &media); code != http.StatusOK {
		t.Fatalf("url: %d", code)
	}
	if media.URL == "" || media.BR != 320 || media.Size != 1024 {
		t.Fatalf("unexpected media: %+v", media)
	}

	var lyric meting.Lyric
	if code := getJSON(t, gw, "/meting?server=netease&type=lyric&id=1", &lyric); code != http.StatusOK {
		t.Fatalf("lyric: %d", code)
	}
	if lyric.Lyric != "[00:00]hi" {
		t.Fatalf("unexpected lyric: %+v", lyric)
	}

	var pic meting.Pic
	if code := getJSON(t, gw, "/meting?server=netease&type=pic&id=1&size=240", &pic); code != http.StatusOK {
		t.Fatalf("pic: %d", code)
	}
	if !strings.Contains(pic.URL, "music.126.net") {
		t.Fatalf("unexpected pic: %+v", pic)
	}
}

func TestMetingFormatFalseReturnsRaw(t *testing.T) {
	gw := newMetingGateway(t, newStub(catalog.Netease))
	resp, err := http.Get(gw.URL + "/meting?server=netease&type=search&id=x&format=false")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"code":200`) {
		t.Fatalf("expected raw upstream body, got %s", body)
	}
}

func TestMetingRiskControlSurfaces429(t *testing.T) {
	gw := newMetingGateway(t, stubAdapter{risk: true, kind: catalog.Capabilities{catalog.KindSearch: true}})

	resp, err := http.Get(gw.URL + "/meting?server=netease&type=search&id=x")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "risk_control") || !strings.Contains(string(body), "encrypt-pages") {
		t.Fatalf("unexpected risk body: %s", body)
	}
}

func TestMetingValidation(t *testing.T) {
	gw := newMetingGateway(t, newStub(catalog.Netease))
	for _, path := range []string{
		"/meting?server=spotify&type=song&id=1",
		"/meting?server=netease&type=nope&id=1",
		"/meting?server=netease&type=song",
	} {
		if code := getJSON(t, gw, path, nil); code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", path, code)
		}
	}
}

func TestMetingAliasAPIPhp(t *testing.T) {
	gw := newMetingGateway(t, newStub(catalog.Netease))
	var tracks []meting.Track
	if code := getJSON(t, gw, "/api.php?server=netease&type=search&id=Hello", &tracks); code != http.StatusOK {
		t.Fatalf("api.php alias failed: %d", code)
	}
	if len(tracks) != 1 {
		t.Fatalf("unexpected tracks via alias: %+v", tracks)
	}
}
