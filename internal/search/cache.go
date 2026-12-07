package search

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/torrflix/torrflix/internal/prowlarr"
)

// Source says whether a search may answer from saved results.
type Source string

const (
	SourceAuto    Source = "auto"    // saved results if there are any, else ask Prowlarr
	SourceCache   Source = "cache"   // saved results only; never ask Prowlarr
	SourceRefresh Source = "refresh" // always ask Prowlarr (and save the answer)
)

const (
	cacheMaxAge   = 30 * 24 * time.Hour // older answers are searched again
	cacheMaxFiles = 1000
)

// ResultCache keeps what Prowlarr answered to each query on disk, so going
// back to a title (or a search) doesn't ask every indexer again. The raw
// results are kept, not the grouped page: grouping and the library state are
// redone on every read, so they stay current.
type ResultCache struct {
	dir string
	mu  sync.Mutex
}

// NewResultCache keeps saved searches in dir.
func NewResultCache(dir string) *ResultCache { return &ResultCache{dir: dir} }

type savedSearch struct {
	At      time.Time         `json:"at"`
	Results []prowlarr.Result `json:"results"`
}

// cacheKey names one question to Prowlarr: the words, the kind of search and
// the indexers asked (so changing the indexer selection asks afresh).
func cacheKey(query, kind string, indexers []int) string {
	ids := slices.Clone(indexers)
	sort.Ints(ids)
	q := strings.Join(strings.Fields(strings.ToLower(query)), " ")
	sum := sha256.Sum256(fmt.Appendf(nil, "v1|%s|%s|%v", kind, q, ids))
	return hex.EncodeToString(sum[:16])
}

func (c *ResultCache) path(key string) string { return filepath.Join(c.dir, key+".json") }

func (c *ResultCache) get(key string) (savedSearch, bool) {
	var s savedSearch
	b, err := os.ReadFile(c.path(key))
	if err != nil || json.Unmarshal(b, &s) != nil || time.Since(s.At) > cacheMaxAge {
		return savedSearch{}, false
	}
	return s, true
}

func (c *ResultCache) put(key string, res []prowlarr.Result) time.Time {
	s := savedSearch{At: time.Now().UTC(), Results: res}
	if s.Results == nil {
		s.Results = []prowlarr.Result{}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return s.At
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return s.At
	}
	tmp := c.path(key) + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, c.path(key))
	}
	c.prune()
	return s.At
}

// prune drops the oldest saved searches past cacheMaxFiles, and any expired.
func (c *ResultCache) prune() {
	ents, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		mod  time.Time
	}
	var files []file
	for _, e := range ents {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".json") {
			if time.Since(info.ModTime()) > cacheMaxAge {
				_ = os.Remove(filepath.Join(c.dir, e.Name()))
				continue
			}
			files = append(files, file{e.Name(), info.ModTime()})
		}
	}
	if len(files) <= cacheMaxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files[:len(files)-cacheMaxFiles] {
		_ = os.Remove(filepath.Join(c.dir, f.name))
	}
}
