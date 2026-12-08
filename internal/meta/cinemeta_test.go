package meta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
)

func cinemetaService(t *testing.T, routes map[string]string) *Service {
	t.Helper()
	d, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for prefix, body := range routes {
			if strings.HasPrefix(strings.ToLower(r.URL.Path), prefix) { // Cinemeta search ignores case
				w.Write([]byte(body))
				return
			}
		}
		w.Write([]byte(`{"metas":[]}`))
	}))
	t.Cleanup(srv.Close)
	s := New(d, settings.New(d), "test", t.TempDir())
	s.CinemetaBase = srv.URL
	return s
}

const trailerMeta = `{"id":"tt1","imdb_id":"tt1","type":"movie","name":"Film","releaseInfo":"2021",
	"trailers":[{"source":"tease","type":"Teaser"},{"source":"main","type":"Trailer"}],
	"trailerStreams":[{"title":"Film","ytId":"main"},{"title":"Film","ytId":"extra"}]}`

func TestCinemetaTrailers(t *testing.T) {
	s := cinemetaService(t, map[string]string{
		"/catalog/movie/top": `{"metas":[` + trailerMeta + `]}`,
		"/meta/movie/tt1":    `{"meta":` + trailerMeta + `}`,
	})
	ctx := context.Background()
	items, err := s.Catalog(ctx, "movie", "")
	if err != nil || len(items) != 1 {
		t.Fatalf("catalog: %v %v", items, err)
	}
	if items[0].Trailer != "main" {
		t.Fatalf("catalog trailer %q; want the proper trailer, not the teaser", items[0].Trailer)
	}
	d, err := s.Detail(ctx, "movie", "tt1")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tr := range d.Trailers {
		ids = append(ids, tr.YoutubeID)
	}
	if !slices.Equal(ids, []string{"main", "tease", "extra"}) {
		t.Fatalf("detail trailers %v", ids)
	}
}

func TestSuggestRanksWhatWasTypedFirst(t *testing.T) {
	s := cinemetaService(t, map[string]string{
		"/catalog/movie/top/search=severance": `{"metas":[
			{"imdb_id":"tt10","type":"movie","name":"The Severance Files","releaseInfo":"2019"},
			{"imdb_id":"tt11","type":"movie","name":"Severance Pay","releaseInfo":"2006"}]}`,
		"/catalog/series/top/search=severance": `{"metas":[
			{"imdb_id":"tt20","type":"series","name":"Severance","releaseInfo":"2022"},
			{"imdb_id":"tt10","type":"series","name":"The Severance Files","releaseInfo":"2019"}]}`,
	})
	items, err := s.Suggest(context.Background(), "Severance", "all", 8)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Name)
	}
	want := []string{"Severance", "Severance Pay", "The Severance Files"}
	if !slices.Equal(got, want) {
		t.Fatalf("suggestions %v; want %v (exact, then prefix, then the rest; no duplicates)", got, want)
	}
	if items, _ := s.Suggest(context.Background(), "Severance", "all", 2); len(items) != 2 {
		t.Fatalf("limit ignored: %d", len(items))
	}
	if items, _ := s.Suggest(context.Background(), "Severance", "series", 8); len(items) != 2 || items[0].Type != "series" {
		t.Fatalf("series only: %+v", items)
	}
}
