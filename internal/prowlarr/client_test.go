package prowlarr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
)

func fake(t *testing.T) (*httptest.Server, *Client) {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != "secret" {
				http.Error(w, "no", 401)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/v1/system/status", auth(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"appName":"Prowlarr","version":"1.2.3"}`))
	}))
	mux.HandleFunc("/api/v1/indexer", auth(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":1,"name":"A","protocol":"torrent","privacy":"public","enable":true,"supportsSearch":true,"capabilities":{"categories":[{"id":2000,"name":"Movies"}]}}]`))
	}))
	mux.HandleFunc("/api/v1/search", auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if len(q["indexerIds"]) != 2 || q.Get("type") != "movie" || q.Get("query") != "dune" {
			http.Error(w, "bad query "+r.URL.RawQuery, 400)
			return
		}
		w.Write([]byte(`[{"guid":"g1","indexerId":1,"indexer":"A","title":"Dune 2021 1080p","size":100,"magnetUrl":"magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","seeders":5,"leechers":1}]`))
	}))
	mux.HandleFunc("/dl/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&dn=x", 302)
	})
	mux.HandleFunc("/dl/file", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		w.Write([]byte("d4:infod6:lengthi3e4:name1:a12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/", "secret", "test")
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func TestStatusIndexersSearch(t *testing.T) {
	_, c := fake(t)
	ctx := context.Background()
	s, err := c.Status(ctx)
	if err != nil || s.Version != "1.2.3" {
		t.Fatal(s, err)
	}
	ix, err := c.Indexers(ctx)
	if err != nil || len(ix) != 1 || ix[0].Capabilities.Categories[0].ID != 2000 {
		t.Fatal(ix, err)
	}
	rs, err := c.Search(ctx, SearchParams{Query: "dune", Type: "movie", IndexerIDs: []int{1, 2}})
	if err != nil || len(rs) != 1 || *rs[0].Seeders != 5 {
		t.Fatal(rs, err)
	}
}

func TestBadKeyAndBadURL(t *testing.T) {
	srv, _ := fake(t)
	c, _ := New(srv.URL, "wrong", "t")
	_, err := c.Status(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatal(err)
	}
	if _, err := New("not a url", "k", "t"); err == nil {
		t.Fatal("want error")
	}
	c2, _ := New("http://127.0.0.1:1", "k", "t")
	if _, err := c2.Status(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "cannot reach Prowlarr: ") || !errors.Is(err, ErrUnreachable) {
		t.Fatal(err)
	}
}

func TestUserErrorsAreTyped(t *testing.T) {
	notProwlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>router login</html>"))
	}))
	defer notProwlarr.Close()
	c, _ := New(notProwlarr.URL, "k", "t")
	if _, err := c.Status(context.Background()); !errors.Is(err, ErrNotProwlarr) || !strings.Contains(err.Error(), "did not return Prowlarr JSON") {
		t.Fatal(err)
	}
	if _, err := c.ResolveRelease(context.Background(), Result{Title: "x"}); !errors.Is(err, ErrBadDownload) || err.Error() != "release has no magnet or download link" {
		t.Fatal(err)
	}
	if _, err := c.ResolveDownloadURL(context.Background(), notProwlarr.URL+"/dl"); !errors.Is(err, ErrBadDownload) {
		t.Fatal(err)
	}
}

func TestResolve(t *testing.T) {
	srv, c := fake(t)
	ctx := context.Background()
	r, err := c.ResolveRelease(ctx, Result{MagnetURL: "magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc"})
	if err != nil || r.InfoHash != strings.Repeat("c", 40) {
		t.Fatal(r, err)
	}
	r, err = c.ResolveRelease(ctx, Result{InfoHash: strings.Repeat("D", 40), Title: "t"})
	if err != nil || r.InfoHash != strings.Repeat("d", 40) {
		t.Fatal(r, err)
	}
	r, err = c.ResolveRelease(ctx, Result{DownloadURL: srv.URL + "/dl/redirect"})
	if err != nil || r.InfoHash != strings.Repeat("b", 40) {
		t.Fatal(r, err)
	}
	r, err = c.ResolveRelease(ctx, Result{DownloadURL: srv.URL + "/dl/file"})
	if err != nil {
		t.Fatal(err)
	}
	if _, perr := metainfo.ParseMagnetUri(r.Magnet); perr != nil || len(r.InfoHash) != 40 {
		t.Fatal(r, perr)
	}
}

func TestAPIKeyOnlyToProwlarr(t *testing.T) {
	leaked := make(chan string, 1)
	tracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked <- r.Header.Get("X-Api-Key")
		http.Redirect(w, r, "magnet:?xt=urn:btih:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", 302)
	}))
	defer tracker.Close()
	sawKey := make(chan string, 1)
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey <- r.Header.Get("X-Api-Key")
		http.Redirect(w, r, tracker.URL+"/get/1", 301) // the indexer's "Redirect" option
	}))
	defer prowlarr.Close()
	c, err := New(prowlarr.URL, "secret", "t")
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.ResolveDownloadURL(context.Background(), prowlarr.URL+"/1/download?link=x")
	if err != nil || r.InfoHash != strings.Repeat("e", 40) {
		t.Fatal(r, err)
	}
	if k := <-sawKey; k != "secret" {
		t.Errorf("Prowlarr got key %q", k)
	}
	if k := <-leaked; k != "" {
		t.Errorf("the indexer got the API key %q", k)
	}
}

func TestOrigin(t *testing.T) {
	c, _ := New("http://Prowlarr.lan/", "k", "t")
	for u, same := range map[string]bool{
		"http://prowlarr.lan:80/1/download": true,
		"http://prowlarr.lan/x":             true,
		"https://prowlarr.lan/x":            false,
		"http://prowlarr.lan:9696/x":        false,
		"http://tracker.example/x":          false,
	} {
		req, _ := http.NewRequest("GET", u, nil)
		if got := origin(req.URL) == c.origin; got != same {
			t.Errorf("%s same origin = %v", u, got)
		}
	}
}

func TestHashHex(t *testing.T) {
	hex := "c12fe1c06bba254a9dc9f519b335aa7c1367a88a"
	b32 := "YEX6DQDLXISUVHOJ6UM3GNNKPQJWPKEK" // the same hash in base32
	cases := []struct {
		r    Result
		want string
	}{
		{Result{InfoHash: strings.ToUpper(hex)}, hex},
		{Result{InfoHash: b32}, hex},
		{Result{InfoHash: strings.ToLower(b32)}, hex},
		{Result{MagnetURL: "magnet:?xt=urn:btih:" + b32 + "&dn=x"}, hex},
		{Result{MagnetURL: "magnet:?xt=urn:btih:" + strings.ToUpper(hex)}, hex},
		{Result{InfoHash: "nothex", MagnetURL: "http://x"}, ""},
		{Result{}, ""},
	}
	for _, c := range cases {
		if got := c.r.HashHex(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.r, got, c.want)
		}
	}
	r, err := (&Client{}).ResolveRelease(context.Background(), Result{InfoHash: b32, Title: "t"})
	if err != nil || r.InfoHash != hex {
		t.Fatal(r, err)
	}
}
