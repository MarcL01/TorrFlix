package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/prowlarr"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
)

// fakeProwlarr answers each indexer's search with answer(indexer, query),
// counting the searches per indexer.
type fakeProwlarr struct {
	mu     sync.Mutex
	asked  map[int]int
	answer func(ctx context.Context, indexer int, query string) (int, []prowlarr.Result)
}

func (f *fakeProwlarr) count(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[id]
}

// newSearchService is a Service with indexers 1..n, a fake Prowlarr and a
// fake Cinemeta serving metas (path → body).
func newSearchService(t *testing.T, n int, fp *fakeProwlarr, metas map[string]string) *Service {
	t.Helper()
	d, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	fp.asked = map[int]int{}
	pr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("indexerIds"))
		fp.mu.Lock()
		fp.asked[id]++
		fp.mu.Unlock()
		status, res := fp.answer(r.Context(), id, r.URL.Query().Get("query"))
		if status != 200 {
			http.Error(w, "indexer failed", status)
			return
		}
		for i := range res {
			res[i].IndexerID = id
		}
		json.NewEncoder(w).Encode(res)
	}))
	t.Cleanup(pr.Close)
	cm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := metas[r.URL.Path]; ok {
			w.Write([]byte(body))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/catalog/") {
			w.Write([]byte(`{"metas":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(cm.Close)

	st := settings.New(d)
	if err := st.SetProwlarr(context.Background(), settings.ProwlarrSettings{URL: pr.URL, APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= n; id++ {
		if err := d.Indexers.Put(&store.Indexer{ProwlarrID: id, Name: fmt.Sprint("ix", id), Protocol: "torrent", EnabledInProwlarr: true, SupportsSearch: true}); err != nil {
			t.Fatal(err)
		}
	}
	m := meta.New(d, st, "test", t.TempDir())
	m.CinemetaBase = cm.URL
	s := New(d, st, m, nil, "test")
	s.Cache = NewResultCache(filepath.Join(t.TempDir(), "searches"))
	return s
}

func seeded(n int) *int { return &n }

func TestPartialSearchKeepsItsErrorsAndExpires(t *testing.T) {
	fp := &fakeProwlarr{answer: func(_ context.Context, id int, _ string) (int, []prowlarr.Result) {
		if id == 2 {
			return 500, nil
		}
		return 200, []prowlarr.Result{{GUID: "g1", Title: "Dune.2021.1080p.WEB-DL.x264-A", Seeders: seeded(5), InfoHash: strings.Repeat("a", 40)}}
	}}
	s := newSearchService(t, 2, fp, nil)
	ctx := context.Background()
	_, got, err := s.rawSearch(ctx, "dune", "movie", nil, SourceAuto)
	if err != nil || len(got.Errors) != 1 || got.Errors[0].Indexer != "ix2" {
		t.Fatalf("first answer: %+v %v", got, err)
	}
	// Shown again from the saved answer: still says which indexer failed.
	cands, again, err := s.rawSearch(ctx, "dune", "movie", nil, SourceAuto)
	if err != nil || !again.Cached || len(again.Errors) != 1 || len(cands) != 1 {
		t.Fatalf("saved answer: %+v %d %v", again, len(cands), err)
	}
	if fp.count(1) != 1 || fp.count(2) != 1 {
		t.Fatalf("asked %v", fp.asked)
	}
	saved, _ := s.Cache.get(cacheKey("dune", "movie", []int{1, 2}), false)
	if saved.Expires.IsZero() || time.Until(saved.Expires) > partialMaxAge {
		t.Fatalf("a partial answer should be kept only %s: %+v", partialMaxAge, saved.Expires)
	}
}

func TestStragglerIsJoinedNotAskedAgain(t *testing.T) {
	shortWaits(t, 5*time.Second, 50*time.Millisecond)
	release := make(chan struct{})
	fp := &fakeProwlarr{answer: func(ctx context.Context, id int, _ string) (int, []prowlarr.Result) {
		if id == 2 {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return 200, []prowlarr.Result{{GUID: "late", Title: "Dune.2021.2160p.BluRay.x265-B", Seeders: seeded(50), InfoHash: strings.Repeat("b", 40)}}
		}
		return 200, []prowlarr.Result{{GUID: "g1", Title: "Dune.2021.1080p.WEB-DL.x264-A", Seeders: seeded(5), InfoHash: strings.Repeat("a", 40)}}
	}}
	s := newSearchService(t, 2, fp, nil)
	ctx := context.Background()
	for range 3 { // the page refreshed while indexer 2 is still searching
		_, got, err := s.rawSearch(ctx, "dune", "movie", nil, SourceRefresh)
		if err != nil || len(got.Errors) != 1 || !strings.Contains(got.Errors[0].Error, "still searching") {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if fp.count(1) != 3 || fp.count(2) != 1 {
		t.Fatalf("asked %v: the straggler should be asked once", fp.asked)
	}
	close(release)
	key := cacheKey("dune", "movie", []int{1, 2})
	deadline := time.Now().Add(3 * time.Second)
	for {
		if saved, ok := s.Cache.get(key, false); ok && len(saved.Results) == 2 && len(saved.Errors) == 0 && saved.Expires.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			saved, _ := s.Cache.get(key, true)
			t.Fatalf("the whole answer was never saved: %+v", saved)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCandidatesMergeDuplicates(t *testing.T) {
	s := New(nil, nil, nil, nil, "test")
	hex := "c12fe1c06bba254a9dc9f519b335aa7c1367a88a"
	b32 := "YEX6DQDLXISUVHOJ6UM3GNNKPQJWPKEK"
	cands := s.candidates([]prowlarr.Result{
		{GUID: "a", IndexerID: 1, Title: "Dune.2021.1080p.WEB-DL.x264-A", Seeders: seeded(10), IMDbID: 1160419, InfoHash: strings.ToUpper(hex)},
		{GUID: "b", IndexerID: 2, Title: "Dune 2021 1080p", Seeders: seeded(50), MagnetURL: "magnet:?xt=urn:btih:" + b32},
		{GUID: "c", IndexerID: 3, Title: "Dune.2021.720p", Seeders: seeded(1), MagnetURL: "magnet:?xt=urn:btih:" + strings.Repeat("d", 40)},
	})
	if len(cands) != 2 {
		t.Fatalf("want the hex and base32 copies merged: %d candidates", len(cands))
	}
	c := cands[0]
	if c.Release.GUID != "b" || c.Release.Seeders != 50 {
		t.Fatalf("the better-seeded copy should win: %+v", c.Release)
	}
	if c.IMDbID != "tt1160419" || c.Release.InfoHash != hex || c.Release.Quality.Source != "WEB-DL" || c.Release.Quality.Codec != "H.264" {
		t.Fatalf("what the winner lacked should come from the other copy: %+v %s", c.Release, c.IMDbID)
	}
	if cands[1].Release.InfoHash != strings.Repeat("d", 40) || !cands[1].Release.HasMagnet {
		t.Fatalf("hash from the magnet: %+v", cands[1].Release)
	}
	for _, g := range []string{"a", "b", "c"} {
		if _, ok := s.Recent(map[string]int{"a": 1, "b": 2, "c": 3}[g], g); !ok {
			t.Errorf("%s not remembered for Resolve", g)
		}
	}
}

func TestRecentIsBounded(t *testing.T) {
	oldMax, oldAge := recentMax, recentMaxAge
	recentMax, recentMaxAge = 5, time.Hour
	t.Cleanup(func() { recentMax, recentMaxAge = oldMax, oldAge })
	s := New(nil, nil, nil, nil, "test")
	s.recent["0|ancient"] = recentEntry{prowlarr.Result{GUID: "ancient"}, time.Now().Add(-2 * time.Hour)}
	var res []prowlarr.Result
	for i := range 4 {
		res = append(res, prowlarr.Result{GUID: fmt.Sprint("old", i), IndexerID: 1})
	}
	s.remember(res)
	if _, ok := s.Recent(0, "ancient"); ok {
		t.Error("an entry past recentMaxAge was kept")
	}
	time.Sleep(5 * time.Millisecond)
	res = nil
	for i := range 3 {
		res = append(res, prowlarr.Result{GUID: fmt.Sprint("new", i), IndexerID: 1})
	}
	s.remember(res)
	if len(s.recent) != 5 {
		t.Fatalf("%d remembered; the cap is 5", len(s.recent))
	}
	for i := range 3 {
		if _, ok := s.Recent(1, fmt.Sprint("new", i)); !ok {
			t.Errorf("new%d dropped before older entries", i)
		}
	}
}

func TestTitleReleasesKeepsWhatThePageShows(t *testing.T) {
	results := map[string][]prowlarr.Result{
		"1917 2019": {
			{GUID: "m1", Title: "1917.2019.1080p.BluRay.x264-GRP", Seeders: seeded(40), InfoHash: strings.Repeat("1", 40)},
			{GUID: "m2", Title: "1917.1080p.WEB-DL.H.264-GRP", Seeders: seeded(20), InfoHash: strings.Repeat("2", 40)},
			{GUID: "m3", Title: "1916.2019.1080p.WEB-DL-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("3", 40)},
		},
		"The Office S02": {
			{GUID: "s1", Title: "The.Office.US.S02E01.720p.WEB.h264-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("4", 40)},
			{GUID: "s2", Title: "The.Office.US.S01-S03.1080p.WEB-DL-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("5", 40)},
			{GUID: "s3", Title: "The.Office.US.Complete.Series.1080p.BluRay.x264-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("6", 40)},
			{GUID: "s4", Title: "The.Office.US.S04.1080p.WEB-DL-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("7", 40)},
			{GUID: "s5", Title: "The.Office.UK.S01-S02.720p.BluRay-GRP", Seeders: seeded(9), InfoHash: strings.Repeat("8", 40), IMDbID: 290978},
		},
	}
	fp := &fakeProwlarr{answer: func(_ context.Context, _ int, q string) (int, []prowlarr.Result) {
		return 200, append([]prowlarr.Result(nil), results[q]...)
	}}
	s := newSearchService(t, 1, fp, map[string]string{
		"/meta/movie/tt8579674.json":  `{"meta":{"id":"tt8579674","type":"movie","name":"1917","releaseInfo":"2019"}}`,
		"/meta/series/tt0386676.json": `{"meta":{"id":"tt0386676","type":"series","name":"The Office","releaseInfo":"2005-2013"}}`,
	})
	ctx := context.Background()
	guids := func(typ, imdb string, season int) []string {
		t.Helper()
		res, err := s.TitleReleases(ctx, typ, imdb, season, 0, SourceAuto)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Titles) != 1 {
			t.Fatalf("%s: %d titles", imdb, len(res.Titles))
		}
		var out []string
		for _, r := range res.Titles[0].Releases {
			out = append(out, r.GUID)
		}
		slices.Sort(out)
		return out
	}
	if got := strings.Join(guids("movie", "tt8579674", 0), ","); got != "m1,m2" {
		t.Errorf("1917: %s", got)
	}
	// Season 2: its episodes, the S01-S03 pack and the complete series; not
	// season 4, nor the UK show's pack (another IMDb id).
	if got := strings.Join(guids("series", "tt0386676", 2), ","); got != "s1,s2,s3" {
		t.Errorf("The Office S02: %s", got)
	}
}
