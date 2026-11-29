package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// Service 是应用服务：路由到适配器、做能力检查、统一缓存。
//
// 它只依赖 Adapter 接口；适配器在 main 里装配，服务不知道有哪几个平台。
type Service struct {
	mu       sync.RWMutex
	adapters map[Platform]Adapter
	picCache *ttlCache
	log      *slog.Logger
}

// NewService 用显式装配的适配器构造服务。
func NewService(adapters ...Adapter) *Service {
	svc := &Service{
		adapters: make(map[Platform]Adapter, len(adapters)),
		picCache: newTTLCache(10 * time.Minute),
		log:      slog.Default(),
	}
	for _, adapter := range adapters {
		if adapter != nil {
			svc.adapters[adapter.Platform()] = adapter
		}
	}
	return svc
}

// WithLogger 注入日志。
func (s *Service) WithLogger(log *slog.Logger) *Service {
	if log != nil {
		s.log = log
	}
	return s
}

// Platforms 返回已注册平台（按名字排序，保证输出稳定）。
func (s *Service) Platforms() []Platform {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Platform, 0, len(s.adapters))
	for p := range s.adapters {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Adapter 取某个平台的适配器。
func (s *Service) Adapter(platform Platform) (Adapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	adapter, ok := s.adapters[platform]
	if !ok {
		return nil, NewError(CodeBadRequest, platform, "未知的平台 %q", platform)
	}
	return adapter, nil
}

// Capabilities 暴露某平台能力，供前端渲染可用操作。
func (s *Service) Capabilities(platform Platform) (Capabilities, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return nil, err
	}
	return adapter.Capabilities(), nil
}

// Search 在各平台的搜索能力上做统一入口。
func (s *Service) Search(ctx context.Context, platform Platform, keyword string, opt Options) (Result, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return Result{}, err
	}
	if !adapter.Capabilities().Supports(KindSearch) {
		return Result{}, Unsupported(platform, KindSearch)
	}
	if opt.Limit <= 0 {
		opt.Limit = 30
	}
	if opt.Page <= 0 {
		opt.Page = 1
	}
	return adapter.Search(ctx, keyword, opt)
}

// Fetch 统一处理除 search 之外的查询，负责能力检查与封面缓存。
func (s *Service) Fetch(ctx context.Context, platform Platform, kind Kind, id string, opt Options) (Result, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return Result{}, err
	}
	if kind == KindSearch {
		return Result{}, NewError(CodeBadRequest, platform, "search 请用 Search 接口")
	}
	if !adapter.Capabilities().Supports(kind) {
		return Result{}, Unsupported(platform, kind)
	}
	if id == "" {
		return Result{}, NewError(CodeBadRequest, platform, "缺少 id")
	}

	if kind == KindPic {
		key := fmt.Sprintf("%s|%s|%d", platform, id, opt.Size)
		if cached, ok := s.picCache.Get(key); ok {
			return Result{Picture: &Picture{URL: cached}}, nil
		}
		result, err := adapter.Fetch(ctx, kind, id, opt)
		if err != nil {
			return result, err
		}
		if result.Picture != nil && result.Picture.URL != "" {
			s.picCache.Set(key, result.Picture.URL)
		}
		return result, nil
	}
	return adapter.Fetch(ctx, kind, id, opt)
}

/* ------------------------------------------------------------------ cache */

type ttlCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]cacheEntry
}

type cacheEntry struct {
	value string
	at    time.Time
}

func newTTLCache(ttl time.Duration) *ttlCache {
	return &ttlCache{ttl: ttl, entries: make(map[string]cacheEntry)}
}

func (c *ttlCache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || time.Since(entry.at) > c.ttl {
		delete(c.entries, key)
		return "", false
	}
	return entry.value, true
}

func (c *ttlCache) Set(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// 简单上限，避免长时间运行后无限增长。
	if len(c.entries) > 4096 {
		for k := range c.entries {
			delete(c.entries, k)
			break
		}
	}
	c.entries[key] = cacheEntry{value: value, at: time.Now()}
}
