package forkext

import (
	"errors"
	"sync"
)

var ErrDuplicateKey = errors.New("fork extension key already registered")

// KeyedRegistry allows one contribution per key. Its zero value is ready to use.
type KeyedRegistry[K comparable, V any] struct {
	mu      sync.RWMutex
	entries map[K]V
}

func (r *KeyedRegistry[K, V]) Register(key K, value V) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.entries[key]; exists {
		return ErrDuplicateKey
	}
	if r.entries == nil {
		r.entries = make(map[K]V)
	}
	r.entries[key] = value
	return nil
}

func (r *KeyedRegistry[K, V]) Lookup(key K) (V, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.entries[key]
	return value, ok
}
