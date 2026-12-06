// Package meta provides Cinemeta / TMDB / Trakt metadata with a DB cache, release
// grouping, and the allowlisted image proxy.
package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/torrflix/torrflix/ent"
	entmetacache "github.com/torrflix/torrflix/ent/metacache"
	"github.com/torrflix/torrflix/internal/netbind"
	"github.com/torrflix/torrflix/internal/settings"
)

// Cache TTLs from the plan.
const (
	TTLMeta    = 7 * 24 * time.Hour
	TTLCatalog = 6 * time.Hour
	TTLSearch  = time.Hour
)

// Service is the metadata hub.
type Service struct {
	db       *ent.Client
	settings *settings.Store
	hc       *http.Client
	ua       string
	sf       singleflight.Group

	// Base URLs (overridable in tests).
	CinemetaBase string
	TMDBBase     string
	TraktBase    string

	// ImgDir is the on-disk image proxy cache (data_dir/imgcache).
	ImgDir string
	// ExtraImageHosts are additionally allowlisted hosts (e.g. the Prowlarr host).
	ExtraImageHost func(ctx context.Context) string
}

// New builds the service.
func New(db *ent.Client, st *settings.Store, version, imgDir string) *Service {
	return &Service{
		db: db, settings: st, ua: "TorrFlix/" + version, ImgDir: imgDir,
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
		return fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// cached loads key from the DB cache or computes it (deduplicating concurrent calls).
func cached[T any](ctx context.Context, s *Service, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	if row, err := s.db.MetaCache.Query().Where(entmetacache.Key(key), entmetacache.ExpiresAtGT(time.Now())).Only(ctx); err == nil {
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
			_ = s.db.MetaCache.Create().SetKey(key).SetPayload(b).SetExpiresAt(time.Now().Add(ttl)).
				OnConflictColumns(entmetacache.FieldKey).UpdateNewValues().Exec(cctx)
		}
		return v, nil
	})
	if err != nil {
		// Serve stale on upstream failure.
		if row, e2 := s.db.MetaCache.Query().Where(entmetacache.Key(key)).Only(ctx); e2 == nil {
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
func (s *Service) PurgeExpired(ctx context.Context) {
	_, _ = s.db.MetaCache.Delete().Where(entmetacache.ExpiresAtLT(time.Now().Add(-24 * time.Hour))).Exec(ctx)
}
