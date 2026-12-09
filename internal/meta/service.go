// Package meta provides Cinemeta / TMDB / Trakt metadata with a DB cache, release
// grouping, and the allowlisted image proxy.
package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/torrflix/torrflix/internal/netbind"
	"github.com/torrflix/torrflix/internal/settings"
	"github.com/torrflix/torrflix/internal/store"
)

// Cache TTLs from the plan.
const (
	TTLMeta    = 7 * 24 * time.Hour
	TTLCatalog = 6 * time.Hour
	TTLSearch  = time.Hour
)

// Service is the metadata hub.
type Service struct {
	cache    *store.KV[store.MetaEntry]
	settings *settings.Store
	hc       *http.Client
	ua       string
	sf       singleflight.Group

	// misses are titles recently not found (key → until when), so a
	// wrong-type lookup isn't repeated for every release.
	missMu sync.Mutex
	misses map[string]time.Time

	// Base URLs (overridable in tests).
	CinemetaBase string
	TMDBBase     string
	TraktBase    string

	// ImgDir is the on-disk image proxy cache (data_dir/imgcache).
	ImgDir string
	// ExtraImageHost returns the Prowlarr base URL ("http://host:9696", with
	// any base path; "" when none is set), whose images the proxy also allows.
	ExtraImageHost func(ctx context.Context) string
}

// New builds the service.
func New(db *store.DB, st *settings.Store, version, imgDir string) *Service {
	return &Service{
		cache: db.Meta, settings: st, ua: "TorrFlix/" + version, ImgDir: imgDir,
		hc:           &http.Client{Timeout: 10 * time.Second, Transport: netbind.PlainTransport()},
		CinemetaBase: "https://v3-cinemeta.strem.io",
		TMDBBase:     "https://api.themoviedb.org/3",
		TraktBase:    "https://api.trakt.tv",
	}
}

func (s *Service) getJSON(ctx context.Context, url string, hdr map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", s.ua)
	req.Header.Set("Accept", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return &statusError{host: req.URL.Host, status: resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// statusError is a non-2xx answer from a metadata provider.
type statusError struct {
	host   string
	status int
}

func (e *statusError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.host, e.status) }

// missTTL is how long a title a provider doesn't know is not asked for again.
const missTTL = 10 * time.Minute

// missed reports whether key was recently not found.
func (s *Service) missed(key string) bool {
	s.missMu.Lock()
	defer s.missMu.Unlock()
	until, ok := s.misses[key]
	return ok && time.Now().Before(until)
}

// miss remembers that key was not found, for missTTL.
func (s *Service) miss(key string) {
	s.missMu.Lock()
	defer s.missMu.Unlock()
	now := time.Now()
	if s.misses == nil {
		s.misses = map[string]time.Time{}
	}
	if len(s.misses) >= 1000 {
		for k, until := range s.misses {
			if now.After(until) {
				delete(s.misses, k)
			}
		}
		if len(s.misses) >= 1000 {
			clear(s.misses)
		}
	}
	s.misses[key] = now.Add(missTTL)
}

// cached loads key from the DB cache or computes it (deduplicating concurrent calls).
func cached[T any](ctx context.Context, s *Service, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	if row, ok, _ := s.cache.Get(key); ok && row.ExpiresAt.After(time.Now()) {
		var v T
		if json.Unmarshal(row.Payload, &v) == nil {
			return v, nil
		}
	}
	res, err, _ := s.sf.Do(key, func() (any, error) {
		// Detached from the first caller's cancellation but bounded.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		v, err := fn(cctx)
		if err != nil {
			return nil, err
		}
		if b, err := json.Marshal(v); err == nil {
			_ = s.cache.Put(key, store.MetaEntry{Payload: b, ExpiresAt: time.Now().Add(ttl)})
		}
		return v, nil
	})
	if err != nil {
		// Serve stale on upstream failure.
		if row, ok, _ := s.cache.Get(key); ok {
			var v T
			if json.Unmarshal(row.Payload, &v) == nil {
				return v, nil
			}
		}
		return zero, err
	}
	return res.(T), nil
}

// PurgeExpired deletes expired cache rows.
func (s *Service) PurgeExpired(context.Context) {
	cut := time.Now().Add(-24 * time.Hour)
	_, _ = s.cache.DeleteWhere(func(_ string, e store.MetaEntry) bool { return e.ExpiresAt.Before(cut) })
}
