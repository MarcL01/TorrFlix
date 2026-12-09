package search

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/dto"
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
	if _, ok := c.get("k", false); ok {
		t.Fatal("empty cache hit")
	}
	at := c.put("k", time.Now(), []prowlarr.Result{{GUID: "g", IndexerID: 2, Title: "Show.S01E01.1080p"}}, nil)
	got, ok := c.get("k", false)
	if !ok || len(got.Results) != 1 || got.Results[0].GUID != "g" || !got.At.Equal(at) || !got.Expires.IsZero() {
		t.Fatalf("got %+v %v", got, ok)
	}
	// An answer older than cacheMaxAge is searched again.
	old := savedSearch{At: time.Now().Add(-cacheMaxAge - time.Hour)}
	writeSaved(t, c, "old", old)
	if _, ok := c.get("old", true); ok {
		t.Error("expired search served")
	}
}

func TestResultCachePartialAnswers(t *testing.T) {
	c := NewResultCache(filepath.Join(t.TempDir(), "searches"))
	errs := []dto.IndexerError{{Indexer: "Slow", Error: "no answer within 1m30s"}}
	c.put("k", time.Now(), []prowlarr.Result{{GUID: "g"}}, errs)
	got, ok := c.get("k", false)
	if !ok || len(got.Errors) != 1 || got.Errors[0].Indexer != "Slow" {
		t.Fatalf("the indexer errors should come back with the saved answer: %+v %v", got, ok)
	}
	if d := time.Until(got.Expires); d <= 0 || d > partialMaxAge {
		t.Fatalf("a partial answer should expire within %s, expires in %s", partialMaxAge, d)
	}

	// Past its expiry it is searched again, unless Prowlarr may not be asked.
	got.Expires = time.Now().Add(-time.Second)
	b, _ := json.Marshal(got)
	if err := os.WriteFile(c.path("k"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.get("k", false); ok {
		t.Error("an expired partial answer was served")
	}
	if s, ok := c.get("k", true); !ok || len(s.Errors) != 1 {
		t.Error("a cache-only search should still see the partial answer")
	}
}

func TestResultCacheKeepsTheNewerSearch(t *testing.T) {
	c := NewResultCache(filepath.Join(t.TempDir(), "searches"))
	older, newer := time.Now().Add(-time.Minute), time.Now()
	c.put("k", newer, []prowlarr.Result{{GUID: "fresh"}}, nil)
	// The older search's straggler comes in after the refresh was saved.
	c.put("k", older, []prowlarr.Result{{GUID: "stale"}}, nil)
	if got, _ := c.get("k", false); len(got.Results) != 1 || got.Results[0].GUID != "fresh" {
		t.Fatalf("a late answer from an older search overwrote a newer one: %+v", got.Results)
	}
	// The same search completing (its stragglers in) does overwrite.
	c.put("k", newer, []prowlarr.Result{{GUID: "fresh"}, {GUID: "straggler"}}, nil)
	if got, _ := c.get("k", false); len(got.Results) != 2 {
		t.Fatalf("the search's whole answer wasn't saved: %+v", got.Results)
	}
}

func writeSaved(t *testing.T, c *ResultCache, key string, s savedSearch) {
	t.Helper()
	b := []byte(`{"at":"` + s.At.UTC().Format(time.RFC3339Nano) + `","results":[]}`)
	if err := os.WriteFile(c.path(key), b, 0o600); err != nil {
		t.Fatal(err)
	}
}
