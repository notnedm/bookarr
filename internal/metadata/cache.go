package metadata

import (
	"container/list"
	"sync"
	"time"
)

// cache is an LRU of raw response bodies bounded by entry count, total size and
// age.
type cache struct {
	mu         sync.Mutex
	entries    map[string]*list.Element
	order      list.List // front is most recently used
	size       int
	maxEntries int
	maxBytes   int
	ttl        time.Duration
}

type cacheEntry struct {
	key     string
	data    []byte
	expires time.Time
}

func newCache(maxEntries, maxBytes int, ttl time.Duration) *cache {
	return &cache{
		entries:    make(map[string]*list.Element),
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ttl:        ttl,
	}
}

// get returns the cached body; callers must not modify it.
func (c *cache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*cacheEntry)
	if time.Now().After(e.expires) {
		c.remove(el)
		return nil, false
	}
	c.order.MoveToFront(el)
	return e.data, true
}

func (c *cache) put(key string, data []byte) {
	n := len(key) + len(data)
	if n > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.remove(el)
	}
	c.entries[key] = c.order.PushFront(&cacheEntry{key, data, time.Now().Add(c.ttl)})
	c.size += n
	for c.order.Len() > c.maxEntries || c.size > c.maxBytes {
		c.remove(c.order.Back())
	}
}

func (c *cache) remove(el *list.Element) {
	e := c.order.Remove(el).(*cacheEntry)
	delete(c.entries, e.key)
	c.size -= len(e.key) + len(e.data)
}

func (c *cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	c.order.Init()
	c.size = 0
}
