package kubernetes

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

const (
	cacheTTL = 30 * time.Second

	maxCacheEntries = 1024
)

type resultCache struct {
	mu    sync.Mutex
	items map[string]cacheEntry
}

type cacheEntry struct {
	value   any
	expires time.Time
}

var globalCache = &resultCache{items: map[string]cacheEntry{}}

// Entries were only ever read past, never removed: an expired key returned a
// miss and then sat there. Keys carry filters and scope, so the set of them is
// open-ended, and a long-lived process accumulated every combination anyone
// had ever queried along with the results.
func (c *resultCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		delete(c.items, key)
		return nil, false
	}
	return e.value, true
}

func (c *resultCache) set(key string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// A write is the only moment this map is known to be growing, so it is
	// also where expired entries are swept. The cap is the backstop for the
	// case the sweep cannot help with -- many distinct keys all still live --
	// and clearing is chosen over evicting one victim because entries last
	// thirty seconds: the cost is a brief loss of caching, not of data.
	if len(c.items) >= maxCacheEntries {
		now := time.Now()
		for k, e := range c.items {
			if now.After(e.expires) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= maxCacheEntries {
			clear(c.items)
		}
	}
	c.items[key] = cacheEntry{value: value, expires: time.Now().Add(cacheTTL)}
}

func makeCacheKey(parts ...string) string {
	encoded, _ := json.Marshal(parts)
	sum := md5.Sum(encoded)
	return hex.EncodeToString(sum[:])
}
