package store

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func open(t *testing.T) *DB {
	t.Helper()
	d, err := OpenTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestStoreCRUD(t *testing.T) {
	d := open(t)
	a := &Torrent{InfoHash: "aa", Status: StatusQueued, Files: []TorrentFile{{Index: 0, Path: "a.mkv"}}}
	b := &Torrent{InfoHash: "bb", Status: StatusCompleted}
	if err := d.Torrents.Put(a); err != nil {
		t.Fatal(err)
	}
	if err := d.Torrents.Put(b); err != nil {
		t.Fatal(err)
	}
	if a.ID != 1 || b.ID != 2 {
		t.Fatalf("ids %d %d", a.ID, b.ID)
	}
	got, err := d.Torrents.Get(1)
	if err != nil || got.InfoHash != "aa" || len(got.Files) != 1 || got.Files[0].Path != "a.mkv" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := d.Torrents.Get(9); !IsNotFound(err) {
		t.Fatalf("missing: %v", err)
	}
	done, _ := d.Torrents.Filter(func(t *Torrent) bool { return t.Status == StatusCompleted })
	if len(done) != 1 || done[0].ID != 2 {
		t.Fatalf("filter: %+v", done)
	}
	up, err := d.Torrents.Update(1, func(t *Torrent) error { t.Status = StatusPaused; return nil })
	if err != nil || up.Status != StatusPaused {
		t.Fatalf("update: %+v %v", up, err)
	}
	if n, _ := d.Torrents.Count(nil); n != 2 {
		t.Fatalf("count %d", n)
	}
	if err := d.Torrents.Delete(1); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Torrents.Count(nil); n != 1 {
		t.Fatalf("count after delete %d", n)
	}
	// IDs are never reused.
	c := &Torrent{InfoHash: "cc"}
	_ = d.Torrents.Put(c)
	if c.ID != 3 {
		t.Fatalf("reused id %d", c.ID)
	}
}

func TestStoreUnique(t *testing.T) {
	d := open(t)
	if err := d.Profiles.Put(&Profile{Name: "Kids"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Profiles.Put(&Profile{Name: "kids"}); !IsConflict(err) {
		t.Fatalf("case-insensitive name clash: %v", err)
	}
	p, _ := d.Profiles.First(func(p *Profile) bool { return p.Name == "Kids" })
	p.Avatar = "blue" // saving a record over itself is no clash
	if err := d.Profiles.Put(p); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Profiles.Count(nil); n != 1 {
		t.Fatalf("count %d", n)
	}
	// Renaming into a clash is caught; renaming freely is fine.
	other := &Profile{Name: "Guest"}
	if err := d.Profiles.Put(other); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Profiles.Update(other.ID, func(p *Profile) error { p.Name = "KIDS"; return nil }); !IsConflict(err) {
		t.Fatalf("rename into a clash: %v", err)
	}
	if _, err := d.Profiles.Update(other.ID, func(p *Profile) error { p.Name = "Guests"; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateIsAtomic(t *testing.T) {
	d := open(t)
	p := &Profile{Name: "A"}
	_ = d.Profiles.Put(p)
	_ = d.Progress.Put(&WatchProgress{ProfileID: p.ID, TorrentID: 1})
	boom := errors.New("boom")
	err := d.Update(func(tx *bolt.Tx) error {
		if _, err := d.Progress.In(tx).DeleteWhere(func(w *WatchProgress) bool { return w.ProfileID == p.ID }); err != nil {
			return err
		}
		return boom // the delete above must roll back
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if n, _ := d.Progress.Count(nil); n != 1 {
		t.Fatalf("rolled back delete went through: %d", n)
	}
}

func TestMigrationsAndReopen(t *testing.T) {
	dir := t.TempDir()
	d, err := OpenTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := d.SchemaVersion(); v != len(migrations) {
		t.Fatalf("version %d", v)
	}
	_ = d.Users.Put(&User{Username: "admin", CreatedAt: time.Now()})
	d.Close()

	d, err = OpenTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Users.Count(nil); n != 1 {
		t.Fatalf("data lost on reopen: %d", n)
	}
	// A database from a newer TorrFlix is refused.
	_ = d.bolt.Update(func(tx *bolt.Tx) error {
		raw := make([]byte, 8)
		binary.BigEndian.PutUint64(raw, uint64(len(migrations)+1))
		return tx.Bucket([]byte(bMeta)).Put(keySchemaVersion, raw)
	})
	d.Close()
	if _, err := OpenTemp(dir); err == nil {
		t.Fatal("opened a newer schema")
	}
}

func TestKV(t *testing.T) {
	d := open(t)
	old := time.Now().Add(-48 * time.Hour)
	_ = d.Meta.Put("a", MetaEntry{Payload: []byte("x"), ExpiresAt: old})
	_ = d.Meta.Put("b", MetaEntry{Payload: []byte("y"), ExpiresAt: time.Now().Add(time.Hour)})
	if v, ok, err := d.Meta.Get("b"); err != nil || !ok || string(v.Payload) != "y" {
		t.Fatalf("get: %+v %v %v", v, ok, err)
	}
	if _, ok, _ := d.Meta.Get("zz"); ok {
		t.Fatal("missing key found")
	}
	n, err := d.Meta.DeleteWhere(func(_ string, v MetaEntry) bool { return v.ExpiresAt.Before(time.Now()) })
	if err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if _, ok, _ := d.Meta.Get("a"); ok {
		t.Fatal("expired entry kept")
	}
}

func TestWatchProgressFinished(t *testing.T) {
	for _, c := range []struct {
		pos, dur float64
		finished bool
		resume   float64
	}{
		{0, 7200, false, 0},       // not started
		{3, 7200, false, 0},       // barely started: start over
		{600, 7200, false, 600},   // ten minutes into a film
		{6900, 7200, true, 0},     // in the credits (last 5%)
		{1260, 1320, true, 0},     // last minute of an episode
		{1200, 1320, false, 1200}, // two minutes left
		{120, 0, false, 120},      // unknown length: resumable, never finished
		{90, 150, true, 0},        // what a buffered-length duration used to cause
	} {
		w := WatchProgress{PositionSec: c.pos, DurationSec: c.dur}
		if w.Finished() != c.finished || w.ResumeAt() != c.resume {
			t.Errorf("%v/%v: finished %v resume %v, want %v %v", c.pos, c.dur, w.Finished(), w.ResumeAt(), c.finished, c.resume)
		}
	}
}
