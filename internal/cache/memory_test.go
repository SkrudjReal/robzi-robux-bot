package cache

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func shardKeys(n int) []string {
	keys := make([]string, 0, n)
	for i := 0; len(keys) < n; i++ {
		k := strconv.Itoa(i)
		if shardIndex(k) == 0 {
			keys = append(keys, k)
		}
	}
	return keys
}

func TestFullShardPreservesLimits(t *testing.T) {
	m := NewMemory(4096)
	keys := shardKeys(m.maxPerShard)
	for _, key := range keys {
		if ok, _, _, _ := m.AllowRate(t.Context(), key, 1, time.Hour); !ok {
			t.Fatal("initial request")
		}
	}
	for _, key := range keys {
		if ok, _, _, _ := m.AllowRate(t.Context(), key, 1, time.Hour); ok {
			t.Fatal("active limit lost at capacity")
		}
	}
}

func BenchmarkRate(b *testing.B) {
	m := NewMemory(4096)
	keys := shardKeys(m.maxPerShard)
	ctx := b.Context()
	for _, key := range keys {
		m.AllowRate(ctx, key, 1, time.Hour)
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		m.AllowRate(ctx, keys[i%len(keys)], 1, time.Hour)
		i++
	}
}

func TestBoundedItems(t *testing.T) {
	m := NewMemory(4096)
	for _, key := range shardKeys(2 * m.maxPerShard) {
		m.Set(t.Context(), key, []byte("hello"), 0)
	}
	if n := len(m.shards[0].items); n > m.maxPerShard {
		t.Fatalf("unbounded shard: %d", n)
	}
}

func TestRateOverflowAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMemory(4096)
		keys := shardKeys(m.maxPerShard + 1)
		for i, k := range keys[:m.maxPerShard] {
			window := time.Minute
			if i == 0 {
				window = time.Second
			}
			m.AllowRate(t.Context(), k, 1, window)
		}
		extra := keys[m.maxPerShard]
		if ok, _, retry, err := m.AllowRate(t.Context(), extra, 1, time.Minute); ok || err != nil || retry != time.Second {
			t.Fatal("overflow retry", ok, retry, err)
		}
		time.Sleep(time.Second)
		if ok, _, _, _ := m.AllowRate(t.Context(), extra, 1, time.Minute); !ok {
			t.Fatal("expired slot not reused")
		}
		if ok, _, _, _ := m.AllowRate(t.Context(), keys[1], 1, time.Minute); ok {
			t.Fatal("active key reset")
		}
	})
}

func TestCacheOwnsData(t *testing.T) {
	m := NewMemory(4096)
	data := []byte("hello")
	m.Set(t.Context(), "a", data, 0)
	clear(data)
	got, ok, _ := m.Get(t.Context(), "a")
	if !ok || string(got) != "hello" {
		t.Fatal("borrowed input")
	}
	clear(got)
	got, _, _ = m.Get(t.Context(), "a")
	if string(got) != "hello" {
		t.Fatal("shared writable data")
	}
}

func TestConcurrentRateLimit(t *testing.T) {
	const requests, limit = 64, 7
	m := NewMemory(4096)
	start := make(chan struct{})
	results := make(chan bool, requests)
	for range requests {
		go func() {
			<-start
			ok, _, _, _ := m.AllowRate(t.Context(), "shared", limit, time.Minute)
			results <- ok
		}()
	}
	close(start)
	accepted := 0
	for range requests {
		if <-results {
			accepted++
		}
	}
	if accepted != limit {
		t.Fatalf("accepted %d, want %d", accepted, limit)
	}
}

func TestRateTemporaryKey(t *testing.T) {
	const key = "a-long-account-name:message:123456789012"
	for _, store := range []Store{NewMemory(4096), struct{ Store }{NewMemory(4096)}} {
		buf := []byte(key)
		if ok, left, _, err := AllowRateBytes(t.Context(), store, buf, 2, time.Minute); err != nil || !ok || left != 1 {
			t.Fatal(ok, left, err)
		}
		clear(buf)
		if ok, left, _, err := store.AllowRate(t.Context(), key, 2, time.Minute); err != nil || !ok || left != 0 {
			t.Fatal(ok, left, err)
		}
		if ok, _, retry, err := AllowRateBytes(t.Context(), store, []byte(key), 2, time.Minute); err != nil || ok || retry <= 0 {
			t.Fatal(ok, retry, err)
		}
	}
}
