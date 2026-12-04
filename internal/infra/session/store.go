package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

// Session is one gateway-side login context. A browser or app installation
// owns exactly one session (SID) and that session carries one opaque upstream
// cookie string per provider.
type Session struct {
	ID        string                    `json:"id"`
	Cookies   map[string]string         `json:"cookies"`
	Accounts  map[string]*domain.Account `json:"accounts,omitempty"`
	CreatedAt time.Time                 `json:"createdAt"`
	UpdatedAt time.Time                 `json:"updatedAt"`
}

// Clone returns a deep copy so callers never mutate stored state.
func (s *Session) Clone() *Session {
	if s == nil {
		return nil
	}
	out := &Session{
		ID:        s.ID,
		Cookies:   make(map[string]string, len(s.Cookies)),
		CreatedAt: s.CreatedAt,
		UpdatedAt: s.UpdatedAt,
	}
	for k, v := range s.Cookies {
		out.Cookies[k] = v
	}
	if len(s.Accounts) > 0 {
		out.Accounts = make(map[string]*domain.Account, len(s.Accounts))
		for k, v := range s.Accounts {
			if v == nil {
				continue
			}
			cp := *v
			out.Accounts[k] = &cp
		}
	}
	return out
}

// Cookie returns the stored upstream cookie for a provider.
func (s *Session) Cookie(provider string) string {
	if s == nil {
		return ""
	}
	return s.Cookies[provider]
}

// Account returns the cached account profile for a provider.
func (s *Session) Account(provider string) *domain.Account {
	if s == nil || s.Accounts == nil {
		return nil
	}
	if a, ok := s.Accounts[provider]; ok && a != nil {
		cp := *a
		return &cp
	}
	return nil
}

// Store is an in-memory session table persisted to a JSON file. It is
// intentionally tiny: a single gateway process, no cross-process sharing.
type Store struct {
	mu    sync.RWMutex
	m     map[string]*Session
	ttl   time.Duration
	path  string
	dirty bool
	// revision 每次变更 +1：Save 用它判断"写盘期间是否有新变更"。
	revision uint64
	// saveMu 串行化写盘，避免并发 rename 抢同一个 tmp 文件。
	saveMu sync.Mutex
	log    *slog.Logger
	now    func() time.Time
	notify chan struct{}
}

type persisted struct {
	Version  int        `json:"version"`
	Sessions []*Session `json:"sessions"`
}

const storeVersion = 1

// NewStore loads an existing snapshot (when present) and returns the store.
func NewStore(path string, ttl time.Duration, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	s := &Store{
		m:      make(map[string]*Session),
		ttl:    ttl,
		path:   path,
		log:    log,
		now:    time.Now,
		notify: make(chan struct{}, 1),
	}
	if path != "" {
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var p persisted
	if err := json.Unmarshal(raw, &p); err != nil {
		// 文件损坏（断电 / 手工编辑）不该让整个网关起不来：
		// 备份一份现场，然后以空 store 启动。
		backup := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().Unix())
		if renameErr := os.Rename(s.path, backup); renameErr != nil {
			return err
		}
		s.log.Error("session store is corrupt; moved aside and starting empty",
			"path", s.path, "backup", backup, "err", err)
		return nil
	}
	if p.Version > storeVersion {
		// 更高版本的文件不敢按当前结构解析，备份后空启动，避免静默丢字段。
		backup := fmt.Sprintf("%s.v%d-%d", s.path, p.Version, time.Now().Unix())
		if renameErr := os.Rename(s.path, backup); renameErr != nil {
			return fmt.Errorf("unsupported session store version %d: %w", p.Version, renameErr)
		}
		s.log.Error("session store has a newer format; moved aside and starting empty",
			"path", s.path, "backup", backup, "version", p.Version, "supported", storeVersion)
		return nil
	}
	now := s.now()
	for _, sess := range p.Sessions {
		if sess == nil || sess.ID == "" {
			continue
		}
		if s.ttl > 0 && now.Sub(sess.UpdatedAt) > s.ttl {
			continue
		}
		if sess.Cookies == nil {
			sess.Cookies = map[string]string{}
		}
		s.m[sess.ID] = sess
	}
	s.log.Info("session store loaded", "path", s.path, "sessions", len(s.m))
	return nil
}

// Ensure returns the session for id, creating it when absent. The returned
// session is a copy; mutate through the dedicated setters.
//
// 已存在的会话会被低频 touch（超过半个 TTL 才写一次），否则"只读活跃"的用户
// 会在 UpdatedAt 之后 30 天被 Sweep 清掉——表现为"莫名其妙掉登录"。
func (s *Store) Ensure(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		now := s.now()
		sess = &Session{ID: id, Cookies: map[string]string{}, CreatedAt: now, UpdatedAt: now}
		s.m[id] = sess
		s.markDirty()
		return sess.Clone()
	}
	if s.ttl > 0 && s.now().Sub(sess.UpdatedAt) > s.ttl/2 {
		sess.UpdatedAt = s.now()
		s.markDirty()
	}
	return sess.Clone()
}

// Get returns a copy of the session when present and not expired.
func (s *Store) Get(id string) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		return nil, false
	}
	now := s.now()
	if s.ttl > 0 && now.Sub(sess.UpdatedAt) > s.ttl {
		return nil, false
	}
	// 只读用户也要能续期：超过半个 TTL 没动过就 touch 一次（限制写放大）。
	if s.ttl > 0 && now.Sub(sess.UpdatedAt) > s.ttl/2 {
		sess.UpdatedAt = now
		s.markDirty()
	}
	return sess.Clone(), true
}

