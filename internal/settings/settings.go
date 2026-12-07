// Package settings stores typed runtime settings (edited in the UI) in the settings bucket.
package settings

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	"github.com/torrflix/torrflix/internal/store"
)

const (
	keyProwlarr = "prowlarr"
	keyMetadata = "metadata"
	keyIndexers = "indexers"
	keySecret   = "server_secret"
)

type ProwlarrSettings struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey"`
}

type MetadataSettings struct {
	TMDBKey       string `json:"tmdbKey"`
	TraktClientID string `json:"traktClientId"`
}

type IndexerSelection struct {
	Excluded []int `json:"excluded"`
}

// Store reads and writes settings.
type Store struct{ kv *store.KV[json.RawMessage] }

func New(db *store.DB) *Store { return &Store{db.Settings} }

func (s *Store) get(_ context.Context, key string, out any) error {
	raw, ok, err := s.kv.Get(key)
	if err != nil || !ok {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (s *Store) set(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.kv.Put(key, b)
}

func (s *Store) Prowlarr(ctx context.Context) (v ProwlarrSettings, err error) {
	err = s.get(ctx, keyProwlarr, &v)
	return
}
func (s *Store) SetProwlarr(ctx context.Context, v ProwlarrSettings) error {
	return s.set(ctx, keyProwlarr, v)
}

func (s *Store) Metadata(ctx context.Context) (v MetadataSettings, err error) {
	err = s.get(ctx, keyMetadata, &v)
	return
}
func (s *Store) SetMetadata(ctx context.Context, v MetadataSettings) error {
	return s.set(ctx, keyMetadata, v)
}

func (s *Store) IndexerSelection(ctx context.Context) (v IndexerSelection, err error) {
	err = s.get(ctx, keyIndexers, &v)
	return
}
func (s *Store) SetIndexerSelection(ctx context.Context, v IndexerSelection) error {
	return s.set(ctx, keyIndexers, v)
}

// Secret returns the persistent server secret (used to sign stream tokens), creating it on first use.
func (s *Store) Secret(ctx context.Context) ([]byte, error) {
	var m struct {
		Secret string `json:"secret"`
	}
	if err := s.get(ctx, keySecret, &m); err != nil {
		return nil, err
	}
	if m.Secret != "" {
		if b, err := base64.RawURLEncoding.DecodeString(m.Secret); err == nil && len(b) >= 32 {
			return b, nil
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	m.Secret = base64.RawURLEncoding.EncodeToString(b)
	if err := s.set(ctx, keySecret, m); err != nil {
		return nil, err
	}
	return b, nil
}
