package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/store"
)

func TestHostRules(t *testing.T) {
	cfg := config.Config{AllowedHosts: []string{"flix.example.com", "*.example.net", "other.example.org:8080"},
		PublicAddress: "https://Public.Example.io/"}
	h := newHostRules(cfg)
	cases := map[string]bool{
		"":                          true,
		"127.0.0.1:8080":            true,
		"192.168.1.20":              true,
		"[::1]:8080":                true,
		"[fe80::1%25eth0]:8080":     true,
		"localhost:8080":            true,
		"app.localhost":             true,
		"nas":                       true,
		"nas:8080":                  true,
		"nas.local":                 true,
		"nas.lan:8080":              true,
		"nas.home.arpa":             true,
		"nas.internal":              true,
		"box.tail1234.ts.net":       true,
		"flix.example.com":          true,
		"FLIX.example.com.:443":     true,
		"a.b.example.net":           true,
		"other.example.org":         true,
		"public.example.io":         true,
		"example.net":               false, // "*.example.net" is subdomains only
		"evil.example.com":          false,
		"rebind.attacker.test:8080": false,
		"flix.example.com.evil.io":  false,
		"127.0.0.1.nip.io":          false,
	}
	for host, want := range cases {
		if got := h.allowed(host); got != want {
			t.Errorf("%q: got %v, want %v", host, got, want)
		}
	}
}

func newSecServer(t *testing.T, authDisabled bool, cfg config.Config) (*Server, *store.DB) {
	t.Helper()
	db, err := store.OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a := auth.New(db, authDisabled, time.Hour)
	a.SetSecret([]byte("0123456789abcdef0123456789abcdef"))
	s := &Server{Cfg: cfg, DB: db, Auth: a}
	s.Init()
	return s, db
}

