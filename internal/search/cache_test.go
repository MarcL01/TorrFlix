package search

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/prowlarr"
)

func TestCacheKey(t *testing.T) {
	a := cacheKey("Severance  S01", "series", []int{3, 1})
	if a != cacheKey("severance s01", "series", []int{1, 3}) {
		t.Error("case, spacing and indexer order shouldn't matter")
	}
	if a == cacheKey("severance s01", "movie", []int{1, 3}) || a == cacheKey("severance s01", "series", []int{1}) {
		t.Error("another kind or indexer set is another search")
	}
}

func TestResultCacheRoundTripAndExpiry(t *testing.T) {
	c := NewResultCache(filepath.Join(t.TempDir(), "searches"))
	if _, ok := c.get("k"); ok {
		t.Fatal("empty cache hit")
	}
	at := c.put("k", []prowlarr.Result{{GUID: "g", IndexerID: 2, Title: "Show.S01E01.1080p"}})
	got, ok := c.get("k")
	if !ok || len(got.Results) != 1 || got.Results[0].GUID != "g" || !got.At.Equal(at) {
		t.Fatalf("got %+v %v", got, ok)
	}
	// An answer older than cacheMaxAge is searched again.
	old := savedSearch{At: time.Now().Add(-cacheMaxAge - time.Hour)}
	writeSaved(t, c, "old", old)
	if _, ok := c.get("old"); ok {
		t.Error("expired search served")
	}
}

func writeSaved(t *testing.T, c *ResultCache, key string, s savedSearch) {
	t.Helper()
	b := []byte(`{"at":"` + s.At.UTC().Format(time.RFC3339Nano) + `","results":[]}`)
	if err := os.WriteFile(c.path(key), b, 0o600); err != nil {
		t.Fatal(err)
	}
}