// MergeCookie 把上游轮换下发的 cookie 合并进会话（同名覆盖，其余保留）。
//
// 登录态里像 MUSIC_A 这种授权令牌会被网易云定期轮换，丢掉它就会表现为
// "明明有 VIP 却只能试听 30 秒"。
func (s *Store) MergeCookie(id, provider, extra string) *Session {
	if strings.TrimSpace(extra) == "" {
		return s.Ensure(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		now := s.now()
		sess = &Session{ID: id, Cookies: map[string]string{}, CreatedAt: now, UpdatedAt: now}
		s.m[id] = sess
	}
	if sess.Cookies == nil {
		sess.Cookies = map[string]string{}
	}
	sess.Cookies[provider] = mergeCookieStrings(sess.Cookies[provider], extra)
	sess.UpdatedAt = s.now()
	s.markDirty()
	return sess.Clone()
}

// mergeCookieStrings 合并两段 cookie 串（后者同名覆盖）。
func mergeCookieStrings(base, extra string) string {
	pairs := map[string]string{}
	order := make([]string, 0, 8)
	add := func(raw string) {
		for _, part := range strings.Split(raw, ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				continue
			}
			if _, seen := pairs[key]; !seen {
				order = append(order, key)
			}
			pairs[key] = strings.TrimSpace(value)
		}
	}
	add(base)
	add(extra)
	parts := make([]string, 0, len(order))
	for _, key := range order {
		parts = append(parts, key+"="+pairs[key])
	}
	return strings.Join(parts, "; ")
}

// SetCookie stores a provider cookie and touches the session.
func (s *Store) SetCookie(id, provider, cookie string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		now := s.now()
		sess = &Session{ID: id, Cookies: map[string]string{}, CreatedAt: now}
		s.m[id] = sess
	}
	if sess.Cookies == nil {
		sess.Cookies = map[string]string{}
	}
	if cookie == "" {
		delete(sess.Cookies, provider)
	} else {
		sess.Cookies[provider] = cookie
	}
	sess.UpdatedAt = s.now()
	s.markDirty()
	return sess.Clone()
}

// SetAccount caches the signed-in profile for a provider.
func (s *Store) SetAccount(id, provider string, account *domain.Account) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		now := s.now()
		sess = &Session{ID: id, Cookies: map[string]string{}, CreatedAt: now}
		s.m[id] = sess
	}
	if account == nil {
		delete(sess.Accounts, provider)
	} else {
		if sess.Accounts == nil {
			sess.Accounts = map[string]*domain.Account{}
		}
		cp := *account
		sess.Accounts[provider] = &cp
	}
	sess.UpdatedAt = s.now()
	s.markDirty()
	return sess.Clone()
}

// ClearProvider forgets everything stored for one provider (logout).
func (s *Store) ClearProvider(id, provider string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		return &Session{ID: id, Cookies: map[string]string{}}
	}
	delete(sess.Cookies, provider)
	delete(sess.Accounts, provider)
	sess.UpdatedAt = s.now()
	s.markDirty()
	return sess.Clone()
}

// Save atomically persists the store when it changed.
func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	// 写盘串行化：并发 Save 会抢同一个 tmp 文件，后一个 rename 直接失败。
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	sessions := make([]*Session, 0, len(s.m))
	for _, sess := range s.m {
		sessions = append(sessions, sess.Clone())
	}
	rev := s.revision
	s.mu.Unlock()

	raw, err := json.MarshalIndent(persisted{Version: storeVersion, Sessions: sessions}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", s.path, rev)
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	// 只有写成功才清 dirty；写盘期间又有新变更（revision 变了）就保持 dirty，
	// 下一轮继续补写——避免"失败一次，这批变更永久丢失"。
	s.mu.Lock()
	if s.revision == rev {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}

// Sweep drops expired sessions.
func (s *Store) Sweep() int {
	if s.ttl <= 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	removed := 0
	for id, sess := range s.m {
		if now.Sub(sess.UpdatedAt) > s.ttl {
			delete(s.m, id)
			removed++
			s.markDirty()
		}
	}
	return removed
}

// markDirty flags the store and wakes the saver. Callers already hold the lock
// (or are the only writer), so this only flips a flag and pokes a buffered
// channel — it never blocks.
func (s *Store) markDirty() {
	s.revision++
	s.dirty = true
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// Run persists and sweeps until ctx is done. Call it in a goroutine.
//
// 写入是防抖的：任何会话变更（登录、cookie 轮换、退出）都会在 ~300ms 后落盘，
// 而不是等到下一个 30s tick —— 否则登录完立刻重启就丢登录态。
func (s *Store) Run(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 30 * time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	debounce := time.NewTimer(time.Hour)
	if !debounce.Stop() {
		<-debounce.C
	}
	defer debounce.Stop()

	for {
		select {
		case <-ctx.Done():
			if err := s.Save(); err != nil {
				s.log.Error("session store final save failed", "err", err)
			}
			return
		case <-s.notify:
			debounce.Reset(300 * time.Millisecond)
		case <-debounce.C:
			if err := s.Save(); err != nil {
				s.log.Error("session store save failed", "err", err)
			}
		case <-ticker.C:
			if n := s.Sweep(); n > 0 {
				s.log.Debug("expired sessions dropped", "count", n)
			}
			if err := s.Save(); err != nil {
				s.log.Error("session store save failed", "err", err)
			}
		}
	}
}