func serveHost(h http.Handler, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestRebindingGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	t.Run("auth disabled", func(t *testing.T) {
		s, _ := newSecServer(t, true, config.Config{AllowedHosts: []string{"flix.example.com"}})
		h := s.Middleware(ok)
		rec := serveHost(h, "rebind.attacker.test:8080", "/api/torrents")
		if rec.Code != http.StatusMisdirectedRequest || !strings.Contains(rec.Body.String(), "allowed_hosts") ||
			!strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
			t.Fatalf("attacker host: %d %s", rec.Code, rec.Body.String())
		}
		if rec := serveHost(h, "rebind.attacker.test", "/"); rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("attacker host, SPA: %d", rec.Code)
		}
		for _, host := range []string{"flix.example.com", "192.168.1.5:8080", "localhost:8080", "nas.lan"} {
			if rec := serveHost(h, host, "/api/torrents"); rec.Code != http.StatusNoContent {
				t.Fatalf("%s: %d %s", host, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("auth enabled", func(t *testing.T) {
		s, _ := newSecServer(t, false, config.Config{})
		h := s.Middleware(ok)
		// No account yet: setup is open to anyone, so the guard applies.
		if rec := serveHost(h, "rebind.attacker.test", "/api/setup"); rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("setup open: %d", rec.Code)
		}
		if _, err := s.Auth.Setup(context.Background(), "admin", "password1", ""); err != nil {
			t.Fatal(err)
		}
		// With an account, any host name works as before (requests need a session).
		if rec := serveHost(h, "rebind.attacker.test", "/api/setup"); rec.Code != http.StatusNoContent {
			t.Fatalf("after setup: %d %s", rec.Code, rec.Body.String())
		}
		if rec := serveHost(h, "rebind.attacker.test", "/api/torrents"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("protected route: %d", rec.Code)
		}
	})

	t.Run("first-run config pending", func(t *testing.T) {
		s, db := newSecServer(t, false, config.Config{})
		s.FirstRun = true
		if err := db.Users.Put(&store.User{Username: "x", PasswordHash: "x"}); err != nil {
			t.Fatal(err)
		}
		h := s.Middleware(ok)
		if rec := serveHost(h, "rebind.attacker.test", "/api/setup"); rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("config pending: %d", rec.Code)
		}
	})

	t.Run("trusted proxy host", func(t *testing.T) {
		s, _ := newSecServer(t, true, config.Config{TrustedProxies: []string{"127.0.0.1"}})
		h := s.Middleware(ok)
		// A proxy that rewrites Host to its upstream still names the browser's host.
		r := httptest.NewRequest("GET", "/api/torrents", nil)
		r.RemoteAddr, r.Host = "127.0.0.1:5555", "127.0.0.1:8080"
		r.Header.Set("X-Forwarded-Host", "rebind.attacker.test")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusMisdirectedRequest {
			t.Fatalf("forwarded attacker host: %d", rec.Code)
		}
	})
}

func TestDeriveOriginUsesLastForwardedValue(t *testing.T) {
	s, _ := newSecServer(t, false, config.Config{TrustedProxies: []string{"127.0.0.1"}})
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr, r.Host = "127.0.0.1:5555", "127.0.0.1:8080"
	r.Header.Add("X-Forwarded-Host", "evil.test, flix.example.com")
	r.Header.Add("X-Forwarded-Proto", "http, https")
	if got := s.deriveOrigin(r); got != "https://flix.example.com" {
		t.Fatalf("got %q", got)
	}
	r.Header.Del("X-Forwarded-Host")
	r.Header.Add("X-Forwarded-Host", "evil.test")
	r.Header.Add("X-Forwarded-Host", "flix.example.com")
	if got := s.deriveOrigin(r); got != "https://flix.example.com" {
		t.Fatalf("repeated header: got %q", got)
	}
	r.RemoteAddr = "203.0.113.5:5555" // not a trusted proxy: headers ignored
	if got := s.deriveOrigin(r); got != "http://127.0.0.1:8080" {
		t.Fatalf("untrusted: got %q", got)
	}
}

func TestInternalErrorsStayInTheLog(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	mux := http.NewServeMux()
	api := NewHumaAPI(mux, "test")
	secret := "open /srv/secret/torrflix.bolt: permission denied"
	reg := func(path string, err error) {
		huma.Register(api, huma.Operation{OperationID: strings.Trim(path, "/"), Method: "GET", Path: path},
			func(context.Context, *struct{}) (*struct{}, error) { return nil, err })
	}
	reg("/raw", errors.New(secret))
	reg("/mapped", mapErr(errors.New(secret)))
	reg("/unreachable", mapErr(&url.Error{Op: "Get", URL: "http://prowlarr.lan:9696/api/v1/search?apikey=k", Err: errors.New(secret)}))
	reg("/known", mapErr(engine.ErrNotFound))
	s, _ := newSecServer(t, false, config.Config{})
	h := s.Middleware(mux)

	type pb struct {
		Status int    `json:"status"`
		Type   string `json:"type"`
		Detail string `json:"detail"`
	}
	get := func(path string) (pb, *httptest.ResponseRecorder) {
		rec := serveHost(h, "127.0.0.1", path)
		var p pb
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		return p, rec
	}
	for path, want := range map[string]struct {
		status int
		typ    string
	}{"/raw": {500, "internal-error"}, "/mapped": {502, "upstream-error"}, "/unreachable": {502, "upstream-unreachable"}} {
		logBuf.Reset()
		p, rec := get(path)
		id := rec.Header().Get("X-Request-Id")
		if p.Status != want.status || rec.Code != want.status || p.Type != want.typ {
			t.Fatalf("%s: %d %+v", path, rec.Code, p)
		}
		if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "apikey") {
			t.Fatalf("%s leaks: %s", path, rec.Body.String())
		}
		if id == "" || !strings.Contains(p.Detail, id) {
			t.Fatalf("%s: detail %q doesn't name request %q", path, p.Detail, id)
		}
		if !strings.Contains(logBuf.String(), id) || !strings.Contains(logBuf.String(), "/srv/secret") {
			t.Fatalf("%s: log %q lacks the id or the error", path, logBuf.String())
		}
	}
	if p, _ := get("/unreachable"); !strings.Contains(p.Detail, "http://prowlarr.lan:9696") {
		t.Fatalf("unreachable detail %q", p.Detail)
	}
	if p, rec := get("/known"); rec.Code != 404 || p.Detail != "Torrent not found." {
		t.Fatalf("known error changed: %d %+v", rec.Code, p)
	}
}
