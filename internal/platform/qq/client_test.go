package qq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeClientSidecar(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	mux := http.NewServeMux()

	mux.HandleFunc("/user/liked-songs", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if !strings.Contains(r.Header.Get("Cookie"), "qm_keyst=abc") {
			_, _ = w.Write([]byte(`{"code":401,"message":"Login required"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"total":2,"more":false,"songs":[
			{"mid":"001","name":"七里香","interval":299,"singer":[{"name":"周杰伦","mid":"s1"}],
			 "album":{"mid":"a1","name":"七里香"},"fee":0},
			{"songmid":"002","songname":"夜曲","singer":[{"name":"周杰伦"}],"albumname":"十一月的萧邦","fee":1}
		]}`))
	})

	mux.HandleFunc("/user/playlist", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"code":200,"playlist":[
			{"dissid":123,"dissname":"我的收藏","logo":"http://img/a.jpg","song_cnt":10,"nickname":"我"},
			{"dirid":456,"name":"创建的歌单","songnum":3}
		]}`))
	})

	// 读歌单走 /user/playlist-detail（/user/playlist/tracks 是 POST 写接口）
	mux.HandleFunc("/user/playlist-detail", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"code":200,"total":1,"more":false,"songs":[
			{"mid":"003","name":"稻香","interval":223,"singer":[{"name":"周杰伦"}],"album":{"mid":"a3","name":"魔杰座"}}
		]}`))
	})

	mux.HandleFunc("/getMusicPlay/", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"data":{"playUrl":{"mid":{"url":"https://ws.stream.qqmusic.qq.com/x.m4a"}}}}`))
	})

	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw, &paths
}

func TestLikedSongsNormalisesTracks(t *testing.T) {
	gw, paths := fakeClientSidecar(t)
	client := NewClient(gw.URL, 0)

	page, err := client.LikedSongs(context.Background(), "qm_keyst=abc; uin=o12345", 2, 0)
	if err != nil {
		t.Fatalf("liked: %v", err)
	}
	if len(page.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(page.Tracks))
	}
	first := page.Tracks[0]
	if first.ID != "001" || first.Title != "七里香" || first.DurationMS != 299000 {
		t.Fatalf("unexpected first track: %+v", first)
	}
	if len(first.Artists) == 0 || first.Artists[0].Name != "周杰伦" {
		t.Fatalf("artists not mapped: %+v", first.Artists)
	}
	if !strings.Contains(first.Album.CoverURL, "T002R300x300M000a1") {
		t.Fatalf("cover not derived: %q", first.Album.CoverURL)
	}
	// 第二种形状（songmid / songname / albumname）也要能解析。
	second := page.Tracks[1]
	if second.ID != "002" || second.Title != "夜曲" || second.Album.Name != "十一月的萧邦" {
		t.Fatalf("legacy shape not mapped: %+v", second)
	}
	if page.Provider != "tencent" || page.Kind != "liked" {
		t.Fatalf("bad page meta: %+v", page)
	}
	if len(*paths) == 0 {
		t.Fatal("sidecar was not called")
	}
}

func TestLikedSongsWithoutCookie(t *testing.T) {
	gw, _ := fakeClientSidecar(t)
	client := NewClient(gw.URL, 0)

	// sidecar 回 401 就是"这份 cookie 没登录"，往上抛 unauthorized 让调用方
	// 走 401 分支；之前吞成空列表，前端只能显示"没有收藏"，看不出是没登录。
	if _, err := client.LikedSongs(context.Background(), "", 10, 0); err == nil {
		t.Fatal("401 should surface as unauthorized")
	}
}

func TestPlaylistsAndTracks(t *testing.T) {
	gw, _ := fakeClientSidecar(t)
	client := NewClient(gw.URL, 0)
	ctx := context.Background()

	lists, err := client.Playlists(ctx, "qm_keyst=abc")
	if err != nil {
		t.Fatalf("playlists: %v", err)
	}
	if len(lists) != 2 || lists[0].ID != "123" || lists[0].Name != "我的收藏" {
		t.Fatalf("unexpected playlists: %+v", lists)
	}

	detail, err := client.PlaylistTracks(ctx, "qm_keyst=abc", "123", 50, 0)
	if err != nil {
		t.Fatalf("tracks: %v", err)
	}
	if len(detail.Tracks) != 1 || detail.Tracks[0].Title != "稻香" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
}

func TestSongURL(t *testing.T) {
	gw, _ := fakeClientSidecar(t)
	client := NewClient(gw.URL, 0)

	link, err := client.SongURL(context.Background(), "qm_keyst=abc", "001")
	if err != nil {
		t.Fatalf("url: %v", err)
	}
	if !strings.HasPrefix(link, "https://ws.stream.qqmusic.qq.com/") {
		t.Fatalf("unexpected link: %q", link)
	}
}

func TestLyricWithTranslation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/getLyric" {
			if r.URL.Query().Get("trans") != "1" {
				t.Fatalf("expected trans=1, got %q", r.URL.Query().Get("trans"))
			}
			_, _ = w.Write([]byte(`{"response":{"lyric":{"lyric":"[00:00.00]Hello","trans":"[00:00.00]你好"}}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	lrc, trans, ok, err := NewClient(srv.URL, 0).Lyric(context.Background(), "001")
	if err != nil || !ok {
		t.Fatalf("lyric err=%v ok=%v", err, ok)
	}
	if lrc != "[00:00.00]Hello" || trans != "[00:00.00]你好" {
		t.Fatalf("unexpected lrc=%q trans=%q", lrc, trans)
	}
}

func TestDiscover(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/daily-songs":
			_, _ = w.Write([]byte(`{"songs":[{"mid":"001","name":"晴天","interval":269}]}`))
		case "/recommend/playlists":
			_, _ = w.Write([]byte(`{"playlists":[{"tid":99,"title":"夏日清凉","picurl":"http://p.jpg","songnum":30,"creator":{"nick":"saku"}}]}`))
		case "/recommend/toplists":
			_, _ = w.Write([]byte(`{"groups":[{"toplists":[{"id":4,"title":"流行指数榜","cover":"http://t.jpg","total":100}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	daily, pls, tops, err := NewClient(srv.URL, 0).Discover(context.Background(), "qm_keyst=ok")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(daily) != 1 || daily[0].Title != "晴天" {
		t.Fatalf("unexpected daily: %+v", daily)
	}
	if len(pls) != 1 || pls[0].ID != "99" || pls[0].Name != "夏日清凉" {
		t.Fatalf("unexpected playlists: %+v", pls)
	}
	if len(tops) != 1 || tops[0].ID != "toplist:4" {
		t.Fatalf("unexpected toplists: %+v", tops)
	}
}
