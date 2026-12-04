package service

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/heihei783/saku_music/internal/domain"
)

// CatalogService 是曲库应用服务：路由到适配器、做能力检查、统一缓存。
type CatalogService struct {
	mu       sync.RWMutex
	adapters map[domain.Platform]domain.CatalogAdapter
	picCache *ttlCache
	log      *slog.Logger
}

// NewCatalogService 用显式装配的适配器构造曲库服务。
func NewCatalogService(adapters ...domain.CatalogAdapter) *CatalogService {
	svc := &CatalogService{
		adapters: make(map[domain.Platform]domain.CatalogAdapter, len(adapters)),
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
func (s *CatalogService) WithLogger(log *slog.Logger) *CatalogService {
	if log != nil {
		s.log = log
	}
	return s
}

// Platforms 返回已注册平台（按名字排序，保证输出稳定）。
func (s *CatalogService) Platforms() []domain.Platform {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Platform, 0, len(s.adapters))
	for p := range s.adapters {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Adapter 取某个平台的适配器。
func (s *CatalogService) Adapter(platform domain.Platform) (domain.CatalogAdapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	adapter, ok := s.adapters[platform]
	if !ok {
		return nil, domain.NewCatalogError(domain.CatalogBadRequest, platform, "未知的平台 %q", platform)
	}
	return adapter, nil
}

// Capabilities 暴露某平台能力，供前端渲染可用操作。
func (s *CatalogService) Capabilities(platform domain.Platform) (domain.CatalogCapabilities, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return nil, err
	}
	return adapter.Capabilities(), nil
}

// Search 在各平台的搜索能力上做统一入口。
func (s *CatalogService) Search(ctx context.Context, platform domain.Platform, keyword string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return domain.CatalogResult{}, err
	}
	if !adapter.Capabilities().Supports(domain.CatalogSearch) {
		return domain.CatalogResult{}, domain.UnsupportedCatalog(platform, domain.CatalogSearch)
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
func (s *CatalogService) Fetch(ctx context.Context, platform domain.Platform, kind domain.CatalogKind, id string, opt domain.CatalogOptions) (domain.CatalogResult, error) {
	adapter, err := s.Adapter(platform)
	if err != nil {
		return domain.CatalogResult{}, err
	}
	if kind == domain.CatalogSearch {
		return domain.CatalogResult{}, domain.NewCatalogError(domain.CatalogBadRequest, platform, "search 请用 Search 接口")
	}
	if !adapter.Capabilities().Supports(kind) {
		return domain.CatalogResult{}, domain.UnsupportedCatalog(platform, kind)
	}
	if id == "" {
		return domain.CatalogResult{}, domain.NewCatalogError(domain.CatalogBadRequest, platform, "缺少 id")
	}

	if kind == domain.CatalogPic {
		key := fmt.Sprintf("%s|%s|%d", platform, id, opt.Size)
		if cached, ok := s.picCache.Get(key); ok {
			return domain.CatalogResult{Picture: &domain.CatalogPicture{URL: cached}}, nil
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
	if len(c.entries) > 4096 {
		clear(c.entries)
	}
	c.entries[key] = cacheEntry{value: value, at: time.Now()}
}
