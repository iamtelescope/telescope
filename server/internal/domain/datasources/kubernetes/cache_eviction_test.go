package kubernetes

import (
	"fmt"
	"testing"
	"time"
)

// An expired entry used to be read past and left in place. Cache keys carry
// filters and scope, so the set of them is open-ended: a long-lived process
// accumulated every combination anyone had queried, results included.
func TestResultCache_ExpiredEntryIsRemoved(t *testing.T) {
	c := &resultCache{items: map[string]cacheEntry{}}
	c.items["stale"] = cacheEntry{value: "v", expires: time.Now().Add(-time.Minute)}

	if _, ok := c.get("stale"); ok {
		t.Fatal("an expired entry must be a miss")
	}
	if _, present := c.items["stale"]; present {
		t.Fatal("an expired entry must not be left behind after the miss that found it")
	}
}

func TestResultCache_LiveEntryIsKept(t *testing.T) {
	c := &resultCache{items: map[string]cacheEntry{}}
	c.set("live", "v")

	got, ok := c.get("live")
	if !ok || got != "v" {
		t.Fatalf("a live entry must still be served: got %v, %v", got, ok)
	}
}

func TestResultCache_IsBounded(t *testing.T) {
	c := &resultCache{items: map[string]cacheEntry{}}
	for i := 0; i < maxCacheEntries*2; i++ {
		c.set(fmt.Sprintf("key-%d", i), i)
	}
	if len(c.items) > maxCacheEntries {
		t.Fatalf("cache grew to %d entries, cap is %d", len(c.items), maxCacheEntries)
	}
}

// Distinct live keys cannot be swept, so the cap is what has to hold.
func TestResultCache_BoundHoldsWhenNothingHasExpired(t *testing.T) {
	c := &resultCache{items: map[string]cacheEntry{}}
	for i := 0; i < maxCacheEntries+10; i++ {
		c.items[fmt.Sprintf("live-%d", i)] = cacheEntry{value: i, expires: time.Now().Add(time.Hour)}
	}
	c.set("one-more", 1)

	if len(c.items) > maxCacheEntries {
		t.Fatalf("cache grew to %d entries with nothing expired, cap is %d", len(c.items), maxCacheEntries)
	}
	if _, ok := c.get("one-more"); !ok {
		t.Fatal("the entry being written must survive the sweep it triggered")
	}
}

// A rotated kubeconfig hashes differently, so its entries sit beside the old
// ones rather than replacing them. Without a bound, every credential the
// installation ever used stayed reachable for the life of the process.
func TestClientCache_EvictsLeastRecentlyUsed(t *testing.T) {
	clientCacheMu.Lock()
	original := clientCache
	clientCache = map[string]cachedClient{}
	clientCacheMu.Unlock()
	t.Cleanup(func() {
		clientCacheMu.Lock()
		clientCache = original
		clientCacheMu.Unlock()
	})

	now := time.Now()
	clientCacheMu.Lock()
	for i := 0; i < maxCachedClients; i++ {
		clientCache[fmt.Sprintf("hash-%d:ctx", i)] = cachedClient{
			lastUsed: now.Add(time.Duration(i) * time.Minute),
		}
	}
	evictLeastRecentlyUsedClient()
	_, oldestStillThere := clientCache["hash-0:ctx"]
	_, newestStillThere := clientCache[fmt.Sprintf("hash-%d:ctx", maxCachedClients-1)]
	size := len(clientCache)
	clientCacheMu.Unlock()

	if oldestStillThere {
		t.Fatal("the least recently used client must be the one dropped")
	}
	if !newestStillThere {
		t.Fatal("the most recently used client must be kept")
	}
	if size != maxCachedClients-1 {
		t.Fatalf("eviction must drop exactly one entry, size is %d", size)
	}
}
