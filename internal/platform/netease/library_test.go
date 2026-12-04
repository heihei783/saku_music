package netease

import (
	"context"
	"testing"

	"github.com/heihei783/saku_music/internal/domain"
)

func TestLikedTracksPagesIDs(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	page, err := p.LikedTracks(context.Background(), "MUSIC_U=x", "42", 2, 0)
	if err != nil {
		t.Fatalf("LikedTracks: %v", err)
	}
	if page.Total != 3 || len(page.Tracks) != 2 {
		t.Fatalf("unexpected page: total=%d tracks=%d", page.Total, len(page.Tracks))
	}
	if !page.HasMore {
		t.Fatal("expected hasMore=true on first page")
	}
	if page.Kind != "liked" || page.Provider != ProviderID {
		t.Fatalf("unexpected identity: %+v", page)
	}
	if page.Tracks[0].ID != "347230" || page.Tracks[0].Title != "歌-347230" {
		t.Fatalf("unexpected first track: %+v", page.Tracks[0])
	}
	if page.Tracks[0].Album.CoverURL != "https://img.example/c.jpg" {
		t.Fatalf("cover not normalised: %+v", page.Tracks[0].Album)
	}

	second, err := p.LikedTracks(context.Background(), "MUSIC_U=x", "42", 2, 2)
	if err != nil {
		t.Fatalf("LikedTracks page 2: %v", err)
	}
	if len(second.Tracks) != 1 || second.Tracks[0].ID != "999" {
		t.Fatalf("unexpected second page: %+v", second.Tracks)
	}
	if second.HasMore {
		t.Fatal("expected hasMore=false on last page")
	}

	// 越界也不能报错，返回空列表即可。
	empty, err := p.LikedTracks(context.Background(), "MUSIC_U=x", "42", 2, 10)
	if err != nil {
		t.Fatalf("LikedTracks out of range: %v", err)
	}
	if len(empty.Tracks) != 0 || empty.Total != 3 {
		t.Fatalf("unexpected out-of-range page: %+v", empty)
	}
}

func TestLikedTracksRequiresUser(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	if _, err := p.LikedTracks(context.Background(), "", "", 10, 0); domain.CodeOf(err) != domain.CodeUnauthorized {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestUserPlaylistsNormalises(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	list, err := p.UserPlaylists(context.Background(), "MUSIC_U=x", "42")
	if err != nil {
		t.Fatalf("UserPlaylists: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 playlists, got %d", len(list))
	}
	liked := list[0]
	if liked.ID != "501" || liked.SpecialType != 5 {
		t.Fatalf("我喜欢的音乐 not marked: %+v", liked)
	}
	rock := list[1]
	if rock.ID != "777" || !rock.Subscribed || rock.TrackCount != 42 {
		t.Fatalf("subscribed playlist not normalised: %+v", rock)
	}
	if rock.Creator != "someone" || rock.CoverURL != "https://img.example/rock.jpg" {
		t.Fatalf("unexpected playlist meta: %+v", rock)
	}
}

func TestPlaylistTracksPages(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	detail, err := p.PlaylistTracks(context.Background(), "MUSIC_U=x", "777", 2, 0)
	if err != nil {
		t.Fatalf("PlaylistTracks: %v", err)
	}
	if detail.Playlist.Name != "收藏的摇滚" || detail.Total != 3 {
		t.Fatalf("unexpected playlist: %+v", detail.Playlist)
	}
	if len(detail.Tracks) != 2 || detail.Tracks[0].Title != "摇滚一号" {
		t.Fatalf("unexpected tracks: %+v", detail.Tracks)
	}
	if !detail.HasMore {
		t.Fatal("expected hasMore on first page")
	}

	second, err := p.PlaylistTracks(context.Background(), "MUSIC_U=x", "777", 2, 2)
	if err != nil {
		t.Fatalf("PlaylistTracks page 2: %v", err)
	}
	if len(second.Tracks) != 1 || second.Tracks[0].ID != "3" {
		t.Fatalf("unexpected second page: %+v", second.Tracks)
	}
	if second.HasMore {
		t.Fatal("expected hasMore=false on last page")
	}
}

func TestPlaylistTracksNotFound(t *testing.T) {
	upstream := newFakeUpstream(t)
	p := newTestProvider(t, upstream.server.URL)

	_, err := p.PlaylistTracks(context.Background(), "MUSIC_U=x", "888", 10, 0)
	if domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("expected not_found, got %v", err)
	}
}
