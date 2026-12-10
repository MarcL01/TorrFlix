package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// FileName is the database file inside the data directory.
const FileName = "torrflix.bolt"

// DB is the open database and its typed stores.
type DB struct {
	bolt *bolt.DB
	Path string

	Users    *Store[User]
	Sessions *Store[Session]
	Profiles *Store[Profile]
	Indexers *Store[Indexer]
	Torrents *Store[Torrent]
	Progress *Store[WatchProgress]
	Kept     *Store[KeptFiles]
	Settings *KV[json.RawMessage]
	Meta     *KV[MetaEntry]
}

const (
	bMeta     = "meta" // schema_version
	bUsers    = "users"
	bSessions = "sessions"
	bProfiles = "profiles"
	bIndexers = "indexers"
	bTorrents = "torrents"
	bProgress = "progress"
	bSettings = "settings"
	bCache    = "metacache"
	bKept     = "kept"
)

var keySchemaVersion = []byte("schema_version")

// migrations bring the database from schema version i to i+1. Append only:
// never edit or reorder one that has shipped.
var migrations = []func(tx *bolt.Tx) error{
	// 1: the buckets.
	func(tx *bolt.Tx) error {
		for _, b := range []string{bUsers, bSessions, bProfiles, bIndexers, bTorrents, bProgress, bSettings, bCache} {
			if _, err := tx.CreateBucketIfNotExists([]byte(b)); err != nil {
				return err
			}
		}
		return nil
	},
	// 2: files of removed downloads that were kept on disk.
	func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(bKept))
		return err
	},
}

// Open opens (creating if needed) <dataDir>/torrflix.bolt and migrates it.
func Open(dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	return OpenFile(filepath.Join(dataDir, FileName))
}

// OpenFile opens the database at path and migrates it.
func OpenFile(path string) (*DB, error) {
	bdb, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if errors.Is(err, bolt.ErrTimeout) {
		return nil, fmt.Errorf("open %s: another TorrFlix is using it", path)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	d := wrap(bdb, path)
	if err := d.migrate(); err != nil {
		bdb.Close()
		return nil, err
	}
	return d, nil
}

// OpenTemp opens a fresh database in a temporary file (tests).
func OpenTemp(dir string) (*DB, error) { return OpenFile(filepath.Join(dir, FileName)) }

func wrap(bdb *bolt.DB, path string) *DB {
	return &DB{
		bolt: bdb,
		Path: path,
		Users: newStore(bdb, bUsers, func(u *User) *int { return &u.ID },
			Unique[User]{"username", func(u *User) string { return u.Username }}),
		Sessions: newStore(bdb, bSessions, func(s *Session) *int { return &s.ID },
			Unique[Session]{"token", func(s *Session) string { return s.TokenHash }}),
		Profiles: newStore(bdb, bProfiles, func(p *Profile) *int { return &p.ID },
			Unique[Profile]{"name", func(p *Profile) string { return strings.ToLower(p.Name) }}),
		Indexers: newStore(bdb, bIndexers, func(i *Indexer) *int { return &i.ID },
			Unique[Indexer]{"prowlarr id", func(i *Indexer) string { return fmt.Sprint(i.ProwlarrID) }}),
		Torrents: newStore(bdb, bTorrents, func(t *Torrent) *int { return &t.ID },
			Unique[Torrent]{"info hash", func(t *Torrent) string { return t.InfoHash }}),
		Progress: newStore(bdb, bProgress, func(w *WatchProgress) *int { return &w.ID },
			Unique[WatchProgress]{"profile/torrent/file", func(w *WatchProgress) string {
				return fmt.Sprintf("%d/%d/%d", w.ProfileID, w.TorrentID, w.FileIndex)
			}}),
		Kept:     newStore(bdb, bKept, func(k *KeptFiles) *int { return &k.ID }),
		Settings: newKV[json.RawMessage](bdb, bSettings),
		Meta:     newKV[MetaEntry](bdb, bCache),
	}
}

// Close closes the database file.
func (d *DB) Close() error { return d.bolt.Close() }

// Update runs fn in one read-write transaction: use the stores' In(tx) views
// to change several of them together.
func (d *DB) Update(fn func(tx *bolt.Tx) error) error { return d.bolt.Update(fn) }

// View runs fn in one read-only transaction.
func (d *DB) View(fn func(tx *bolt.Tx) error) error { return d.bolt.View(fn) }

// SchemaVersion is the database's schema version.
func (d *DB) SchemaVersion() (v int, err error) {
	err = d.bolt.View(func(tx *bolt.Tx) error { v = schemaVersion(tx); return nil })
	return v, err
}

func schemaVersion(tx *bolt.Tx) int {
	b := tx.Bucket([]byte(bMeta))
	if b == nil {
		return 0
	}
	if raw := b.Get(keySchemaVersion); len(raw) == 8 {
		return int(binary.BigEndian.Uint64(raw))
	}
	return 0
}

// migrate applies the pending migrations, each in its own transaction. An
// existing database is copied to <file>.bak-v<version> first.
func (d *DB) migrate() error {
	cur, err := d.SchemaVersion()
	if err != nil {
		return err
	}
	if cur > len(migrations) {
		return fmt.Errorf("database schema v%d is newer than this TorrFlix understands (v%d): upgrade TorrFlix", cur, len(migrations))
	}
	if cur == len(migrations) {
		return nil
	}
	if cur > 0 {
		bak := fmt.Sprintf("%s.bak-v%d", d.Path, cur)
		if err := d.bolt.View(func(tx *bolt.Tx) error { return tx.CopyFile(bak, 0o600) }); err != nil {
			slog.Warn("database backup before migration failed", "err", err)
		}
	}
	for v := cur; v < len(migrations); v++ {
		err := d.bolt.Update(func(tx *bolt.Tx) error {
			if err := migrations[v](tx); err != nil {
				return err
			}
			meta, err := tx.CreateBucketIfNotExists([]byte(bMeta))
			if err != nil {
				return err
			}
			raw := make([]byte, 8)
			binary.BigEndian.PutUint64(raw, uint64(v+1))
			return meta.Put(keySchemaVersion, raw)
		})
		if err != nil {
			return fmt.Errorf("database migration to v%d: %w", v+1, err)
		}
	}
	return nil
}
