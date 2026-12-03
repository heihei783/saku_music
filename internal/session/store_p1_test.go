package session

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// TestSaveFailureKeepsDirty 回归 P1：写盘失败不能把 dirty 清掉，
// 否则这批登录态永久丢失（后续不再重试）。
func TestSaveFailureKeepsDirty(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "sessions.json"), time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	// 把目标路径换成一个目录：WriteFile/Rename 必然失败。
	broken := filepath.Join(dir, "as-dir")
	if err := os.Mkdir(broken, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	store.path = broken
	store.SetCookie("sid", "netease", "MUSIC_U=x")

	if err := store.Save(); err == nil {
		t.Fatal("save should fail when path is a directory")
	}

	// 换成可用路径（同实例），第二次 Save 必须把之前的变更写出来。
	good := filepath.Join(dir, "sessions.json")
	store.path = good
	if err := store.Save(); err != nil {
		t.Fatalf("second save: %v", err)
	}
	raw, err := os.ReadFile(good)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(raw), "MUSIC_U=x") {
		t.Fatalf("cookie lost after failed save: %s", raw)
	}
}

// TestConcurrentSaveKeepsFileValid 回归 P1：并发 Save 不能互相踩坏文件。
func TestConcurrentSaveKeepsFileValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(path, time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("store: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store.SetCookie("sid", "netease", "MUSIC_U="+string(rune('a'+i%26)))
			_ = store.Save()
		}(i)
	}
	wg.Wait()
	if err := store.Save(); err != nil {
		t.Fatalf("final save: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var p persisted
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("file corrupted by concurrent saves: %v\n%s", err, raw)
	}
	if len(p.Sessions) != 1 {
		t.Fatalf("unexpected sessions: %d", len(p.Sessions))
	}
	matches, _ := filepath.Glob(path + ".tmp*")
	if len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}

// TestLoadCorruptFileStartsEmpty 回归 P1：损坏的会话文件不能让网关起不来。
func TestLoadCorruptFileStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, err := NewStore(path, time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("corrupt file should not be fatal: %v", err)
	}
	if len(store.m) != 0 {
		t.Fatalf("expected empty store, got %d", len(store.m))
	}
	backups, _ := filepath.Glob(path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("expected a .corrupt backup, got %v", backups)
	}
}

// TestLoadFutureVersionBacksOff 高版本文件不敢解析，备份后空启动。
func TestLoadFutureVersionBacksOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.json")
	body := `{"version":99,"sessions":[{"id":"abc","cookies":{"netease":"MUSIC_U=x"}}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, err := NewStore(path, time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("future version should not be fatal: %v", err)
	}
	if len(store.m) != 0 {
		t.Fatalf("expected empty store, got %d", len(store.m))
	}
	backups, _ := filepath.Glob(path + ".v99-*")
	if len(backups) != 1 {
		t.Fatalf("expected a version backup, got %v", backups)
	}
}

// TestReadPathTouchesLongIdleSession 只读用户也要能续期（超过半个 TTL 才 touch）。
func TestReadPathTouchesLongIdleSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(path, time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	store.SetCookie("sid", "netease", "MUSIC_U=x")

	// 把 UpdatedAt 推到半个 TTL 之前。
	store.mu.Lock()
	store.m["sid"].UpdatedAt = store.now().Add(-40 * time.Minute)
	store.mu.Unlock()
	store.mu.Lock()
	store.dirty = false
	store.mu.Unlock()

	if _, ok := store.Get("sid"); !ok {
		t.Fatal("session missing")
	}
	store.mu.RLock()
	dirty := store.dirty
	store.mu.RUnlock()
	if !dirty {
		t.Fatal("read path should touch a long-idle session (mark dirty)")
	}
}

// TestMergeCookieRotatesToken 回归：上游轮换的授权令牌要合并进会话，不能覆盖掉其它值。
func TestMergeCookieRotatesToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store, err := NewStore(path, time.Hour, quietLogger())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	store.SetCookie("sid", "netease", "MUSIC_U=u1; MUSIC_A=a1; __csrf=c1")
	store.MergeCookie("sid", "netease", "MUSIC_A=a2")

	sess, ok := store.Get("sid")
	if !ok {
		t.Fatal("session missing")
	}
	got := sess.Cookies["netease"]
	if !strings.Contains(got, "MUSIC_A=a2") {
		t.Fatalf("rotated token not applied: %q", got)
	}
	if !strings.Contains(got, "MUSIC_U=u1") || !strings.Contains(got, "__csrf=c1") {
		t.Fatalf("existing cookies lost: %q", got)
	}
}
