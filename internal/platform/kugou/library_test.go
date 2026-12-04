package kugou

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fakeServer(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, 3*time.Second)
}

// 回归：/playlist/track/all 的曲目字段是 hash/name/timelen/albuminfo/singerinfo，
// 其中 singerinfo 可能是对象也可能是数组。
func TestPlaylistTracksParsesSongs(t *testing.T) {
	c := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/playlist/track/all" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("id"); got != "collection_1" {
			t.Errorf("id = %q", got)
		}
		_, _ = w.Write([]byte(`{"status":1,"data":{"count":3,"songs":[
			{"hash":"H1","name":"晴天","timelen":269000,
			 "albuminfo":{"name":"叶惠美","id":111},
			 "singerinfo":[{"name":"周杰伦","id":1}],
			 "cover":"http://img/{size}/a.jpg","privilege":0,"feetype":0},
			{"hash":"H2","name":"夜曲","timelen":226000,
			 "albuminfo":{"name":"十一月的萧邦","id":222},
			 "singerinfo":{"name":"周杰伦","id":1},
			 "privilege":10,"feetype":1}
		]}}`))
	})

	page, err := c.PlaylistTracks(context.Background(), "cookie", "collection_1", 1, 100)
	if err != nil {
		t.Fatalf("tracks: %v", err)
	}
	if page.Total != 3 || len(page.Tracks) != 2 {
		t.Fatalf("total=%d tracks=%d", page.Total, len(page.Tracks))
	}
	first := page.Tracks[0]
	if first.Title != "晴天" || first.ID != "H1" || first.DurationMS != 269000 {
		t.Fatalf("first = %+v", first)
	}
	if len(first.Artists) != 1 || first.Artists[0].Name != "周杰伦" {
		t.Fatalf("artists = %+v", first.Artists)
	}
	if first.Album.Name != "叶惠美" || first.Album.ID != "111" {
		t.Fatalf("album = %+v", first.Album)
	}
	// 单个对象写法的 singerinfo 也要能读出来
	if len(page.Tracks[1].Artists) != 1 {
		t.Fatalf("second artists = %+v", page.Tracks[1].Artists)
	}
}

// 酷狗没有独立的"我喜欢"接口：要在用户歌单里按名字找到内置歌单。
func TestLikedPlaylistFindsBuiltin(t *testing.T) {
	c := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/playlist" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"status":1,"data":{"info":[
			{"global_collection_id":"g1","name":"我的收藏","song_count":10},
			{"global_collection_id":"g2","specialname":"我喜欢","song_count":42}
		]}}`))
	})

	list, ok, err := c.LikedPlaylist(context.Background(), "cookie")
	if err != nil {
		t.Fatalf("liked playlist: %v", err)
	}
	if !ok || list.ID != "g2" || list.TrackCount != 42 {
		t.Fatalf("liked = %+v ok=%v", list, ok)
	}
}
