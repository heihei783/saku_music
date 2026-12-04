package kugou

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeClientSidecar 复刻真实响应形状（来自实测）。
func fakeClientSidecar(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":{"lists":[
			{"SongName":"七里香","FileHash":"9218D81686C6AC681BC7CA621958AD6D","HQFileHash":"AC8886",
			 "AlbumID":971783,"AlbumName":"七里香","SingerName":"周杰伦","Duration":299,
			 "Image":"http://imge.kugou.com/stdmusic/{size}/a.jpg","Privilege":10}
		]}}`))
	})

	mux.HandleFunc("/album/songs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total":1,"data":{"songs":[{
			"base":{"audio_name":"我的地盘","author_name":"周杰伦","album_id":971783,"album_audio_id":32144418},
			"audio_info":{"hash":"B3F38BB094EC04EB9D2683F4D003FBF4","hash_320":"58C9BB0FE67EFB2BC6D00C771F91E32F","duration_320":244688},
			"album_info":{"album_name":"七里香","cover":"http://imge.kugou.com/stdmusic/{size}/b.jpg"}
		}]}}`))
	})

	mux.HandleFunc("/search/lyric", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"candidates":[{"id":"139713786","accesskey":"0BB14D18ACC852786A662DF4C5636E18"}]}`))
	})

	mux.HandleFunc("/lyric", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("accesskey") != "0BB14D18ACC852786A662DF4C5636E18" {
			_, _ = w.Write([]byte(`{"status":400}`))
			return
		}
		payload := base64.StdEncoding.EncodeToString([]byte("\ufeff[ti:七里香]\n[ar:周杰伦]\n[00:00.00]窗外的麻雀"))
		_, _ = w.Write([]byte(`{"status":200,"contenttype":1,"content":"` + payload + `"}`))
	})

	mux.HandleFunc("/song/url", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cookie") == "" && r.Header.Get("Cookie") == "" {
			_, _ = w.Write([]byte(`{"status":2,"error":"本次请求需要验证","errcode":20028}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"url":["http://fs.audio.kugou.com/a.mp3"]}`))
	})

	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return gw
}

func TestSearch(t *testing.T) {
	gw := fakeClientSidecar(t)
	items, err := NewClient(gw.URL, 0).Search(context.Background(), "七里香", 1, 5, "")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	item := items[0]
	if item.ID != "9218D81686C6AC681BC7CA621958AD6D" || item.Name != "七里香" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.DurationMS != 299000 {
		t.Fatalf("duration should be ms: %d", item.DurationMS)
	}
	if len(item.Artists) != 1 || item.Artists[0] != "周杰伦" {
		t.Fatalf("artists: %+v", item.Artists)
	}
	if !strings.Contains(item.Pic, "/400/") {
		t.Fatalf("cover size placeholder not replaced: %q", item.Pic)
	}
}

func TestAlbumSongs(t *testing.T) {
	gw := fakeClientSidecar(t)
	items, name, err := NewClient(gw.URL, 0).AlbumSongs(context.Background(), "971783", 1, 10)
	if err != nil {
		t.Fatalf("album: %v", err)
	}
	if name != "七里香" || len(items) != 1 {
		t.Fatalf("unexpected album result: %q %+v", name, items)
	}
	if items[0].ID != "58C9BB0FE67EFB2BC6D00C771F91E32F" {
		t.Fatalf("prefer hash_320: %+v", items[0])
	}
	if items[0].DurationMS != 244688 {
		t.Fatalf("duration_ms should stay in ms: %d", items[0].DurationMS)
	}
}

func TestLyricDecodesBase64(t *testing.T) {
	gw := fakeClientSidecar(t)
	text, ok, err := NewClient(gw.URL, 0).Lyric(context.Background(), "9218D8")
	if err != nil || !ok {
		t.Fatalf("lyric: %v ok=%v", err, ok)
	}
	if !strings.Contains(text, "[ti:七里香]") || strings.Contains(text, "\ufeff") {
		t.Fatalf("unexpected lyric text: %q", text)
	}
}

func TestSongURLRequiresLogin(t *testing.T) {
	gw := fakeClientSidecar(t)
	client := NewClient(gw.URL, 0)

	if _, err := client.SongURL(context.Background(), "9218D8", "", ""); err == nil {
		t.Fatal("anonymous request should surface the upstream error")
	} else if _, isUpstream := err.(*UpstreamError); !isUpstream {
		t.Fatalf("expected UpstreamError, got %T", err)
	}

	link, err := client.SongURL(context.Background(), "9218D8", "32144418", "token=abc; userid=1")
	if err != nil {
		t.Fatalf("logged-in url: %v", err)
	}
	if !strings.HasPrefix(link, "http://fs.audio.kugou.com/") {
		t.Fatalf("unexpected link: %q", link)
	}
}

func TestDiscoverKugou(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/everyday/recommend":
			_, _ = w.Write([]byte(`{"data":{"song_list":[{"hash":"ABC","songname":"稻香","author_name":"周杰伦","album_name":"魔杰座","time_length":223000}]}}`))
		case "/top/playlist":
			_, _ = w.Write([]byte(`{"data":{"special_list":[{"global_collection_id":"col_1","specialname":"夜晚散步","song_count":20,"nickname":"kugou"}]}}`))
		case "/rank/list":
			_, _ = w.Write([]byte(`{"data":{"info":[{"rankid":8888,"rankname":"酷狗TOP500","song_count":500}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	daily, pls, tops, err := NewClient(srv.URL, 0).Discover(context.Background(), "token=ok")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(daily) != 1 || daily[0].Title != "稻香" {
		t.Fatalf("unexpected daily: %+v", daily)
	}
	if len(pls) != 1 || pls[0].ID != "col_1" {
		t.Fatalf("unexpected playlists: %+v", pls)
	}
	if len(tops) != 1 || tops[0].ID != "rank:8888" {
		t.Fatalf("unexpected toplists: %+v", tops)
	}
}

func TestCheckinVIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/youth/day/vip":
			if r.URL.Query().Get("receive_day") == "" {
				t.Fatal("missing receive_day")
			}
			_, _ = w.Write([]byte(`{"status":1,"error_code":0}`))
		case "/youth/day/vip/upgrade":
			_, _ = w.Write([]byte(`{"status":1,"error_code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL, 0).CheckinVIP(context.Background(), "token=abc; userid=1")
	if err != nil {
		t.Fatalf("checkin vip: %v", err)
	}
	if !res.OK || !res.Upgraded || res.ReceiveDay == "" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestCheckinVIPAlreadyClaimed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/youth/day/vip":
			_, _ = w.Write([]byte(`{"status":0,"error_code":131001}`))
		case "/youth/day/vip/upgrade":
			_, _ = w.Write([]byte(`{"status":1,"error_code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL, 0).CheckinVIP(context.Background(), "token=abc; userid=1")
	if err != nil {
		t.Fatalf("checkin vip: %v", err)
	}
	if !res.OK || !res.Upgraded || !strings.Contains(res.Message, "今日已领取") {
		t.Fatalf("unexpected result: %+v", res)
	}
}
