package meta

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/release"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	d, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/catalog/movie/top/search=dune"):
			w.Write([]byte(`{"metas":[{"id":"tt1160419","imdb_id":"tt1160419","type":"movie","name":"Dune","releaseInfo":"2021","poster":"p"},{"id":"tt0087182","type":"movie","name":"Dune","releaseInfo":"1984"}]}`))
		case strings.HasPrefix(p, "/catalog/"):
			w.Write([]byte(`{"metas":[]}`))
		case strings.HasPrefix(p, "/meta/"):
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	s := New(d, settings.New(d), "test", t.TempDir())
	s.CinemetaBase = srv.URL
	return s
}

func cand(title string, seeders int, imdb string) Candidate {
	pi := release.Parse(title)
	q := dto.Quality{Resolution: pi.Resolution, LowQuality: pi.LowQuality}
	return Candidate{IMDbID: imdb, Parsed: pi, Release: dto.Release{GUID: title, Title: title, Seeders: seeders, HasMagnet: true, Quality: q, State: "none"}}
}

func TestGroup(t *testing.T) {
	s := newTestService(t)
	cands := []Candidate{
		cand("Dune.2021.720p.WEB-DL.x264-A", 10, ""),
		cand("Dune.2021.2160p.BluRay.x265-B", 200, ""),
		cand("Dune.2021.1080p.HDCAM.x264-C", 900, ""),
		cand("Mystery.Flick.2020.1080p.WEB-DL-D", 5, ""),
		cand("Mystery.Flick.2020.720p.WEB-DL-E", 3, ""),
		cand("Lonely.Thing.2018.1080p.WEB-DL-F", 3, ""),
		cand("Other.2019.1080p-G", 3, "tt7654321"),
	}
	titles, unmatched := s.Group(context.Background(), cands, "all")
	byKey := map[string]dto.TitleGroup{}
	for _, g := range titles {
		byKey[g.Key] = g
	}
	dune, ok := byKey["tt1160419"]
	if !ok || len(dune.Releases) != 3 || dune.Poster != "p" {
		t.Fatalf("dune group wrong: %+v", dune)
	}
	// 2160p BluRay (200 seeders) must outrank the 900-seeder CAM.
	if dune.Releases[0].GUID != "Dune.2021.2160p.BluRay.x265-B" {
		t.Fatalf("score order wrong: %v", dune.Releases[0].GUID)
	}
	if _, ok := byKey["tt7654321"]; !ok {
		t.Fatal("prowlarr imdb id group missing")
	}
	var parsed int
	for k := range byKey {
		if strings.HasPrefix(k, "t:") {
			parsed++
		}
	}
	if parsed != 1 {
		t.Fatalf("want 1 parsed-title group, got %d (%v)", parsed, titles)
	}
	if len(unmatched) != 1 || unmatched[0].GUID != "Lonely.Thing.2018.1080p.WEB-DL-F" {
		t.Fatalf("unmatched: %+v", unmatched)
	}
}

func TestGroupLooksUpEachIDOnce(t *testing.T) {
	d, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/meta/series/tt0108778.json" {
			w.Write([]byte(`{"meta":{"id":"tt0108778","type":"series","name":"Friends","releaseInfo":"1994-2004"}}`))
			return
		}
		http.NotFound(w, r) // Cinemeta knows tt0108778 only as a series
	}))
	t.Cleanup(srv.Close)
	s := New(d, settings.New(d), "test", t.TempDir())
	s.CinemetaBase = srv.URL

	// Names that read as movies: each release would ask /meta/movie first.
	var cands []Candidate
	for i := range 12 {
		cands = append(cands, cand(fmt.Sprintf("Friends.1994.1080p.BluRay.x264-G%d", i), i, "tt0108778"))
	}
	for range 2 {
		titles, _ := s.Group(context.Background(), cands, "all")
		if len(titles) != 1 || titles[0].Name != "Friends" || titles[0].Type != "series" || len(titles[0].Releases) != 12 {
			t.Fatalf("titles %+v", titles)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if asked["/meta/movie/tt0108778.json"] != 1 || asked["/meta/series/tt0108778.json"] != 1 {
		t.Fatalf("lookups %v; want each type asked once over two searches", asked)
	}
}

func TestRanked(t *testing.T) {
	got := Ranked([]Candidate{
		cand("Film.2020.720p.WEB-DL-A", 10, "tt1"),
		cand("Film.2020.2160p.BluRay-B", 50, "tt1"),
		cand("Film.2020.1080p.HDCAM-C", 900, "tt1"),
	})
	if len(got) != 3 || got[0].GUID != "Film.2020.2160p.BluRay-B" || got[2].GUID != "Film.2020.1080p.HDCAM-C" {
		t.Fatalf("%v", got)
	}
}
