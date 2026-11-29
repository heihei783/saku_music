package tencent

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestItemFrom(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"songmid":  "002Il7Ya1tZ6UZ",
		"songname": "Hello",
		"album":    map[string]any{"title": "Hello", "mid": "001NyJN30PQxbX"},
		"singer":   []any{map[string]any{"name": "Adele"}},
	})
	if !ok || item.ID != "002Il7Ya1tZ6UZ" || item.PicID != "001NyJN30PQxbX" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if !strings.Contains(item.Pic, "T002R300x300M000001NyJN30PQxbX") {
		t.Fatalf("unexpected cover: %q", item.Pic)
	}
}

func TestItemFromLegacyFields(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"mid":       "abc",
		"name":      "Legacy",
		"albumname": "OldAlbum",
		"albummid":  "amid",
		"musicData": nil,
	})
	if !ok || item.Album != "OldAlbum" || item.PicID != "amid" {
		t.Fatalf("legacy fields not normalised: %+v", item)
	}
}

func TestDecodeLyric(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("[00:00.00]Hello&nbsp;&#39;hi&#39;"))
	decoded := decodeLyric(encoded)
	if !strings.Contains(decoded, "[00:00.00]") || !strings.Contains(decoded, "'hi'") {
		t.Fatalf("unexpected lyric: %q", decoded)
	}
	if decodeLyric("") != "" {
		t.Fatal("empty lyric should stay empty")
	}
}
