package session

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestEnsureCreatesAndCopies(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "sessions.json"), time.Hour, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	sess := store.Ensure("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if sess.ID == "" || sess.Cookies == nil {
		t.Fatalf("unexpected session: %+v", sess)
	}

	// Mutating the returned copy must not touch the store.
	sess.Cookies["netease"] = "leaked"
	stored, ok := store.Get("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if !ok {
		t.Fatal("session not found")
	}
	if stored.Cookie("netease") == "leaked" {
		t.Fatal("Ensure returned a shared map")
	}
}

func TestSetCookieAccountAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(path, time.Hour, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sid := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	store.Ensure(sid)
	store.SetCookie(sid, "netease", "MUSIC_U=abc")
	store.SetAccount(sid, "netease", &domain.Account{Provider: "netease", UserID: "42", Nickname: "tester"})

	if err := store.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("snapshot not written: %v", err)
	}

	reloaded, err := NewStore(path, time.Hour, testLogger())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	sess, ok := reloaded.Get(sid)
	if !ok {
		t.Fatal("session lost after reload")
	}
	if sess.Cookie("netease") != "MUSIC_U=abc" {
		t.Fatalf("cookie lost: %+v", sess.Cookies)
	}
	account := sess.Account("netease")
	if account == nil || account.Nickname != "tester" {
		t.Fatalf("account lost: %+v", account)
	}

	// Mutating the account copy must not leak into the store.
	account.Nickname = "hacked"
	if again := sess.Account("netease"); again.Nickname != "tester" {
		t.Fatal("Account returned a shared pointer")
	}
}

func TestClearProvider(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"), time.Hour, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sid := "cccccccccccccccccccccccccccccccc"
	store.SetCookie(sid, "netease", "MUSIC_U=abc")
	store.ClearProvider(sid, "netease")
	sess, _ := store.Get(sid)
	if sess.Cookie("netease") != "" {
		t.Fatalf("cookie not cleared: %+v", sess.Cookies)
	}
}

func TestExpiryAndSweep(t *testing.T) {
	store, err := NewStore("", 20*time.Millisecond, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sid := "dddddddddddddddddddddddddddddddd"
	store.Ensure(sid)
	time.Sleep(40 * time.Millisecond)

	if _, ok := store.Get(sid); ok {
		t.Fatal("expired session should not be returned")
	}
	if removed := store.Sweep(); removed != 1 {
		t.Fatalf("expected 1 expired session removed, got %d", removed)
	}
}

func TestSetCookieEmptyDeletes(t *testing.T) {
	store, err := NewStore("", time.Hour, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	sid := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	store.SetCookie(sid, "netease", "A=1")
	store.SetCookie(sid, "netease", "")
	sess, _ := store.Get(sid)
	if len(sess.Cookies) != 0 {
		t.Fatalf("expected empty cookie map, got %+v", sess.Cookies)
	}
}

// 登录态必须在 ~300ms 内落盘，而不是等 30s 的 tick：登录完立刻重启不能丢。
func TestRunPersistsPromptly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(path, time.Hour, testLogger())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go store.Run(ctx, time.Hour) // 长 tick：只有防抖路径能写盘

	sid := "0123456789abcdef0123456789abcdef"
	store.SetCookie(sid, "netease", "MUSIC_U=persist-me")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), "MUSIC_U=persist-me") {
			reloaded, err := NewStore(path, time.Hour, testLogger())
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			if sess, ok := reloaded.Get(sid); !ok || sess.Cookie("netease") != "MUSIC_U=persist-me" {
				t.Fatalf("cookie lost across reload: %+v", sess)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("session store did not persist within 3s")
}
