package meta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/torrflix/torrflix/internal/db"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/release"
	"github.com/torrflix/torrflix/internal/settings"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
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
	s := New(d.Client, settings.New(d.Client), "test", t.TempDir())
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
