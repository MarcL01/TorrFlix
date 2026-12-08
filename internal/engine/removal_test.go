package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

func hash(c string) string { return strings.Repeat(c, 40) }

func write(t *testing.T, p string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestSweepRemovesOnlyOrphanedCacheData(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	root, conv := e.playsDir(), e.ConvertedDir()
	old := time.Now().Add(-time.Hour)
	aged := func(p string) string {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}
	owned := filepath.Join(root, hash("a"))
	write(t, filepath.Join(owned, "film.mkv"), 10)
	aged(owned)
	if err := e.db.Torrents.Put(&store.Torrent{InfoHash: hash("a"), Mode: store.ModePlay, Status: store.StatusQueued, SaveDir: owned}); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(root, hash("b"))
	write(t, filepath.Join(orphan, "film.mkv"), 10)
	aged(orphan)
	fresh := filepath.Join(root, hash("c")) // a play being added right now
	write(t, filepath.Join(fresh, "film.mkv"), 10)
	other := filepath.Join(root, "not-a-torrent")
	write(t, filepath.Join(other, "keep.txt"), 10)
	aged(other)
	convKnown := filepath.Join(conv, hash("a"))
	write(t, filepath.Join(convKnown, "0.m4s"), 10)
	aged(convKnown)
	convOrphan := filepath.Join(conv, hash("d"))
	write(t, filepath.Join(convOrphan, "0.m4s"), 10)
	aged(convOrphan)

	e.sweepCache()
	for p, want := range map[string]bool{owned: true, orphan: false, fresh: true, other: true, convKnown: true, convOrphan: false} {
		if got := exists(p); got != want {
			t.Errorf("%s exists=%v, want %v", filepath.Base(p), got, want)
		}
	}
}

func TestRemovingKeepsRecordOfFilesLeftOnDisk(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dl := e.cfg.DownloadsDir
	write(t, filepath.Join(dl, "Show", "e1.mkv"), 1000)
	write(t, filepath.Join(dl, "Show", "e2.mkv.part"), 500) // unfinished
	write(t, filepath.Join(dl, "Show", "mine.txt"), 7)      // not the torrent's
	row := &store.Torrent{InfoHash: hash("e"), Name: "Show", Mode: store.ModeDownload, Status: store.StatusPaused, SaveDir: dl,
		Files: []store.TorrentFile{{Index: 0, Path: "Show/e1.mkv"}, {Index: 1, Path: "Show/e2.mkv"}, {Index: 2, Path: "Show/e3.mkv"}}}
	if err := e.db.Torrents.Put(row); err != nil {
		t.Fatal(err)
	}
	if err := e.Delete(ctx, row.ID, false); err != nil {
		t.Fatal(err)
	}
	kept, err := e.Kept()
	if err != nil || len(kept) != 1 {
		t.Fatalf("kept = %+v, %v; want one entry", kept, err)
	}
	if k := kept[0]; k.Files != 2 || k.Size != 1500 || k.Name != "Show" {
		t.Fatalf("kept entry %+v, want 2 files of 1500 bytes", k)
	}
	if err := e.DeleteKept(kept[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dl, "Show", "e1.mkv")) || exists(filepath.Join(dl, "Show", "e2.mkv.part")) {
		t.Fatal("kept files still on disk")
	}
	if !exists(filepath.Join(dl, "Show", "mine.txt")) {
		t.Fatal("deleted a file that was not the torrent's")
	}
	if kept, _ := e.Kept(); len(kept) != 0 {
		t.Fatalf("still listed: %+v", kept)
	}
}

func TestKeptEntriesForgottenWhenFilesGone(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	dl := e.cfg.DownloadsDir
	p := filepath.Join(dl, "film.mkv")
	write(t, p, 10)
	row := &store.Torrent{InfoHash: hash("f"), Mode: store.ModeDownload, SaveDir: dl, Files: []store.TorrentFile{{Path: "film.mkv"}}}
	_ = e.db.Torrents.Put(row)
	if err := e.Delete(context.Background(), row.ID, false); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(p) // deleted by hand
	if kept, _ := e.Kept(); len(kept) != 0 {
		t.Fatalf("listed files that are gone: %+v", kept)
	}
	if n, _ := e.db.Kept.Count(nil); n != 0 {
		t.Fatalf("%d records left", n)
	}
}

func TestRemovingAPlayAlwaysClearsItsCacheData(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	dir := filepath.Join(e.playsDir(), hash("9"))
	write(t, filepath.Join(dir, "film.mkv"), 10)
	row := &store.Torrent{InfoHash: hash("9"), Mode: store.ModePlay, SaveDir: dir, Files: []store.TorrentFile{{Path: "film.mkv"}}}
	_ = e.db.Torrents.Put(row)
	if err := e.Delete(context.Background(), row.ID, false); err != nil {
		t.Fatal(err)
	}
	if exists(dir) {
		t.Fatal("cache data left behind")
	}
	if n, _ := e.db.Kept.Count(nil); n != 0 {
		t.Fatal("cache data recorded as kept")
	}
}

func TestInsideRejectsEscapingPaths(t *testing.T) {
	dir := filepath.Join("data", "dl")
	for p, want := range map[string]bool{
		filepath.Join(dir, "a", "b.mkv"):         true,
		filepath.Join(dir, "..", "other.mkv"):    false,
		filepath.Join(dir, "..", "dl2", "x.mkv"): false,
		dir:                                      false,
		filepath.Join(dir, "a", "..", "..", "x"): false,
	} {
		if got := inside(dir, p); got != want {
			t.Errorf("inside(%q) = %v, want %v", p, got, want)
		}
	}
}
