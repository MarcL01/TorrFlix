package api

import (
	"compress/gzip"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

const fallbackPage = `<!doctype html><html><head><meta charset="utf-8"><title>TorrFlix</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font:16px system-ui;background:#0b0b0f;color:#e8e8ee;display:grid;place-items:center;height:100vh;margin:0}
main{max-width:34rem;padding:2rem}code{background:#1c1c24;padding:.15rem .4rem;border-radius:.3rem}</style></head>
<body><main><h1>TorrFlix</h1><p>The web UI is not embedded in this build.</p>
<p>Run <code>pnpm -C web build</code> and rebuild the binary (or use <code>go run ./tools/release</code>), or run
<code>pnpm -C web dev</code> and open <code>http://localhost:5173</code>.</p>
<p>The API is available: <a href="/api/docs">/api/docs</a></p></main></body></html>`

// SPAHandler serves the embedded UI with an index.html fallback for client routes and
// immutable caching for hashed assets. The build stores text assets gzipped
// (x.js as x.js.gz): those bytes go out as they are, with Content-Encoding.
// The web app manifest; not in Go's built-in table (nor every /etc/mime.types).
func init() { _ = mime.AddExtensionType(".webmanifest", "application/manifest+json") }

func SPAHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/stream/") ||
			strings.HasPrefix(r.URL.Path, "/s/") || strings.HasPrefix(r.URL.Path, "/m3u/") || strings.HasPrefix(r.URL.Path, "/sub/") {
			http.NotFound(w, r)
			return
		}
		if p == "" {
			p = "index.html"
		}
		cache := func() {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if p == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
		}
		if st, err := fs.Stat(dist, p); err == nil && !st.IsDir() {
			cache()
			if p == "index.html" {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				fileServer.ServeHTTP(w, r2)
				return
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if f, err := dist.Open(p + ".gz"); err == nil {
			defer f.Close()
			cache()
			serveGzipped(w, r, p, f)
			return
		}
		// Missing static asset: 404, never the SPA shell.
		if ext := path.Ext(p); ext != "" && ext != ".html" {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(dist, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if err != nil {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fallbackPage))
			return
		}
		_, _ = w.Write(b)
	})
}

// serveGzipped sends a gzipped asset: as stored to clients that take gzip
// (every browser), decompressed for the rare one that doesn't.
func serveGzipped(w http.ResponseWriter, r *http.Request, name string, f fs.File) {
	h := w.Header()
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	h.Add("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		if rs, ok := f.(io.ReadSeeker); ok {
			h.Set("Content-Encoding", "gzip")
			http.ServeContent(w, r, "", time.Time{}, rs)
			return
		}
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		http.Error(w, "corrupt asset", http.StatusInternalServerError)
		return
	}
	defer zr.Close()
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, zr)
}

// acceptsGzip reads an Accept-Encoding header: gzip (or *) not refused with q=0.
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "*" {
			continue
		}
		if v, ok := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(params), " ", ""), "q="); ok {
			if q, err := strconv.ParseFloat(v, 64); err == nil && q == 0 {
				continue // explicitly refused
			}
		}
		return true
	}
	return false
}
