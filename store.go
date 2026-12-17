package jatigi

import (
	"context"
	"strings"
	"sync"
)

// A Store looks tenants up by key: the ID, the slug, or any other key the
// store indexes (such as a custom domain). It returns ErrNotFound when no
// tenant matches. Implementations must be safe for concurrent use.
//
// The PostgreSQL implementation lives in the jatigi/pgstore module.
type Store interface {
	Lookup(ctx context.Context, key string) (*Tenant, error)
}

// MemoryStore is an in-memory Store for tests, examples and small fixed
// tenant lists. Keys are matched case-insensitively.
type MemoryStore struct {
	mu   sync.RWMutex
	keys map[string]*Tenant
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{keys: make(map[string]*Tenant)}
}

// Add stores a copy of t, indexed by its ID, its slug and any extra keys.
// Adding a tenant again replaces it under every key given.
func (s *MemoryStore) Add(t Tenant, extraKeys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := &t
	for _, k := range append([]string{string(t.ID), t.Slug}, extraKeys...) {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
			s.keys[k] = stored
		}
	}
}

// Lookup returns a copy of the tenant stored under key.
func (s *MemoryStore) Lookup(_ context.Context, key string) (*Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.keys[strings.ToLower(strings.TrimSpace(key))]
	if !ok {
		return nil, ErrNotFound
	}
	c := *t
	return &c, nil
}
