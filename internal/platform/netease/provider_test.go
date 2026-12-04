package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeUpstream emulates the api-enhanced endpoints the adapter touches.
type fakeUpstream struct {
	server   *httptest.Server
	pollHits atomic.Int32
	// disableCloudsearch makes /cloudsearch answer 404 so the /search fallback
	// path is exercised.
	disableCloudsearch bool
	// riskControl makes every search/QR call answer with 网易云风控 (-462).
	riskControl bool
	// lastCookie records the Cookie header of the most recent request.
	lastCookie atomic.Value
	// lastSearchQuery records the search query parameters.
	lastSearchQuery atomic.Value
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			// api-enhanced answers unknown routes with a JSON 404.
			w.WriteHeader(http.StatusNotFound)
			writeFakeJSON(w, `{"code":404,"data":null,"msg":"Not Found"}`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>api-enhanced</html>"))
	})
	mux.HandleFunc("/login/qr/key", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		if f.riskControl {
			// 风控时 login_qr_key 把网易云的错误体塞进 data 里。
			writeFakeJSON(w, `{"code":200,"data":{"code":-462,"message":"请完成验证操作","data":{"url":"https://st.domain.example/encrypt-pages?key=qr"}}}`)
			return
		}
		writeFakeJSON(w, `{"code":200,"data":{"code":200,"unikey":"UNIKEY123"}}`)
	})
	mux.HandleFunc("/login/qr/create", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("key"); got != "UNIKEY123" {
			http.Error(w, "unexpected key "+got, http.StatusBadRequest)
			return
		}
		writeFakeJSON(w, `{"code":200,"data":{"code":200,"qrurl":"https://music.163.com/login?codekey=UNIKEY123","qrimg":"data:image/png;base64,AAA"}}`)
	})
	mux.HandleFunc("/login/qr/check", func(w http.ResponseWriter, r *http.Request) {
		if f.pollHits.Add(1) == 1 {
			writeFakeJSON(w, `{"code":801,"message":"等待扫码"}`)
			return
		}
		w.Header().Add("Set-Cookie", "MUSIC_U=abc123; Path=/")
		writeFakeJSON(w, `{"code":803,"message":"授权登陆成功","cookie":"MUSIC_U=abc123"}`)
	})
	mux.HandleFunc("/login/status", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=abc123") {
			writeFakeJSON(w, `{"code":301,"msg":"需要登录"}`)
			return
		}
		writeFakeJSON(w, `{"data":{"code":200,"account":{"id":42},"profile":{"userId":42,"nickname":"tester","avatarUrl":"https://img.example/avatar.png","vipType":11,"signature":"hi"}}}`)
	})
	mux.HandleFunc("/cloudsearch", func(w http.ResponseWriter, r *http.Request) {
		f.lastSearchQuery.Store(map[string][]string(r.URL.Query()))
		if f.riskControl {
			w.WriteHeader(http.StatusBadRequest)
			writeFakeJSON(w, `{"code":-462,"data":{"url":"https://st.domain.example/encrypt-pages?key=search"},"message":"请完成验证操作"}`)
			return
		}
		if f.disableCloudsearch {
			w.WriteHeader(http.StatusNotFound)
			writeFakeJSON(w, `{"code":404,"data":null,"msg":"Not Found"}`)
			return
		}
		writeFakeJSON(w, `{
			"code":200,
			"result":{
				"songs":[
					{"id":186016,"name":"晴天","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":32,"name":"叶惠美","picUrl":"https://img.example/al.jpg"},"dt":269000,"fee":1,"mv":1200,"alia":["Sunny Day"]},
					{"id":347230,"name":"七里香","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":34,"name":"七里香","picUrl":"https://img.example/qili.jpg"},"dt":299000,"fee":0,"mv":0}
				],
				"songCount":2,
				"hasMore":false
			}
		}`)
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		f.lastSearchQuery.Store(map[string][]string(r.URL.Query()))
		if f.riskControl {
			w.WriteHeader(http.StatusBadRequest)
			writeFakeJSON(w, `{"code":-462,"data":{"url":"https://st.domain.example/encrypt-pages?key=search"},"message":"请完成验证操作"}`)
			return
		}
		// 旧版 /search 返回 artists / album / duration 结构。
		writeFakeJSON(w, `{
			"code":200,
			"result":{
				"songs":[
					{"id":9,"name":"旧版结果","artists":[{"id":77,"name":"老歌手"}],"album":{"id":88,"name":"老专辑","picUrl":"https://img.example/legacy.jpg"},"duration":123000,"fee":0,"mvid":4567,"alias":["Legacy"]}
				],
				"songCount":1
			}
		}`)
	})
	mux.HandleFunc("/song/url/v1", func(w http.ResponseWriter, r *http.Request) {
		f.lastCookie.Store(r.Header.Get("Cookie"))
		if got := r.URL.Query().Get("id"); got != "186016" {
			http.Error(w, "unexpected id "+got, http.StatusBadRequest)
			return
		}
		writeFakeJSON(w, `{"code":200,"data":[{"id":186016,"url":"https://domain.example/186016.mp3","level":"exhigh"}]}`)
	})
	mux.HandleFunc("/lyric", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, `{"code":200,"lrc":{"lyric":"[00:00.00]test"},"tlyric":{"lyric":""}}`)
	})
	// ---- 个人音乐库 ----
	mux.HandleFunc("/likelist", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("uid") == "" {
			http.Error(w, "missing uid", http.StatusBadRequest)
			return
		}
		writeFakeJSON(w, `{"code":200,"ids":[347230,186016,999]}`)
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
		writeFakeJSON(w, `{"code":200,"songs":[`+strings.Join(items, ",")+`]}`)
	})
	mux.HandleFunc("/user/playlist", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, `{"code":200,"more":false,"playlist":[
			{"id":501,"name":"我喜欢的音乐","coverImgUrl":"https://img.example/liked.jpg","trackCount":3,"specialType":5,"subscribed":false,"creator":{"nickname":"tester"}},
			{"id":777,"name":"收藏的摇滚","coverImgUrl":"https://img.example/rock.jpg","trackCount":42,"specialType":0,"subscribed":true,"creator":{"nickname":"someone"},"description":"吵一点"}
		]}`)
	})
	mux.HandleFunc("/playlist/detail", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "777" {
			writeFakeJSON(w, `{"code":404,"msg":"歌单不存在","playlist":null}`)
			return
		}
		writeFakeJSON(w, `{"code":200,"playlist":{"id":777,"name":"收藏的摇滚","coverImgUrl":"https://img.example/rock.jpg","trackCount":3,"description":"吵一点","specialType":0,"creator":{"nickname":"someone"},"tracks":[
			{"id":1,"name":"摇滚一号","ar":[{"id":9,"name":"乐队A"}],"al":{"id":3,"name":"专辑A","picUrl":"https://img.example/a.jpg"},"dt":180000,"fee":0},
			{"id":2,"name":"摇滚二号","ar":[{"id":9,"name":"乐队A"}],"al":{"id":3,"name":"专辑A","picUrl":"https://img.example/a.jpg"},"dt":190000,"fee":1},
			{"id":3,"name":"摇滚三号","ar":[{"id":10,"name":"乐队B"}],"al":{"id":4,"name":"专辑B","picUrl":"https://img.example/b.jpg"},"dt":200000,"fee":8}
		]}}`)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func writeFakeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

func newTestProvider(t *testing.T, baseURL string) *Provider {
	t.Helper()
	p, err := NewProvider(baseURL, 5*time.Second, "", testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func TestHealth(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)
	if err := p.Health(context.Background()); err != nil {
		t.Fatalf("Health: %v", err)
	}

	down := newTestProvider(t, "http://127.0.0.1:1")
	if err := down.Health(context.Background()); err == nil {
		t.Fatal("expected health error against a closed port")
	}
}

func TestSearchNormalisesSongs(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	result, err := p.Search(context.Background(), "", domain.SearchRequest{Query: "周杰伦", Kind: domain.KindSong, Limit: 20, Offset: 0})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Provider != ProviderID || result.Kind != domain.KindSong {
		t.Fatalf("unexpected envelope: %+v", result)
	}
	if result.Total != 2 || len(result.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got total=%d len=%d", result.Total, len(result.Tracks))
	}

	first := result.Tracks[0]
	if first.ID != "186016" || first.Title != "晴天" {
		t.Fatalf("unexpected first track: %+v", first)
	}
	if len(first.Artists) != 1 || first.Artists[0].Name != "周杰伦" || first.Artists[0].ID != "6452" {
		t.Fatalf("unexpected artists: %+v", first.Artists)
	}
	if first.Album.ID != "32" || first.Album.CoverURL != "https://img.example/al.jpg" {
		t.Fatalf("unexpected album: %+v", first.Album)
	}
	if first.DurationMS != 269000 || first.Fee != 1 || first.Playable {
		t.Fatalf("unexpected duration/fee: %+v", first)
	}
	if first.MV != "1200" {
		t.Fatalf("expected mv 1200, got %q", first.MV)
	}
	if len(first.Aliases) != 1 || first.Aliases[0] != "Sunny Day" {
		t.Fatalf("unexpected aliases: %+v", first.Aliases)
	}
	if !result.Tracks[1].Playable {
		t.Fatalf("fee=0 track should be playable: %+v", result.Tracks[1])
	}

	query, ok := upstream.lastSearchQuery.Load().(map[string][]string)
	if !ok {
		t.Fatal("search query was not captured")
	}
	if got := query["type"][0]; got != "1" {
		t.Fatalf("expected upstream type=1, got %q", got)
	}
	if got := query["keywords"][0]; got != "周杰伦" {
		t.Fatalf("expected keywords to pass through, got %q", got)
	}
	if got := query["limit"][0]; got != "20" {
		t.Fatalf("expected limit=20, got %q", got)
	}
}

func TestSearchFallsBackToLegacyRoute(t *testing.T) {
	upstream := newFakeUpstream(t)
	upstream.disableCloudsearch = true // 模拟未启用 cloudsearch 的旧上游
	p := newTestProvider(t, upstream.server.URL)

	result, err := p.Search(context.Background(), "", domain.SearchRequest{Query: "旧版", Kind: domain.KindSong, Limit: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if result.Total != 1 || len(result.Tracks) != 1 {
		t.Fatalf("expected 1 legacy track, got %+v", result)
	}
	track := result.Tracks[0]
	if track.ID != "9" || track.Title != "旧版结果" {
		t.Fatalf("unexpected legacy track: %+v", track)
	}
	if len(track.Artists) != 1 || track.Artists[0].ID != "77" || track.Artists[0].Name != "老歌手" {
		t.Fatalf("legacy artists not normalised: %+v", track.Artists)
	}
	if track.Album.ID != "88" || track.Album.Name != "老专辑" || track.Album.CoverURL != "https://img.example/legacy.jpg" {
		t.Fatalf("legacy album not normalised: %+v", track.Album)
	}
	if track.DurationMS != 123000 {
		t.Fatalf("legacy duration not normalised: %d", track.DurationMS)
	}
	if track.MV != "4567" {
		t.Fatalf("legacy mvid not normalised: %q", track.MV)
	}
	if len(track.Aliases) != 1 || track.Aliases[0] != "Legacy" {
		t.Fatalf("legacy alias not normalised: %+v", track.Aliases)
	}
}

func TestSearchSurfacesRiskControl(t *testing.T) {
	upstream := newFakeUpstream(t)
	upstream.riskControl = true
	p := newTestProvider(t, upstream.server.URL)

	_, err := p.Search(context.Background(), "", domain.SearchRequest{Query: "晴天", Kind: domain.KindSong})
	if domain.CodeOf(err) != domain.CodeRiskControl {
		t.Fatalf("expected risk_control, got %v", err)
	}
	if domain.StatusOf(err) != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", domain.StatusOf(err))
	}
	msg := domain.MessageOf(err)
	if !strings.Contains(msg, "-462") || !strings.Contains(msg, "encrypt-pages?key=search") {
		t.Fatalf("risk message should carry the code and verify url, got %q", msg)
	}
}

func TestBeginQRLoginSurfacesRiskControl(t *testing.T) {
	upstream := newFakeUpstream(t)
	upstream.riskControl = true
	p := newTestProvider(t, upstream.server.URL)

	_, err := p.BeginQRLogin(context.Background(), "")
	if domain.CodeOf(err) != domain.CodeRiskControl {
		t.Fatalf("expected risk_control, got %v", err)
	}
	if msg := domain.MessageOf(err); !strings.Contains(msg, "encrypt-pages?key=qr") {
		t.Fatalf("risk message should carry the verify url, got %q", msg)
	}
}

func TestSearchRejectsEmptyQueryAndUnsupportedKind(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	if _, err := p.Search(context.Background(), "", domain.SearchRequest{}); domain.CodeOf(err) != domain.CodeBadRequest {
		t.Fatalf("expected bad_request for empty query, got %v", err)
	}
	if _, err := p.Search(context.Background(), "", domain.SearchRequest{Query: "x", Kind: "kugou"}); domain.CodeOf(err) != domain.CodeBadRequest {
		t.Fatalf("expected bad_request for unknown kind, got %v", err)
	}
	if _, err := p.Search(context.Background(), "", domain.SearchRequest{Query: "x", Kind: domain.KindRadio}); domain.CodeOf(err) != domain.CodeNotSupported {
		t.Fatalf("expected not_supported for radio, got %v", err)
	}
}

func TestQRLoginFlow(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)
	ctx := context.Background()

	qr, err := p.BeginQRLogin(ctx, "")
	if err != nil {
		t.Fatalf("BeginQRLogin: %v", err)
	}
	if qr.Key != "UNIKEY123" || !strings.HasPrefix(qr.QRImage, "data:image/png;base64,") {
		t.Fatalf("unexpected qr payload: %+v", qr)
	}

	first, err := p.PollQRLogin(ctx, "", qr.Key)
	if err != nil {
		t.Fatalf("PollQRLogin #1: %v", err)
	}
	if first.Status != domain.LoginWaiting {
		t.Fatalf("expected waiting, got %q", first.Status)
	}

	second, err := p.PollQRLogin(ctx, "", qr.Key)
	if err != nil {
		t.Fatalf("PollQRLogin #2: %v", err)
	}
	if second.Status != domain.LoginSuccess {
		t.Fatalf("expected success, got %q", second.Status)
	}
	if !strings.Contains(second.Cookie, "MUSIC_U=abc123") {
		t.Fatalf("expected rotated cookie, got %q", second.Cookie)
	}
	if second.Account == nil || second.Account.Nickname != "tester" || second.Account.UserID != "42" {
		t.Fatalf("unexpected account: %+v", second.Account)
	}
	if second.Account.VIPLabel != "黑胶VIP" {
		t.Fatalf("unexpected vip label: %q", second.Account.VIPLabel)
	}
}

func TestAccountRequiresLogin(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	if _, err := p.Account(context.Background(), ""); domain.CodeOf(err) != domain.CodeUnauthorized {
		t.Fatalf("expected unauthorized, got %v", err)
	}
	account, err := p.Account(context.Background(), "MUSIC_U=abc123")
	if err != nil {
		t.Fatalf("Account: %v", err)
	}
	if account.Nickname != "tester" {
		t.Fatalf("unexpected account: %+v", account)
	}
}

func TestRawPassthrough(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	resp, err := p.Raw(context.Background(), "MUSIC_U=abc123", domain.RawRequest{
		Method: http.MethodGet,
		Route:  "song/url/v1",
		Query:  map[string][]string{"id": {"186016"}, "level": {"exhigh"}},
	})
	if err != nil {
		t.Fatalf("Raw: %v", err)
	}
	if resp.Status != 200 {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	var payload struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	if len(payload.Data) != 1 || payload.Data[0].URL != "https://domain.example/186016.mp3" {
		t.Fatalf("unexpected raw payload: %s", resp.Body)
	}
	if cookie, _ := upstream.lastCookie.Load().(string); !strings.Contains(cookie, "MUSIC_U=abc123") {
		t.Fatalf("expected session cookie to be injected, got %q", cookie)
	}
}

func TestRawRejectsTraversal(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	if _, err := p.Raw(context.Background(), "", domain.RawRequest{Route: "../etc/passwd"}); domain.CodeOf(err) != domain.CodeBadRequest {
		t.Fatalf("expected bad_request, got %v", err)
	}
	if _, err := p.Raw(context.Background(), "", domain.RawRequest{Route: "  "}); domain.CodeOf(err) != domain.CodeBadRequest {
		t.Fatalf("expected bad_request for empty route, got %v", err)
	}
}

func TestRoutesCatalog(t *testing.T) {
	if len(Routes()) < 400 {
		t.Fatalf("expected the full upstream route table, got %d", len(Routes()))
	}
	for _, route := range []string{"search", "song/url/v1", "lyric", "playlist/detail", "personal_fm", "login/qr/key"} {
		if !HasRoute(route) {
			t.Fatalf("route %q missing from catalog", route)
		}
	}
	if HasRoute("not/a/route") {
		t.Fatal("unknown route should not be in the catalog")
	}
	// Routes() must hand out a copy.
	routes := Routes()
	routes[0] = "mutated"
	if Routes()[0] == "mutated" {
		t.Fatal("Routes() leaked the internal slice")
	}
}

func TestMergeCookieStrings(t *testing.T) {
	got := MergeCookieStrings("A=1; B=2", "B=3; C=4")
	if got != "A=1; B=3; C=4" {
		t.Fatalf("unexpected merge result: %q", got)
	}
	if !HasCookie("A=1; B=2", "B") {
		t.Fatal("HasCookie should find B")
	}
	if HasCookie("A=1", "MUSIC_U") {
		t.Fatal("HasCookie should not invent cookies")
	}
}
