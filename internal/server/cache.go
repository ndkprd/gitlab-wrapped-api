package server

import (
	"sync"
	"time"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/stats"
)

// cache keeps computed stats for a TTL and shares one in-flight fetch per key.
type cache struct {
	ttl      time.Duration
	mu       sync.Mutex
	entries  map[string]cacheEntry
	inflight map[string]*fetchCall
}

type cacheEntry struct {
	stats   stats.Stats
	expires time.Time
}

type fetchCall struct {
	done  chan struct{}
	stats stats.Stats
	err   error
}

func newCache(ttl time.Duration) *cache {
	return &cache{ttl: ttl, entries: map[string]cacheEntry{}, inflight: map[string]*fetchCall{}}
}

// get returns the cached stats for key, or runs fetch once for all concurrent callers.
// hit reports whether the value came from the cache. Errors are not cached.
func (c *cache) get(key string, fetch func() (stats.Stats, error)) (result stats.Stats, hit bool, err error) {
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok && time.Now().Before(entry.expires) {
		c.mu.Unlock()
		return entry.stats, true, nil
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.stats, false, call.err
	}
	call := &fetchCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	call.stats, call.err = fetch()

	c.mu.Lock()
	delete(c.inflight, key)
	if call.err == nil {
		c.storeLocked(key, call.stats)
	}
	c.mu.Unlock()
	close(call.done)
	return call.stats, false, call.err
}

// storeLocked saves an entry and drops expired ones, so memory holds at most one TTL of users.
func (c *cache) storeLocked(key string, value stats.Stats) {
	now := time.Now()
	for k, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = cacheEntry{stats: value, expires: now.Add(c.ttl)}
}
