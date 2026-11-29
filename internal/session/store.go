package session

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/heihei783/saku_music/internal/music"
)

// Session is one gateway-side login context. A browser or app installation
// owns exactly one session (SID) and that session carries one opaque upstream
// cookie string per provider.
type Session struct {
	ID        string                    `json:"id"`
	Cookies   map[string]string         `json:"cookies"`
	Accounts  map[string]*music.Account `json:"accounts,omitempty"`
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
		out.Accounts = make(map[string]*music.Account, len(s.Accounts))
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
func (s *Session) Account(provider string) *music.Account {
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
	mu     sync.RWMutex
	m      map[string]*Session
	ttl    time.Duration
	path   string
	dirty  bool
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
		return err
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
func (s *Store) Ensure(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[id]
	if !ok {
		now := s.now()
		sess = &Session{ID: id, Cookies: map[string]string{}, CreatedAt: now, UpdatedAt: now}
		s.m[id] = sess
		s.markDirty()
	}
	return sess.Clone()
}

// Get returns a copy of the session when present and not expired.
func (s *Store) Get(id string) (*Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.m[id]
	if !ok {
		return nil, false
	}
	if s.ttl > 0 && s.now().Sub(sess.UpdatedAt) > s.ttl {
		return nil, false
	}
	return sess.Clone(), true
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
func (s *Store) SetAccount(id, provider string, account *music.Account) *Session {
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
			sess.Accounts = map[string]*music.Account{}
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
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	sessions := make([]*Session, 0, len(s.m))
	for _, sess := range s.m {
		sessions = append(sessions, sess.Clone())
	}
	s.dirty = false
	s.mu.Unlock()

	raw, err := json.MarshalIndent(persisted{Version: storeVersion, Sessions: sessions}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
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
