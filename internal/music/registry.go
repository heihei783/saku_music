package music

import (
	"sort"
	"sync"
)

// Registry holds every configured provider. Registration happens once at
// startup; reads are lock-free after that in practice (RWMutex).
type Registry struct {
	mu    sync.RWMutex
	byID  map[string]Provider
	order []string
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{byID: make(map[string]Provider)}
}

// Add registers a provider. Re-registering the same id replaces it (useful in
// tests and in hot-reload scenarios) while keeping insertion order stable.
func (r *Registry) Add(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.Info().ID
	if _, exists := r.byID[id]; !exists {
		r.order = append(r.order, id)
	}
	r.byID[id] = p
}

// Get returns a provider by id.
func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byID[id]
	return p, ok
}

// MustGet returns a provider or a provider_not_found error.
func (r *Registry) MustGet(id string) (Provider, error) {
	if p, ok := r.Get(id); ok {
		return p, nil
	}
	return nil, NewError(404, CodeProviderNotFound, "未知的音乐提供方 %q", id)
}

// All returns providers in registration order.
func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		if p, ok := r.byID[id]; ok {
			out = append(out, p)
		}
	}
	return out
}

// IDs returns the registered provider ids, sorted for deterministic output.
func (r *Registry) IDs() []string {
	all := r.All()
	out := make([]string, 0, len(all))
	for _, p := range all {
		out = append(out, p.Info().ID)
	}
	sort.Strings(out)
	return out
}

// Len reports how many providers are registered.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byID)
}
