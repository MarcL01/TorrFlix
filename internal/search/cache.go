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

	"github.com/torrflix/torrflix/internal/dto"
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
	cacheMaxAge = 30 * 24 * time.Hour // older answers are searched again
	// partialMaxAge is how long an answer some indexer failed (or was still
	// searching for) is served before it is searched again.
	partialMaxAge = 10 * time.Minute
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
	At time.Time `json:"at"`
	// Started is when the search that found these began: an older search
	// finishing late doesn't overwrite a newer one's answer.
	Started time.Time `json:"started,omitempty"`
	// Expires ends a partial answer early (see partialMaxAge).
	Expires time.Time         `json:"expires,omitempty"`
	Results []prowlarr.Result `json:"results"`
	// Errors are the indexers that gave nothing (and why), shown again with
	// the saved answer.
	Errors []dto.IndexerError `json:"errors,omitempty"`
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

// get reads the saved answer under key. A partial answer past its Expires is
// a miss unless stale is set (a search that must not ask Prowlarr).
func (c *ResultCache) get(key string, stale bool) (savedSearch, bool) {
	s, ok := c.read(key)
	if !ok || time.Since(s.At) > cacheMaxAge || (!stale && !s.Expires.IsZero() && time.Now().After(s.Expires)) {
		return savedSearch{}, false
	}
	return s, true
}

func (c *ResultCache) read(key string) (savedSearch, bool) {
	var s savedSearch
	b, err := os.ReadFile(c.path(key))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return savedSearch{}, false
	}
	return s, true
}

// put saves the answer of the search begun at started, with the indexers
// that gave nothing (errs: the answer is partial and expires sooner). An
// answer saved by a search begun later is kept. It returns the answer's time.
func (c *ResultCache) put(key string, started time.Time, res []prowlarr.Result, errs []dto.IndexerError) time.Time {
	s := savedSearch{At: time.Now().UTC(), Started: started.UTC(), Results: res, Errors: errs}
	if s.Results == nil {
		s.Results = []prowlarr.Result{}
	}
	if len(errs) > 0 {
		s.Expires = s.At.Add(partialMaxAge)
	}
	b, err := json.Marshal(s)
	if err != nil {
		return s.At
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.read(key); ok && old.Started.After(s.Started) {
		return s.At // a newer search's answer is already saved
	}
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
