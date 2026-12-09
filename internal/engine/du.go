package engine

import (
	"io/fs"
	"path/filepath"
	"sync"
	"time"
)

// diskUsage is the space the files under root take on disk. Torrent data is
// written piece by piece into sparse files, so it counts allocated blocks
// where the OS reports them, not file lengths.
func diskUsage(root string) int64 {
	var n int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			n += allocated(info)
		}
		return nil
	})
	return n
}

// usageCache remembers a diskUsage result for a short while: the Downloads
// page asks often and a big cache takes a moment to walk.
type usageCache struct {
	mu sync.Mutex
	at time.Time
	n  int64
}

func (c *usageCache) get(root string, maxAge time.Duration) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) > maxAge {
		c.n, c.at = diskUsage(root), time.Now()
	}
	return c.n
}

// reset makes the next get measure again (after deleting from the folder).
func (c *usageCache) reset() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// sizeCache remembers the disk usage of single folders for a while, so the
// eviction check (every 20 s) doesn't walk the whole cache each time.
type sizeCache struct {
	mu sync.Mutex
	m  map[string]sizeEntry
}

type sizeEntry struct {
	n  int64
	at time.Time
}

// get is the disk usage of dir, measured at most maxAge ago. The walk happens
// without the lock held.
func (c *sizeCache) get(dir string, maxAge time.Duration) int64 {
	c.mu.Lock()
	en, ok := c.m[dir]
	c.mu.Unlock()
	if ok && time.Since(en.at) <= maxAge {
		return en.n
	}
	n := diskUsage(dir)
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]sizeEntry{}
	}
	c.m[dir] = sizeEntry{n, time.Now()}
	c.mu.Unlock()
	return n
}

// forget drops what is known of dir (after deleting it).
func (c *sizeCache) forget(dir string) {
	c.mu.Lock()
	delete(c.m, dir)
	c.mu.Unlock()
}

// retain forgets every folder not in keep.
func (c *sizeCache) retain(keep map[string]bool) {
	c.mu.Lock()
	for d := range c.m {
		if !keep[d] {
			delete(c.m, d)
		}
	}
	c.mu.Unlock()
}
