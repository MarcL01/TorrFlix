package prowlarr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A release whose download Prowlarr can't fetch from a Cloudflare-fronted indexer
// reads as the indexer's problem, in words, not as raw JSON.
func TestDownloadErrorsSayWhoFailed(t *testing.T) {
	indexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(520)
		w.Write([]byte(`<!DOCTYPE html><html><head><title>example.org | 520: Web server is returning an unknown error</title></head><body>...</body></html>`))
	}))
	defer indexer.Close()
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fails":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(502)
			w.Write([]byte(`{"title":"Bad gateway","detail":"The origin web server returned an invalid or incomplete response to Cloudflare."}`))
		case "/redirect":
			http.Redirect(w, r, indexer.URL+"/get", http.StatusFound)
		}
	}))
	defer prowlarr.Close()
	c, _ := New(prowlarr.URL, "k", "t")

	_, err := c.ResolveDownloadURL(context.Background(), prowlarr.URL+"/fails")
	if msg := err.Error(); !strings.Contains(msg, "couldn't get this release from the indexer (HTTP 502)") ||
		!strings.Contains(msg, "invalid or incomplete response to Cloudflare") || strings.Contains(msg, "{") {
		t.Fatalf("prowlarr failure: %q", msg)
	}
	_, err = c.ResolveDownloadURL(context.Background(), prowlarr.URL+"/redirect")
	if msg := err.Error(); !strings.Contains(msg, "indexer's download link (127.0.0.1) failed with HTTP 520") ||
		!strings.Contains(msg, "520: Web server is returning an unknown error") || strings.Contains(msg, "<") {
		t.Fatalf("indexer failure: %q", msg)
	}
}

// A stopped Prowlarr, or a tunnel in front of it with nothing behind, fails a
// download in seconds with a plain message instead of hanging.
func TestDownloadFailsFastWhenProwlarrIsDown(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	base := stopped.URL
	stopped.Close() // nothing listens there now
	c, _ := New(base, "k", "t")
	start := time.Now()
	_, err := c.ResolveRelease(context.Background(), Result{DownloadURL: base + "/1/download?link=x"})
	if err == nil || !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "Prowlarr isn't responding at") {
		t.Fatalf("stopped Prowlarr: %v", err)
	}
	if time.Since(start) > pingTimeout+time.Second {
		t.Fatalf("took %s", time.Since(start))
	}

	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502) // a tunnel whose origin is gone
		w.Write([]byte(`{"detail":"The origin web server returned an invalid or incomplete response to Cloudflare."}`))
	}))
	defer tunnel.Close()
	c, _ = New(tunnel.URL, "k", "t")
	err = c.Ping(context.Background())
	if err == nil || !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "HTTP 502: The origin web server") {
		t.Fatalf("tunnel without Prowlarr: %v", err)
	}

	old := httptest.NewServer(http.NotFoundHandler()) // answers, just has no /ping
	defer old.Close()
	c, _ = New(old.URL, "k", "t")
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("a Prowlarr without /ping is still up: %v", err)
	}
}
