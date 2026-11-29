package kugou

import "testing"

func TestItemFromFilename(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"hash":       "1F62C7D9B83059CC879DA895E0AD64CF",
		"filename":   "Adele - Hello",
		"album_name": "Hello",
	})
	if !ok || item.Name != "Hello" {
		t.Fatalf("filename should be split: %+v", item)
	}
	if len(item.Artists) != 1 || item.Artists[0] != "Adele" {
		t.Fatalf("unexpected artists: %v", item.Artists)
	}
	if item.ID != "1F62C7D9B83059CC879DA895E0AD64CF" || item.URLID != item.ID {
		t.Fatalf("hash should be the id: %+v", item)
	}
}

func TestItemFromAuthors(t *testing.T) {
	item, ok := itemFrom(map[string]any{
		"hash":     "abc",
		"songName": "Hello",
		"authors":  []any{map[string]any{"author_name": "Adele"}, map[string]any{"author_name": "Someone"}},
	})
	if !ok || item.Name != "Hello" || len(item.Artists) != 2 {
		t.Fatalf("unexpected item: %+v", item)
	}
}
