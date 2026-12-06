package meta

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var imageHosts = map[string]bool{
	"images.metahub.space":   true,
	"episodes.metahub.space": true,
	"image.tmdb.org":         true,
}

// allowedImage reports whether u may be proxied.
func (s *Service) allowedImage(r *http.Request, u *url.URL) bool {
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if imageHosts[h] {
		return true
	}
	if s.ExtraImageHost != nil {
		if x := s.ExtraImageHost(r.Context()); x != "" && strings.EqualFold(x, h) {
			return true
		}
	}
	return false
}

// ImageHandler serves GET /api/img?u=<url> from an on-disk cache (allowlisted hosts only).
func (s *Service) ImageHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.URL.Query().Get("u")
		u, err := url.Parse(raw)
		if raw == "" || err != nil || !s.allowedImage(r, u) {
			http.Error(w, "image host not allowed", http.StatusForbidden)
			return
		}
		sum := sha256.Sum256([]byte(u.String()))
		name := hex.EncodeToString(sum[:])
		body, ct := filepath.Join(s.ImgDir, name), filepath.Join(s.ImgDir, name+".ct")
		serve := func() bool {
			f, err := os.Open(body)
			if err != nil {
				return false
			}
			defer f.Close()
			c, _ := os.ReadFile(ct)
			w.Header().Set("Content-Type", string(c))
			w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
			st, _ := f.Stat()
			http.ServeContent(w, r, "", st.ModTime(), f)
			return true
		}
		if serve() {
			return
		}
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
		req.Header.Set("User-Agent", s.ua)
		resp, err := s.hc.Do(req)
		if err != nil {
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		ctype := resp.Header.Get("Content-Type")
		if resp.StatusCode != 200 || !strings.HasPrefix(ctype, "image/") {
			http.Error(w, "upstream refused", http.StatusBadGateway)
			return
		}
		if err := os.MkdirAll(s.ImgDir, 0o755); err == nil {
			tmp, err := os.CreateTemp(s.ImgDir, "dl-*")
			if err == nil {
				_, cerr := io.Copy(tmp, io.LimitReader(resp.Body, 20<<20))
				tmp.Close()
				if cerr == nil {
					_ = os.WriteFile(ct, []byte(ctype), 0o644)
					if os.Rename(tmp.Name(), body) == nil && serve() {
						return
					}
				}
				os.Remove(tmp.Name())
			}
		}
		http.Error(w, "image cache error", http.StatusBadGateway)
	})
}
