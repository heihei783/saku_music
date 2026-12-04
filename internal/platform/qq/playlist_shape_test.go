package qq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 回归：qq-music-api 的 /user/playlist 直接把上游 v_playlist 透出，
// 自建歌单是 tid / dirName / dirPicUrl / songNum / nick；收藏歌单是
// dissid / dissname / logo / song_cnt。两套都得认，否则列表渲染成"空名字 + 0 首"。
func TestPlaylistsParsesSidecarShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/playlist" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":200,"playlist":[
			{"tid":70001,"dirName":"我喜欢的音乐","bigpicUrl":"http://img/s.jpg","picUrl":"http://img/s2.jpg","songNum":128,"nick":"小明"},
			{"dissid":123456,"dissname":"收藏的歌单","logo":"http://img/f.jpg","song_cnt":9}
		]}`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, 3*time.Second)
	lists, err := c.Playlists(context.Background(), "qm_keyst=abc")
	if err != nil {
		t.Fatalf("playlists: %v", err)
	}
	if len(lists) != 2 {
		t.Fatalf("len = %d", len(lists))
	}
	if lists[0].ID != "70001" || lists[0].Name != "我喜欢的音乐" ||
		lists[0].TrackCount != 128 || lists[0].CoverURL != "http://img/s.jpg" || lists[0].Creator != "小明" {
		t.Fatalf("created = %+v", lists[0])
	}
	if lists[1].ID != "123456" || lists[1].Name != "收藏的歌单" || lists[1].TrackCount != 9 {
		t.Fatalf("collected = %+v", lists[1])
	}
}
