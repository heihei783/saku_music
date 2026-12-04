package transport

import (
	"github.com/heihei783/saku_music/internal/transport/handler"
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

// stubAdapter 是只实现接口的假平台，用来验证 handler 与协议层。
type stubAdapter struct {
	risk bool
	kind domain.CatalogCapabilities
	last domain.CatalogOptions
}

func newStub(platform domain.Platform) stubAdapter {
	return stubAdapter{kind: domain.CatalogCapabilities{
		domain.CatalogSearch: true, domain.CatalogSong: true, domain.CatalogURL: true,
		domain.CatalogLyric: true, domain.CatalogPic: true,
	}}
}

func (stubAdapter) Platform() domain.Platform { return domain.Netease }

func (s stubAdapter) Capabilities() domain.CatalogCapabilities { return s.kind }

func (s stubAdapter) item() domain.CatalogItem {
	return domain.CatalogItem{
		ID: "35847388", Name: "Hello", Artists: []string{"Adele"}, Album: "25",
		PicID: "1099", URLID: "35847388", LyricID: "35847388", Source: domain.Netease,
	}
}

func (s stubAdapter) rawBody() []byte {
	return []byte(`{"code":200,"result":{"songs":[]}}`)
}

func (s stubAdapter) Search(_ context.Context, _ string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	s.last = opt
	if s.risk {
		e := domain.NewCatalogError(domain.CatalogRisk, domain.Netease, "网易云要求完成人机验证")
		e.Link = "https://st.music.163.com/encrypt-pages"
		return domain.CatalogResult{Raw: []byte(`{"code":-462}`)}, e
	}
	return domain.CatalogResult{Raw: s.rawBody(), Items: []domain.CatalogItem{s.item()}}, nil
}

func (s stubAdapter) Fetch(_ context.Context, kind domain.CatalogKind, _ string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	s.last = opt
	if !s.kind[kind] {
		return domain.CatalogResult{}, domain.UnsupportedCatalog(domain.Netease, kind)
	}
	switch kind {
	case domain.CatalogURL:
		return domain.CatalogResult{Raw: s.rawBody(), Media: &domain.CatalogMedia{URL: "https://domain.example/a.mp3", Size: 1024, BR: 320}}, nil
	case domain.CatalogLyric:
		return domain.CatalogResult{Raw: s.rawBody(), Lyrics: &domain.CatalogLyrics{Lyric: "[00:00]hi"}}, nil
	case domain.CatalogPic:
		return domain.CatalogResult{Raw: s.rawBody(), Picture: &domain.CatalogPicture{URL: "https://p1.music.126.net/a.jpg"}}, nil
	default:
		return domain.CatalogResult{Raw: s.rawBody(), Items: []domain.CatalogItem{s.item()}}, nil
	}
}

func newMetingGateway(t *testing.T, adapter domain.CatalogAdapter) *httptest.Server {
	t.Helper()
	log := testLogger()
	store, err := session.NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, log)
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", SessionTTL: time.Hour, MaxRawBody: 1 << 20}
	svc := service.NewCatalogService(adapter).WithLogger(log)
	server := newTestServer(cfg, domain.NewRegistry(), store, nil, svc, service.NewAuthService(), log)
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
	gw := newMetingGateway(t, newStub(domain.Netease))

	var tracks []handler.MetingTrack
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
	gw := newMetingGateway(t, newStub(domain.Netease))

	var media handler.MetingMediaURL
	if code := getJSON(t, gw, "/meting?server=netease&type=url&id=1&br=320", &media); code != http.StatusOK {
		t.Fatalf("url: %d", code)
	}
	if media.URL == "" || media.BR != 320 || media.Size != 1024 {
		t.Fatalf("unexpected media: %+v", media)
	}

	var lyric handler.MetingLyric
	if code := getJSON(t, gw, "/meting?server=netease&type=lyric&id=1", &lyric); code != http.StatusOK {
		t.Fatalf("lyric: %d", code)
	}
	if lyric.Lyric != "[00:00]hi" {
		t.Fatalf("unexpected lyric: %+v", lyric)
	}

	var pic handler.MetingPic
	if code := getJSON(t, gw, "/meting?server=netease&type=pic&id=1&size=240", &pic); code != http.StatusOK {
		t.Fatalf("pic: %d", code)
	}
	if !strings.Contains(pic.URL, "music.126.net") {
		t.Fatalf("unexpected pic: %+v", pic)
	}
}

func TestMetingFormatFalseReturnsRaw(t *testing.T) {
	gw := newMetingGateway(t, newStub(domain.Netease))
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
	gw := newMetingGateway(t, stubAdapter{risk: true, kind: domain.CatalogCapabilities{domain.CatalogSearch: true}})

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
	gw := newMetingGateway(t, newStub(domain.Netease))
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
	gw := newMetingGateway(t, newStub(domain.Netease))
	var tracks []handler.MetingTrack
	if code := getJSON(t, gw, "/api.php?server=netease&type=search&id=Hello", &tracks); code != http.StatusOK {
		t.Fatalf("api.php alias failed: %d", code)
	}
	if len(tracks) != 1 {
		t.Fatalf("unexpected tracks via alias: %+v", tracks)
	}
}
