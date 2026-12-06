// Package settings stores typed runtime settings (edited in the UI) in the Setting table.
package settings

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	"github.com/torrflix/torrflix/ent"
	entsetting "github.com/torrflix/torrflix/ent/setting"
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
type Store struct{ c *ent.Client }

func New(c *ent.Client) *Store { return &Store{c} }

func (s *Store) get(ctx context.Context, key string, out any) error {
	row, err := s.c.Setting.Query().Where(entsetting.Key(key)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := json.Marshal(row.Value)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (s *Store) set(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	return s.c.Setting.Create().SetKey(key).SetValue(m).
		OnConflictColumns(entsetting.FieldKey).UpdateNewValues().Exec(ctx)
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
