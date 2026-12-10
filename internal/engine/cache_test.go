package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

func TestPlaysCacheMeasuredOnDiskAndEvicted(t *testing.T) {
	f := newFixture(t, "x.mkv", false)
	e := f.eng
	ctx := context.Background()
	put := func(ih string, size int, age time.Duration) *store.Torrent {
		dir := filepath.Join(e.playsDir(), ih)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "film.mkv"), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		// The counters in the database say nothing was downloaded: the disk is what counts.
		r := &store.Torrent{InfoHash: ih, Mode: store.ModePlay, Status: store.StatusQueued, SaveDir: dir,
			LastAccessedAt: time.Now().Add(-age)}
		if err := e.db.Torrents.Put(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	old := put("aa", 600<<10, 2*time.Hour)
	recent := put("bb", 600<<10, time.Hour)
	conv := filepath.Join(e.ConvertedDir(), "bb", "0-copy")
	_ = os.MkdirAll(conv, 0o755)
	_ = os.WriteFile(filepath.Join(conv, "0.m4s"), make([]byte, 100<<10), 0o644)

	if got := e.PlaysCacheUsed(ctx); got < 1300<<10 {
		t.Fatalf("cache used %d, want the ~1.3 MiB on disk", got)
	}
	e.cfg.PlaysCacheMax = 1 << 20 // room for one of the two
	e.Evict(ctx)
	if _, err := os.Stat(old.SaveDir); !os.IsNotExist(err) {
		t.Fatalf("least recently watched kept: %v", err)
	}
	if _, err := os.Stat(recent.SaveDir); err != nil {
		t.Fatalf("recently watched evicted: %v", err)
	}
	if r, _ := e.db.Torrents.Get(old.ID); r.Status != store.StatusRemoved {
		t.Fatalf("evicted row is %q", r.Status)
	}
}

func TestEvictionSparesAPlayBeingReadFromDisk(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dir := filepath.Join(e.playsDir(), "cc")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "film.mkv"), make([]byte, 600<<10), 0o644)
	r := &store.Torrent{InfoHash: "cc", Mode: store.ModePlay, Status: store.StatusCompleted, SaveDir: dir,
		Files: []store.TorrentFile{{Path: "film.mkv", Size: 600 << 10, BytesCompleted: 600 << 10, Priority: 1}}}
	_ = e.db.Torrents.Put(r)
	m, err := e.OpenFile(ctx, r.ID, 0) // finished: served from disk, no live handle
	if err != nil {
		t.Fatal(err)
	}
	age := func() {
		_ = e.set(r.ID, func(t *store.Torrent) { t.LastAccessedAt = time.Now().Add(-time.Hour) })
	}
	age() // a long single stream: opened an hour ago
	e.cfg.PlaysCacheMax = 100 << 10
	e.Evict(ctx)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("evicted while being watched: %v", err)
	}
	if got, _ := e.db.Torrents.Get(r.ID); got.Status == store.StatusRemoved {
		t.Fatal("marked evicted while being watched")
	}
	m.Close()
	e.Evict(ctx) // just watched: not yet
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("evicted right after being watched: %v", err)
	}
	age()
	e.Evict(ctx)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("not evicted once nobody watches it")
	}
}

func TestEvictionCountsConvertedVideo(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dir := filepath.Join(e.playsDir(), "dd")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "film.mkv"), make([]byte, 600<<10), 0o644)
	_ = e.db.Torrents.Put(&store.Torrent{InfoHash: "dd", Mode: store.ModePlay, Status: store.StatusQueued, SaveDir: dir,
		LastAccessedAt: time.Now().Add(-time.Hour)})
	conv := filepath.Join(e.ConvertedDir(), "ee", "0-copy") // a download's converted video
	_ = os.MkdirAll(conv, 0o755)
	_ = os.WriteFile(filepath.Join(conv, "0.m4s"), make([]byte, 600<<10), 0o644)
	e.cfg.PlaysCacheMax = 1 << 20 // each fits; both don't
	e.Evict(ctx)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("converted video not counted against the cache size")
	}
}
