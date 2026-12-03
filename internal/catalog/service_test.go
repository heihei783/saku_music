package catalog_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/catalog"
)

type fakeAdapter struct {
	caps     catalog.Capabilities
	searches int
	fetches  int
}

func (f *fakeAdapter) Platform() catalog.Platform { return catalog.Netease }

func (f *fakeAdapter) Capabilities() catalog.Capabilities { return f.caps }

func (f *fakeAdapter) Search(context.Context, string, catalog.Options) (catalog.Result, error) {
	f.searches++
	return catalog.Result{Items: []catalog.Item{{ID: "1", Name: "a"}}}, nil
}

func (f *fakeAdapter) Fetch(_ context.Context, kind catalog.Kind, id string, _ catalog.Options) (catalog.Result, error) {
	f.fetches++
	if kind == catalog.KindPic {
		return catalog.Result{Picture: &catalog.Picture{URL: "https://img/" + id}}, nil
	}
	return catalog.Result{Items: []catalog.Item{{ID: id}}}, nil
}

func TestServiceRoutesAndChecksCapabilities(t *testing.T) {
	adapter := &fakeAdapter{caps: catalog.Capabilities{
		catalog.KindSearch: true, catalog.KindSong: true, catalog.KindPic: true,
	}}
	svc := catalog.NewService(adapter)

	if platforms := svc.Platforms(); len(platforms) != 1 || platforms[0] != catalog.Netease {
		t.Fatalf("unexpected platforms: %v", platforms)
	}

	result, err := svc.Search(context.Background(), catalog.Netease, "x", catalog.Options{})
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("search: %v %+v", err, result)
	}
	if _, err := svc.Fetch(context.Background(), catalog.Netease, catalog.KindSong, "1", catalog.Options{}); err != nil {
		t.Fatalf("song: %v", err)
	}

	// 平台没声明的能力，服务层直接拒绝，不打扰适配器。
	_, err = svc.Fetch(context.Background(), catalog.Netease, catalog.KindAlbum, "1", catalog.Options{})
	if err == nil {
		t.Fatal("album should be unsupported")
	}
	var domainErr *catalog.Error
	if !errors.As(err, &domainErr) || domainErr.Code != catalog.CodeUnsupported {
		t.Fatalf("unexpected error: %v", err)
	}

	// 未知平台。
	if _, err := svc.Adapter("qq"); err == nil {
		t.Fatal("unknown platform should error")
	}
}

func TestServiceCachesPictures(t *testing.T) {
	adapter := &fakeAdapter{caps: catalog.Capabilities{catalog.KindPic: true}}
	svc := catalog.NewService(adapter)

	first, err := svc.Fetch(context.Background(), catalog.Netease, catalog.KindPic, "42", catalog.Options{Size: 300})
	if err != nil || first.Picture == nil {
		t.Fatalf("pic: %v %+v", err, first)
	}
	second, err := svc.Fetch(context.Background(), catalog.Netease, catalog.KindPic, "42", catalog.Options{Size: 300})
	if err != nil || second.Picture.URL != first.Picture.URL {
		t.Fatalf("pic cache mismatch: %v %+v", err, second)
	}
	if adapter.fetches != 1 {
		t.Fatalf("expected 1 upstream fetch, got %d", adapter.fetches)
	}
}

func TestServiceRejectsSearchOutsideSearchMethod(t *testing.T) {
	svc := catalog.NewService(&fakeAdapter{caps: catalog.Capabilities{catalog.KindSearch: true}})
	if _, err := svc.Fetch(context.Background(), catalog.Netease, catalog.KindSearch, "x", catalog.Options{}); err == nil {
		t.Fatal("Fetch(search) should be rejected")
	}
}

func TestServiceRequiresID(t *testing.T) {
	svc := catalog.NewService(&fakeAdapter{caps: catalog.Capabilities{catalog.KindSong: true}})
	if _, err := svc.Fetch(context.Background(), catalog.Netease, catalog.KindSong, "", catalog.Options{}); err == nil {
		t.Fatal("empty id should be rejected")
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		err    *catalog.Error
		status int
	}{
		{catalog.NewError(catalog.CodeBadRequest, catalog.Netease, "x"), 400},
		{catalog.Unsupported(catalog.Kugou, catalog.KindAlbum), 501},
		{catalog.NewError(catalog.CodeRisk, catalog.Netease, "x"), 429},
		{catalog.NewError(catalog.CodeNotFound, catalog.Netease, "x"), 404},
		{catalog.NewError(catalog.CodeUpstream, catalog.Netease, "x"), 502},
	}
	for _, tc := range cases {
		if got := tc.err.HTTPStatus(); got != tc.status {
			t.Fatalf("%s: expected %d, got %d", tc.err.Code, tc.status, got)
		}
	}
}

func TestCapabilitiesSupports(t *testing.T) {
	caps := catalog.Capabilities{catalog.KindSearch: true}
	if !caps.Supports(catalog.KindSearch) || caps.Supports(catalog.KindURL) {
		t.Fatalf("unexpected capabilities: %v", caps)
	}
}

var _ = time.Second
