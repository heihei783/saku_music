package kuwo

import (
	"strings"
	"testing"
)

func TestItemFromSearch(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"MUSICRID":           "MUSIC_6686351",
		"SONGNAME":           "Hello",
		"ARTIST":             "Adele&Someone",
		"ALBUM":              "25",
		"web_albumpic_short": "120/s4s71/58/1315451246.jpg",
	})
	if !ok || item.ID != "6686351" || item.Name != "Hello" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if len(item.Artists) != 2 || item.Artists[1] != "Someone" {
		t.Fatalf("artist should be split on &: %v", item.Artists)
	}
	if !strings.Contains(item.Pic, "/albumcover/300/s4s71/58/1315451246.jpg") {
		t.Fatalf("unexpected cover: %q", item.Pic)
	}
}

func TestRIDNormalisation(t *testing.T) {
	for _, input := range []string{"MUSIC_123", "music123", "123"} {
		if got := rid(input); got != "123" {
			t.Fatalf("rid(%q) = %q", input, got)
		}
	}
}

func TestParseLegacy(t *testing.T) {
	raw := []byte(`{'abslist':[{'MUSICRID':'MUSIC_1','SONGNAME':'hello','ARTIST':'A','ALBUM':'B'}]}`)
	items := parseLegacy(raw)
	if len(items) != 1 || items[0].ID != "1" || items[0].Name != "hello" {
		t.Fatalf("legacy payload not parsed: %+v", items)
	}
}

func TestCapabilitiesExcludeAlbum(t *testing.T) {
	adapter := New(nil)
	caps := adapter.Capabilities()
	if !caps.Supports("search") || !caps.Supports("url") || caps.Supports("album") {
		t.Fatalf("unexpected capabilities: %v", caps)
	}
}
