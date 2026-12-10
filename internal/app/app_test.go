package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/torrflix/torrflix/internal/config"
)

type env struct {
	base        string
	hc          *http.Client
	app         *App
	mu          sync.Mutex
	searches    []url.Values
	prowlarrURL string
	served      chan struct{} // closed when Serve returns
	serveErr    error
}

func setup(t *testing.T) *env { return setupWith(t, nil) }

func setupWith(t *testing.T, mod func(*config.Config)) *env {
	t.Helper()
	e := &env{}
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "key" {
			http.Error(w, "no", 401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/system/status":
			w.Write([]byte(`{"appName":"Prowlarr","version":"2.0.0"}`))
		case "/api/v1/indexer":
			w.Write([]byte(`[{"id":1,"name":"Alpha","protocol":"torrent","privacy":"public","enable":true,"supportsSearch":true},
			{"id":2,"name":"Beta","protocol":"torrent","privacy":"private","enable":true,"supportsSearch":true},
			{"id":3,"name":"Gamma","protocol":"usenet","privacy":"private","enable":true,"supportsSearch":true}]`))
		case "/api/v1/search":
			e.mu.Lock()
			e.searches = append(e.searches, r.URL.Query())
			e.mu.Unlock()
			w.Write([]byte(`[
			{"guid":"g1","indexerId":1,"indexer":"Alpha","title":"Dune.2021.2160p.BluRay.x265-GRP","size":5000000000,"seeders":50,"leechers":3,"protocol":"torrent","infoHash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","magnetUrl":"magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&dn=Dune"},
			{"guid":"g2","indexerId":1,"indexer":"Alpha","title":"Dune.2021.1080p.WEB-DL.x264-OTHER","size":2000000000,"seeders":10,"protocol":"torrent","infoHash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","magnetUrl":"magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(prowlarr.Close)
	cinemeta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/catalog/movie/top/search=dune") {
			w.Write([]byte(`{"metas":[{"imdb_id":"tt1160419","type":"movie","name":"Dune","releaseInfo":"2021","poster":"https://images.metahub.space/poster/small/tt1160419/img"}]}`))
			return
		}
		w.Write([]byte(`{"metas":[]}`))
	}))
	t.Cleanup(cinemeta.Close)

	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:0"
	cfg.DataDir = dir
	cfg.Torrent.DownloadsDir = dir + "/dl"
	cfg.Torrent.DHT = false
	cfg.Torrent.ListenHost = "127.0.0.1"
	if mod != nil {
		mod(&cfg)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>ui</html>")}, "assets/app.js": {Data: []byte("x")}}
	a, err := New(context.Background(), cfg, "test", ui, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	a.Meta.CinemetaBase = cinemeta.URL
	ctx, cancel := context.WithCancel(context.Background())
	e.served = make(chan struct{})
	go func() { e.serveErr = a.Serve(ctx); close(e.served) }()
	// Wait for shutdown so the database is closed before TempDir is removed (Windows can't
	// delete an open file).
	t.Cleanup(func() { cancel(); <-e.served })
	jar, _ := cookiejar.New(nil)
	e.hc = &http.Client{Jar: jar, Timeout: 30 * time.Second}
	e.base = "http://" + a.Addr.String()
	e.app = a
	e.prowlarrURL = prowlarr.URL
	return e
}

func (e *env) do(t *testing.T, method, path string, body any, headers ...string) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.base+path, rd)
	if method != "GET" {
		req.Header.Set("X-TorrFlix", "1")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *env) json(t *testing.T, method, path string, body any, want int, out any) {
	t.Helper()
	code, b := e.do(t, method, path, body)
	if code != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, code, want, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: bad json %s", method, path, b)
		}
	}
}

func TestFullFlow(t *testing.T) {
	e := setup(t)
	var setupSt struct{ NeedsSetup, AuthDisabled bool }
	e.json(t, "GET", "/api/setup", nil, 200, &setupSt)
	if !setupSt.NeedsSetup {
		t.Fatal("needsSetup")
	}
	// Auth required, CSRF required.
	e.json(t, "GET", "/api/auth/me", nil, 401, nil)
	if code, _ := e.do(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough"}, "X-TorrFlix", ""); code != 403 {
		t.Fatalf("missing csrf header accepted: %d", code)
	}
	e.json(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, nil)
	e.json(t, "POST", "/api/setup", map[string]string{"username": "evil", "password": "pw-long-enough"}, 409, nil)
	e.json(t, "GET", "/api/auth/me", nil, 200, nil)
	// Logout then login.
	e.json(t, "POST", "/api/auth/logout", nil, 204, nil)
	e.json(t, "GET", "/api/auth/me", nil, 401, nil)
	e.json(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong"}, 401, nil)
	e.json(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, nil)

	var sys struct {
		Version          string
		TorrentInterface any
		AuthDisabled     bool
	}
	e.json(t, "GET", "/api/system", nil, 200, &sys)
	if sys.Version != "test" || sys.TorrentInterface != nil {
		t.Fatalf("system: %+v", sys)
	}

	// Search before Prowlarr is configured: 412 problem.
	code, b := e.do(t, "GET", "/api/search?q=dune", nil)
	if code != 412 || !strings.Contains(string(b), `"prowlarr-not-configured"`) {
		t.Fatalf("search unconfigured: %d %s", code, b)
	}
	// Graceful failure on a bogus connection test.
	var tr struct {
		OK    bool
		Error string
	}
	e.json(t, "POST", "/api/settings/prowlarr/test", map[string]string{"url": "http://127.0.0.1:1", "apiKey": "x"}, 200, &tr)
	if tr.OK || tr.Error == "" {
		t.Fatalf("bogus test: %+v", tr)
	}
	// Wrong key is rejected on save; right key syncs indexers, all included.
	e.json(t, "PUT", "/api/settings/prowlarr", map[string]string{"url": e.prowlarrURL, "apiKey": "bad"}, 400, nil)
	var saved struct {
		Connected bool
		Version   string
		Indexers  []struct {
			ID         int
			Searchable bool
			Excluded   bool
		}
	}
	e.json(t, "PUT", "/api/settings/prowlarr", map[string]string{"url": e.prowlarrURL, "apiKey": "key"}, 200, &saved)
	if !saved.Connected || saved.Version != "2.0.0" || len(saved.Indexers) != 3 {
		t.Fatalf("saved: %+v", saved)
	}
	for _, ix := range saved.Indexers {
		if ix.Excluded || (ix.ID == 3) == ix.Searchable {
			t.Fatalf("indexer flags wrong: %+v", ix)
		}
	}
	var ps struct {
		URL          string
		APIKeySet    bool `json:"apiKeySet"`
		APIKeyLength int  `json:"apiKeyLength"`
	}
	e.json(t, "GET", "/api/settings/prowlarr", nil, 200, &ps)
	if !ps.APIKeySet || ps.APIKeyLength != 3 || strings.Contains(ps.URL, "key") {
		t.Fatalf("settings leak: %+v", ps)
	}
	// The key is write-only: no response body ever contains it.
	if _, b := e.do(t, "GET", "/api/settings/prowlarr", nil); strings.Contains(string(b), `"key"`) || strings.Contains(strings.ToLower(string(b)), `"apikey"`) {
		t.Fatalf("api key echoed: %s", b)
	}

	// Search: usenet indexer never queried; grouped + parsed; Cinemeta art.
	type rel struct {
		GUID, State, InfoHash string
		TorrentID             *int
		Progress              *float64
		Quality               struct{ Resolution, Codec string }
	}
	var sr struct {
		Titles []struct {
			IMDbID   string `json:"imdbId"`
			Name     string
			Poster   string
			Releases []rel
		}
		Unmatched []rel
	}
	e.json(t, "GET", "/api/search?q=dune", nil, 200, &sr)
	if len(sr.Titles) != 1 || sr.Titles[0].IMDbID != "tt1160419" || len(sr.Titles[0].Releases) != 2 {
		t.Fatalf("grouping: %+v", sr)
	}
	if !strings.HasPrefix(sr.Titles[0].Poster, "/api/img?u=") {
		t.Fatalf("poster not proxied: %q", sr.Titles[0].Poster)
	}
	top := sr.Titles[0].Releases[0]
	if top.GUID != "g1" || top.Quality.Resolution != "2160p" || top.Quality.Codec != "HEVC" || top.State != "none" {
		t.Fatalf("top release: %+v", top)
	}
	// Each indexer is asked on its own (a slow one must not hold back the rest).
	askedIndexers := func(from int) []string {
		e.mu.Lock()
		defer e.mu.Unlock()
		var ids []string
		for _, q := range e.searches[from:] {
			if len(q["indexerIds"]) != 1 {
				t.Fatalf("one search asked indexers %v together", q["indexerIds"])
			}
			ids = append(ids, q["indexerIds"][0])
		}
		sort.Strings(ids)
		return ids
	}
	if got := askedIndexers(0); !slices.Equal(got, []string{"1", "2"}) {
		t.Fatalf("indexerIds = %v, want the two torrent indexers", got)
	}

	// The same search again comes from the saved results: Prowlarr isn't asked.
	asked := func() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.searches) }
	before := asked()
	var cachedRes struct {
		SearchedAt *time.Time
		Cached     bool
		Titles     []struct{ Releases []rel }
	}
	e.json(t, "GET", "/api/search?q=Dune", nil, 200, &cachedRes)
	if asked() != before || !cachedRes.Cached || cachedRes.SearchedAt == nil || len(cachedRes.Titles) != 1 || len(cachedRes.Titles[0].Releases) != 2 {
		t.Fatalf("repeat search: asked %d more, %+v", asked()-before, cachedRes)
	}
	// Search again: Prowlarr is asked, and the answer is fresh.
	e.json(t, "GET", "/api/search?q=dune&source=refresh", nil, 200, &cachedRes)
	if asked() != before+2 || cachedRes.Cached || cachedRes.SearchedAt == nil {
		t.Fatalf("refresh: asked %d more, %+v", asked()-before, cachedRes)
	}
	// Saved results only, and none saved: nothing is searched.
	cachedRes.SearchedAt = nil
	e.json(t, "GET", "/api/search?q=arrival&source=cache", nil, 200, &cachedRes)
	if asked() != before+2 || cachedRes.SearchedAt != nil || len(cachedRes.Titles) != 0 {
		t.Fatalf("cache only: asked %d more, %+v", asked()-before, cachedRes)
	}

	// Exclude Beta (id 2): removed from indexerIds.
	e.json(t, "PUT", "/api/indexers/selection", map[string]any{"excludedIds": []int{2}}, 200, nil)
	from := asked()
	e.json(t, "GET", "/api/search?q=dune", nil, 200, nil)
	if got := askedIndexers(from); !slices.Equal(got, []string{"1"}) {
		t.Fatalf("after exclusion indexerIds = %v", got)
	}
	// Sync keeps the exclusion.
	var ixs []struct {
		ID       int
		Excluded bool
	}
	e.json(t, "POST", "/api/indexers/sync", nil, 200, &ixs)
	for _, ix := range ixs {
		if ix.Excluded != (ix.ID == 2) {
			t.Fatalf("exclusion lost on sync: %+v", ixs)
		}
	}

	// Add by release guid: the search button flips state immediately.
	var tor struct {
		ID     int
		Status string
		Mode   string
	}
	e.json(t, "POST", "/api/torrents", map[string]any{"guid": "g1", "indexerId": 1, "mode": "download", "imdbId": "tt1160419", "type": "movie"}, 200, &tor)
	if tor.ID == 0 || tor.Mode != "download" {
		t.Fatalf("add: %+v", tor)
	}
	var again struct{ ID int }
	e.json(t, "POST", "/api/torrents", map[string]any{"guid": "g1", "indexerId": 1, "mode": "download"}, 200, &again)
	if again.ID != tor.ID {
		t.Fatal("add not idempotent by info hash")
	}
	e.json(t, "GET", "/api/search?q=dune", nil, 200, &sr)
	got := sr.Titles[0].Releases[0]
	if got.TorrentID == nil || *got.TorrentID != tor.ID || got.State == "none" {
		t.Fatalf("state join failed: %+v", got)
	}
	if sr.Titles[0].Releases[1].State != "none" {
		t.Fatalf("other release should be none: %+v", sr.Titles[0].Releases[1])
	}
	// Unknown guid -> expired.
	e.json(t, "POST", "/api/torrents", map[string]any{"guid": "nope", "indexerId": 1, "mode": "play"}, 404, nil)
	// Background starts (what the web app uses for releases): a quick one answers
	// done at once; a failed one carries the problem; unknown jobs are 404.
	var job struct {
		ID      string
		Done    bool
		Torrent *struct{ ID int }
		Error   *struct {
			Status int
			Type   string
			Detail string
		}
	}
	e.json(t, "POST", "/api/torrent-starts", map[string]any{"guid": "g1", "indexerId": 1, "mode": "download"}, 200, &job)
	if !job.Done || job.Torrent == nil || job.Torrent.ID != tor.ID || job.Error != nil {
		t.Fatalf("start: %+v", job)
	}
	e.json(t, "GET", "/api/torrent-starts/"+job.ID, nil, 200, &job)
	if !job.Done || job.Torrent == nil || job.Torrent.ID != tor.ID {
		t.Fatalf("start job: %+v", job)
	}
	job.Torrent, job.Error = nil, nil
	e.json(t, "POST", "/api/torrent-starts", map[string]any{"guid": "nope", "indexerId": 1, "mode": "play"}, 200, &job)
	if !job.Done || job.Torrent != nil || job.Error == nil || job.Error.Status != 404 || job.Error.Type != "release-expired" {
		t.Fatalf("failed start: %+v %+v", job, job.Error)
	}
	e.json(t, "GET", "/api/torrent-starts/unknown", nil, 404, nil)
	// Pause / resume / delete.
	e.json(t, "POST", "/api/torrents/"+itoa(tor.ID)+"/pause", nil, 204, nil)
	var one struct{ Status string }
	e.json(t, "GET", "/api/torrents/"+itoa(tor.ID), nil, 200, &one)
	if one.Status != "paused" {
		t.Fatalf("status %s", one.Status)
	}
	e.json(t, "DELETE", "/api/torrents/"+itoa(tor.ID), nil, 204, nil)
	e.json(t, "GET", "/api/search?q=dune", nil, 200, &sr)
	if sr.Titles[0].Releases[0].State != "none" {
		t.Fatalf("state after delete: %+v", sr.Titles[0].Releases[0])
	}

	// Metadata settings never echo keys.
	var md struct {
		TMDBKeySet, TraktClientIDSet bool
		TMDBKeyLength                int
	}
	e.json(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": "abc"}, 200, &md)
	if !md.TMDBKeySet || md.TMDBKeyLength != 3 || md.TraktClientIDSet {
		t.Fatalf("metadata: %+v", md)
	}
	e.json(t, "PUT", "/api/settings/metadata", map[string]any{"tmdbKey": ""}, 200, &md)
	if md.TMDBKeySet {
		t.Fatal("empty string must clear")
	}

	// SPA + image proxy allowlist + OpenAPI.
	if code, b := e.do(t, "GET", "/title/movie/tt1", nil); code != 200 || !strings.Contains(string(b), "ui") {
		t.Fatalf("spa fallback: %d %s", code, b)
	}
	if code, _ := e.do(t, "GET", "/api/img?u="+url.QueryEscape("http://example.invalid/x.png"), nil); code != 403 {
		t.Fatalf("image proxy must refuse unlisted hosts, got %d", code)
	}
	if code, b := e.do(t, "GET", "/api/openapi.json", nil); code != 200 || !strings.Contains(string(b), `"openapi"`) {
		t.Fatalf("openapi: %d", code)
	}
	// Signed URLs reject garbage.
	if code, _ := e.do(t, "GET", "/s/garbage/x.mp4", nil); code != 403 {
		t.Fatalf("garbage token: %d", code)
	}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }
