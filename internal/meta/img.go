package meta

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var imageHosts = map[string]bool{
	"images.metahub.space":   true,
	"episodes.metahub.space": true,
	"image.tmdb.org":         true,
}

// allowedImage reports whether u may be proxied: an image host above on its default
// port, or anything under the Prowlarr base URL ExtraImageHost returns (same scheme,
// host and port, and under its path).
func (s *Service) allowedImage(ctx context.Context, u *url.URL) bool {
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" || u.User != nil || u.Host == "" || hasDotSegment(u.Path) {
		return false
	}
	if imageHosts[strings.ToLower(u.Hostname())] && (u.Port() == "" || u.Port() == defaultPort(scheme)) {
		return true
	}
	if s.ExtraImageHost != nil {
		if base := s.ExtraImageHost(ctx); base != "" && underBase(u, base) {
			return true
		}
	}
	return false
}

// underBase reports whether u lies under the base URL: same scheme, host and port,
// and its path inside base's path.
func underBase(u *url.URL, base string) bool {
	b, err := url.Parse(strings.TrimSpace(base))
	if err != nil || b.Host == "" {
		return false
	}
	bs, us := strings.ToLower(b.Scheme), strings.ToLower(u.Scheme)
	if bs != us || !strings.EqualFold(b.Hostname(), u.Hostname()) || portOf(b) != portOf(u) {
		return false
	}
	prefix := strings.TrimSuffix(b.Path, "/")
	return prefix == "" || u.Path == prefix || strings.HasPrefix(u.Path, prefix+"/")
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return defaultPort(strings.ToLower(u.Scheme))
}

// hasDotSegment reports "." or ".." path segments, which a server may resolve to
// somewhere outside an allowed prefix.
func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// maxImageRedirects bounds the redirects followed for one image.
const maxImageRedirects = 5

// imageClient is s.hc, checking every redirect against the same allowlist.
func (s *Service) imageClient() *http.Client {
	c := &http.Client{Timeout: 10 * time.Second}
	if s.hc != nil {
		cp := *s.hc
		c = &cp
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxImageRedirects {
			return errors.New("too many redirects")
		}
		if !s.allowedImage(req.Context(), req.URL) {
			return fmt.Errorf("redirect to %s://%s is not allowed", req.URL.Scheme, req.URL.Host)
		}
		return nil
	}
	return c
}

// ImageHandler serves GET /api/img?u=<url> from an on-disk cache (allowlisted hosts only).
func (s *Service) ImageHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.URL.Query().Get("u")
		u, err := url.Parse(raw)
		if raw == "" || err != nil || !s.allowedImage(r.Context(), u) {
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
		resp, err := s.imageClient().Do(req)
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
