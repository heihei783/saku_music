package netease

import (
	"strings"
	"testing"
)

func TestAESECBIsDeterministic(t *testing.T) {
	key := []byte(eapiKey)
	first, err := aesECBEncrypt(key, []byte("hello eapi"))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if len(first)%16 != 0 {
		t.Fatalf("not block aligned: %d", len(first))
	}
	second, _ := aesECBEncrypt(key, []byte("hello eapi"))
	if string(first) != string(second) {
		t.Fatal("eapi encryption must be deterministic")
	}
}

func TestEncryptID(t *testing.T) {
	id := "35847388"
	got := encryptID(id)
	if got == "" || strings.ContainsAny(got, "+/") {
		t.Fatalf("unexpected encrypted id: %q", got)
	}
	if encryptID("35847389") == got {
		t.Fatal("different ids should not collide")
	}
}

func TestItemFromRichShape(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"id":   float64(35847388),
		"name": "Hello",
		"ar":   []any{map[string]any{"name": "Adele"}},
		"al": map[string]any{
			"name":   "25",
			"picUrl": "https://p1.music.126.net/abc/109951163123456.jpg",
		},
	})
	if !ok || item.ID != "35847388" || item.Name != "Hello" || item.Source != "netease" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if len(item.Artists) != 1 || item.Artists[0] != "Adele" {
		t.Fatalf("unexpected artists: %v", item.Artists)
	}
	if item.PicID != "109951163123456" || item.Album != "25" {
		t.Fatalf("unexpected album/pic: %+v", item)
	}
}

func TestItemFromLegacyShape(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"id":      "42",
		"name":    "旧结构",
		"artists": []any{map[string]any{"name": "老歌手"}},
		"album":   map[string]any{"name": "老专辑"},
	})
	if !ok || item.Album != "老专辑" || len(item.Artists) != 1 {
		t.Fatalf("legacy shape not normalised: %+v", item)
	}
}

func TestRiskError(t *testing.T) {
	raw := []byte(`{"code":-462,"data":{"url":"https://st.music.163.com/encrypt-pages"},"message":"请完成验证操作"}`)
	err, ok := catalogRiskError(raw)
	if !ok {
		t.Fatal("expected risk error")
	}
	if err.Code != "risk_control" || !strings.Contains(err.Link, "encrypt-pages") {
		t.Fatalf("unexpected risk error: %+v", err)
	}
	if _, ok := catalogRiskError([]byte(`{"code":200}`)); ok {
		t.Fatal("normal response should not be a risk error")
	}
}
