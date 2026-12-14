package cache

import (
	"context"
	"sync"
	"time"
)

const numShards = 64

type entry struct {
	data      []byte
	expiresAt int64
}

type rateBucket struct {
	count     int
	expiresAt int64
}

type shard struct {
	mu         sync.Mutex
	items      map[string]entry
	rates      map[string]*rateBucket
	nextExpiry int64
	_          [32]byte // pad to avoid cache-line false sharing across CPU cores
}

// MemoryStore is a 64-shard, lock-partitioned, bounded in-memory cache and TTL
// rate limiter optimized for high-concurrency multi-core dispatch.
type MemoryStore struct {
	maxPerShard int
	shards      [numShards]shard
}

func NewMemory(maxSize int) *MemoryStore {
	if maxSize <= 0 {
		maxSize = 16384
	}
	per := maxSize / numShards
	if per < 64 {
		per = 64
	}
	m := &MemoryStore{maxPerShard: per}
	for i := range m.shards {
		m.shards[i].items = make(map[string]entry)
		m.shards[i].rates = make(map[string]*rateBucket)
	}
	return m
}

func shardIndex[K string | []byte](key K) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(key); i++ {
		h ^= uint64(key[i])
		h *= 1099511628211
	}
	return h & (numShards - 1)
}

func (m *MemoryStore) AllowRate(_ context.Context, key string, limit int, window time.Duration) (bool, int, time.Duration, error) {
	return m.allowRate([]byte(key), limit, window)
}

// AllowRateBytes accepts a temporary formatted key. Only new in-memory
// entries need to retain a copy. Other stores use their normal string API.
func AllowRateBytes(ctx context.Context, store Store, key []byte, limit int, window time.Duration) (bool, int, time.Duration, error) {
	if m, ok := store.(*MemoryStore); ok {
		return m.allowRate(key, limit, window)
	}
	return store.AllowRate(ctx, string(key), limit, window)
}

func (m *MemoryStore) allowRate(key []byte, limit int, window time.Duration) (bool, int, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return true, 0, 0, nil
	}
	now := time.Now().UnixNano()
	s := &m.shards[shardIndex(key)]
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.rates[string(key)]
	if !ok || now >= b.expiresAt {
		// Never erase active windows to admit a new key. At capacity,
		// scan only when at least one window could have expired.
		if !ok && len(s.rates) >= m.maxPerShard {
			if now >= s.nextExpiry {
				s.nextExpiry = 0
				for k, v := range s.rates {
					if now >= v.expiresAt {
						delete(s.rates, k)
					} else if s.nextExpiry == 0 || v.expiresAt < s.nextExpiry {
						s.nextExpiry = v.expiresAt
					}
				}
			}
			if len(s.rates) >= m.maxPerShard {
				return false, 0, time.Duration(s.nextExpiry - now), nil
			}
		}
		until := now + window.Nanoseconds()
		if s.nextExpiry == 0 || until < s.nextExpiry {
			s.nextExpiry = until
		}
		if !ok {
			b = new(rateBucket)
			s.rates[string(key)] = b
		}
		*b = rateBucket{count: 1, expiresAt: until}
		return true, limit - 1, 0, nil
	}
	if b.count >= limit {
		return false, 0, time.Duration(b.expiresAt - now), nil
	}
	b.count++
	return true, limit - b.count, 0, nil
}

func (m *MemoryStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	now := time.Now().UnixNano()
	s := &m.shards[shardIndex(key)]
	s.mu.Lock()
	it, ok := s.items[key]
	if !ok || (it.expiresAt != 0 && now >= it.expiresAt) {
		delete(s.items, key)
		s.mu.Unlock()
		return nil, false, nil
	}
	s.mu.Unlock()
	// Stored slices are immutable. Copy without holding the shard lock.
	return append([]byte(nil), it.data...), true, nil
}

func (m *MemoryStore) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	data := append([]byte(nil), value...)
	s := &m.shards[shardIndex(key)]
	s.mu.Lock()
	now := time.Now().UnixNano()
	var exp int64
	if ttl > 0 {
		exp = now + ttl.Nanoseconds()
	}
	if len(s.items) >= m.maxPerShard {
		if _, exists := s.items[key]; !exists {
			// Prefer expired entries. When all are active, evict one
			// cache item rather than allowing permanent unbounded growth.
			for k, it := range s.items {
				if it.expiresAt != 0 && now >= it.expiresAt {
					delete(s.items, k)
				}
			}
			if len(s.items) >= m.maxPerShard {
				for k := range s.items {
					delete(s.items, k)
					break
				}
			}
		}
	}
	s.items[key] = entry{data: data, expiresAt: exp}
	s.mu.Unlock()
	return nil
}

func (m *MemoryStore) Delete(_ context.Context, key string) error {
	s := &m.shards[shardIndex(key)]
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
	return nil
}

func (m *MemoryStore) Ping(context.Context) error { return nil }
func (m *MemoryStore) Close() error               { return nil }
