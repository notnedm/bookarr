// Package audio reads the duration and chapter marks of audiobook files. Only
// headers and index tables are read, never the audio itself.
package audio

import (
	"cmp"
	"container/list"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// MinChapter is the shortest span, in seconds, that counts as a chapter.
// Anything shorter is a marker spilling over a file boundary.
const MinChapter = 1.0

// Chapter is one chapter mark inside a file, in seconds from its start.
type Chapter struct {
	Title string
	Start float64
	End   float64
}

// Info describes one audio file. Duration is 0 when it cannot be told from the
// headers; Chapters is empty when the file carries none.
type Info struct {
	Duration float64
	Chapters []Chapter
}

const (
	maxChapters = 2000
	cacheSize   = 512
)

// Probe returns the duration and chapters of the file at path. Results are
// cached by path, size and modification time. The result is shared: callers
// must not modify it. A file in an unknown or damaged format yields what could
// be read, not an error.
func Probe(path string) (Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	key := cacheKey{path, st.Size(), st.ModTime().UnixNano()}
	if info, ok := cache.get(key); ok {
		return info, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	info := probe(f, st.Size(), strings.ToLower(filepath.Ext(path)))
	cache.put(key, info)
	return info, nil
}

func probe(r io.ReaderAt, size int64, ext string) Info {
	var info Info
	switch ext {
	case ".m4b", ".m4a", ".mp4":
		info = probeMP4(r, size)
	case ".mp3":
		info = probeMP3(r, size)
	case ".flac":
		info = probeFLAC(r, size)
	case ".ogg", ".opus":
		info = probeOgg(r, size)
	case ".aac":
		info = probeAAC(r, size)
	}
	info.Chapters = tidy(info.Chapters, info.Duration)
	return info
}

// tidy orders chapters by start, drops those beyond the end or shorter than
// MinChapter (keeping the longest if all are) and makes each one end where the
// next begins.
func tidy(chapters []Chapter, duration float64) []Chapter {
	slices.SortStableFunc(chapters, func(a, b Chapter) int { return cmp.Compare(a.Start, b.Start) })
	if duration > 0 {
		chapters = slices.DeleteFunc(chapters, func(c Chapter) bool { return c.Start >= duration })
	}
	if len(chapters) == 0 {
		return chapters
	}
	setEnds(chapters, duration)
	longest := slices.MaxFunc(chapters, func(a, b Chapter) int { return cmp.Compare(a.End-a.Start, b.End-b.Start) })
	kept := chapters[:0]
	for i, c := range chapters {
		// Without a duration the length of the last chapter is unknown.
		if c.End-c.Start >= MinChapter || duration <= 0 && i == len(chapters)-1 {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		kept = append(kept, longest)
	}
	setEnds(kept, duration)
	return kept
}

func setEnds(chapters []Chapter, duration float64) {
	for i := range chapters {
		c := &chapters[i]
		switch {
		case i+1 < len(chapters):
			c.End = chapters[i+1].Start
		case duration > 0:
			c.End = duration
		case c.End < c.Start:
			c.End = c.Start
		}
	}
}

// readAt returns n bytes at off, or nil when they are not all there.
func readAt(r io.ReaderAt, off int64, n int) []byte {
	if off < 0 || n < 0 {
		return nil
	}
	b := make([]byte, n)
	if got, _ := r.ReadAt(b, off); got != n {
		return nil
	}
	return b
}

type cacheKey struct {
	path  string
	size  int64
	mtime int64
}

type cacheEntry struct {
	key  cacheKey
	info Info
}

type lru struct {
	mu    sync.Mutex
	order *list.List // of *cacheEntry, most recent first
	items map[cacheKey]*list.Element
}

var cache = &lru{order: list.New(), items: make(map[cacheKey]*list.Element, cacheSize)}

func (c *lru) get(k cacheKey) (Info, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[k]
	if !ok {
		return Info{}, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*cacheEntry).info, true
}

func (c *lru) put(k cacheKey, info Info) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[k]; ok {
		e.Value.(*cacheEntry).info = info
		c.order.MoveToFront(e)
		return
	}
	c.items[k] = c.order.PushFront(&cacheEntry{k, info})
	if c.order.Len() > cacheSize {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.items, last.Value.(*cacheEntry).key)
	}
}
