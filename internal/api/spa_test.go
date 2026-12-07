package api

import (
	"bytes"
	"compress/gzip"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func TestSPAServesGzippedAssets(t *testing.T) {
	js := "console.log('hello')"
	packed := gz(t, js)
	h := SPAHandler(fstest.MapFS{
		"index.html":       {Data: []byte("<html>app</html>")},
		"assets/app.js.gz": {Data: packed},
	})
	get := func(path, enc string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if enc != "" {
			r.Header.Set("Accept-Encoding", enc)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// A browser: the stored bytes, as gzip.
	w := get("/assets/app.js", "gzip, deflate")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(w.Body.Bytes(), packed) {
		t.Fatalf("gzip client: %d %q %d bytes", w.Code, w.Header().Get("Content-Encoding"), w.Body.Len())
	}
	if ct := w.Header().Get("Content-Type"); ct == "" || ct == "application/octet-stream" {
		t.Errorf("content type %q", ct)
	}
	if w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("headers: %v", w.Header())
	}

	// A client without gzip (or refusing it): decompressed.
	for _, enc := range []string{"", "identity", "gzip;q=0"} {
		w = get("/assets/app.js", enc)
		if w.Code != 200 || w.Header().Get("Content-Encoding") != "" || w.Body.String() != js {
			t.Fatalf("Accept-Encoding %q: %d %q %q", enc, w.Code, w.Header().Get("Content-Encoding"), w.Body.String())
		}
	}

	// Missing asset: 404; client route: the app shell.
	if w = get("/assets/nope.js", "gzip"); w.Code != 404 {
		t.Errorf("missing asset: %d", w.Code)
	}
	if w = get("/title/movie/tt1", "gzip"); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("app")) {
		t.Errorf("client route: %d %s", w.Code, w.Body.String())
	}
}

func TestAcceptsGzip(t *testing.T) {
	for h, want := range map[string]bool{
		"gzip": true, "gzip, deflate, br": true, "br;q=1.0, gzip;q=0.8": true, "*": true,
		"": false, "identity": false, "br": false, "gzip;q=0": false, "gzip; q=0.000": false,
	} {
		if got := acceptsGzip(h); got != want {
			t.Errorf("%q: got %v", h, got)
		}
	}
}
