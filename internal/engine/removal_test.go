package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestKeptFilesATorrentOwnsAreNeitherListedNorDeleted(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dl := e.cfg.DownloadsDir
	film := filepath.Join(dl, "Film", "film.mkv")
	write(t, film, 100)
	old := &store.Torrent{InfoHash: hash("1"), Name: "Film", Mode: store.ModeDownload, Status: store.StatusPaused, SaveDir: dl,
		Files: []store.TorrentFile{{Path: "Film/film.mkv", Size: 100}}}
	_ = e.db.Torrents.Put(old)
	if err := e.Delete(ctx, old.ID, false); err != nil {
		t.Fatal(err)
	}
	k, err := e.db.Kept.First(func(*store.KeptFiles) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	// Another release with the same file names downloads into the same place.
	live := &store.Torrent{InfoHash: hash("2"), Name: "Film", Mode: store.ModeDownload, Status: store.StatusDownloading, SaveDir: dl,
		Files: []store.TorrentFile{{Path: "Film/film.mkv", Size: 100}}}
	_ = e.db.Torrents.Put(live)
	if err := e.DeleteKept(k.ID, true); err != nil {
		t.Fatal(err)
	}
	if !exists(film) {
		t.Fatal("deleted a live torrent's file as a kept one")
	}
	// Removing a third torrent with its files leaves the live one's alone too.
	dup := &store.Torrent{InfoHash: hash("3"), Mode: store.ModeDownload, Status: store.StatusPaused, SaveDir: dl,
		Files: []store.TorrentFile{{Path: "Film/film.mkv", Size: 100}}}
	_ = e.db.Torrents.Put(dup)
	if err := e.Delete(ctx, dup.ID, true); err != nil {
		t.Fatal(err)
	}
	if !exists(film) {
		t.Fatal("removing a torrent with its files deleted another torrent's file")
	}
	// A kept record of files a torrent owns again isn't listed (nor counted).
	_ = e.db.Kept.Put(&store.KeptFiles{InfoHash: hash("1"), SaveDir: dl, Files: []string{"Film/film.mkv"}})
	if kept, _ := e.Kept(); len(kept) != 0 {
		t.Fatalf("listed a live torrent's files as kept: %+v", kept)
	}
}

func TestPromotingAgainReusesKeptFilesAndForgetsTheRecord(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dl := e.cfg.DownloadsDir
	ih := hash("4")
	write(t, filepath.Join(dl, "Film", "film.mkv"), 100) // kept when it was removed before
	_ = e.db.Kept.Put(&store.KeptFiles{InfoHash: ih, SaveDir: dl, Files: []string{"Film/film.mkv"}})
	cache := filepath.Join(e.playsDir(), ih) // watched again since
	write(t, filepath.Join(cache, "Film", "film.mkv"), 100)
	row := &store.Torrent{InfoHash: ih, Name: "Film", Mode: store.ModePlay, Status: store.StatusCompleted, SaveDir: cache,
		Files: []store.TorrentFile{{Path: "Film/film.mkv", Size: 100, BytesCompleted: 100, Priority: 1}}}
	_ = e.db.Torrents.Put(row)
	if err := e.Promote(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	// The move runs in the background (Promote doesn't wait for a copy).
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		r, _ := e.db.Torrents.Get(row.ID)
		if samePath(r.SaveDir, dl) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("save dir %q, want the downloads folder", r.SaveDir)
		}
	}
	if exists(cache) || exists(filepath.Join(dl, "Film", "film.mkv.moved")) {
		t.Fatal("cache copy left behind")
	}
	if !exists(filepath.Join(dl, "Film", "film.mkv")) {
		t.Fatal("file gone")
	}
	if n, _ := e.db.Kept.Count(nil); n != 0 {
		t.Fatal("kept record of what is a download again")
	}
}

func TestRemovingADownloadStillInTheCacheKeepsItsFiles(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	dl := e.cfg.DownloadsDir
	ih := hash("5")
	cache := filepath.Join(e.playsDir(), ih) // promoted while being watched: not moved yet
	write(t, filepath.Join(cache, "Film", "film.mkv"), 100)
	write(t, filepath.Join(cache, "Film", "film.srt.part"), 5)
	mine := filepath.Join(dl, "Film", "film.mkv") // a different file of the user's in the way
	write(t, mine, 50)
	row := &store.Torrent{InfoHash: ih, Name: "Film", Mode: store.ModeDownload, Status: store.StatusDownloading, SaveDir: cache,
		Files: []store.TorrentFile{{Index: 0, Path: "Film/film.mkv", Size: 100}, {Index: 1, Path: "Film/film.srt", Size: 9}}}
	_ = e.db.Torrents.Put(row)
	if err := e.Delete(ctx, row.ID, false); err != nil {
		t.Fatal(err)
	}
	if exists(cache) {
		t.Fatal("left in the cache (the sweep would delete it)")
	}
	if st, err := os.Stat(mine); err != nil || st.Size() != 50 {
		t.Fatalf("the user's file was touched: %v", err)
	}
	if st, err := os.Stat(filepath.Join(dl, "Film", "film (2).mkv")); err != nil || st.Size() != 100 {
		t.Fatalf("film not moved next to it: %v", err)
	}
	kept, err := e.Kept()
	if err != nil || len(kept) != 1 || kept[0].Files != 2 || kept[0].Size != 105 {
		t.Fatalf("kept = %+v, %v; want the 2 moved files (105 bytes)", kept, err)
	}
}

func TestDeleteKeptReportsFilesItCouldNotDelete(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	dl := e.cfg.DownloadsDir
	write(t, filepath.Join(dl, "a.mkv"), 10)
	write(t, filepath.Join(dl, "b.mkv.part"), 10)
	write(t, filepath.Join(dl, "b.mkv", "inside"), 1) // a folder in the way: can't be removed as a file
	k := &store.KeptFiles{InfoHash: hash("6"), SaveDir: dl, Files: []string{"a.mkv", "b.mkv"}}
	_ = e.db.Kept.Put(k)
	err := e.DeleteKept(k.ID, true)
	if !errors.Is(err, ErrPartialDelete) {
		t.Fatalf("err = %v; want ErrPartialDelete", err)
	}
	if exists(filepath.Join(dl, "a.mkv")) || exists(filepath.Join(dl, "b.mkv.part")) {
		t.Fatal("deletable files left")
	}
	got, _ := e.db.Kept.Get(k.ID)
	if got == nil || !slices.Equal(got.Files, []string{"b.mkv"}) {
		t.Fatalf("record = %+v; want just what is left", got)
	}
}

func TestSweepMatchesCacheFoldersByInfoHash(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	root := e.playsDir()
	old := time.Now().Add(-time.Hour)
	ih := hash("7")
	dir := filepath.Join(root, ih)
	write(t, filepath.Join(dir, "film.mkv"), 10)
	_ = os.Chtimes(dir, old, old)
	// The row has the folder under another spelling of the cache folder.
	other := filepath.Join(filepath.Dir(root), "elsewhere", "..", filepath.Base(root), strings.ToUpper(ih))
	_ = e.db.Torrents.Put(&store.Torrent{InfoHash: ih, Mode: store.ModePlay, Status: store.StatusQueued, SaveDir: other})
	e.sweepCache()
	if !exists(dir) {
		t.Fatal("swept a live torrent's data")
	}
}

func TestStaleMetadataTimerCannotDropTheNewHandle(t *testing.T) {
	e := newFixture(t, "x.mkv", false).eng
	ctx := context.Background()
	row, err := e.Add(ctx, AddRequest{Magnet: hash("8"), Mode: store.ModeDownload}) // no peers: waits for metadata
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	h1 := e.handles[row.ID]
	e.mu.Unlock()
	if h1 == nil {
		t.Fatal("not active")
	}
	e.Suspend()
	select {
	case <-h1.stop:
	default:
		t.Fatal("old handle not stopped on suspend")
	}
	if err := e.ResumeClient(); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	h2 := e.handles[row.ID]
	e.mu.Unlock()
	if h2 == nil || h2 == h1 {
		t.Fatal("not re-added with a new handle")
	}
	e.fail(h1, "No peers found") // the old metadata timer going off
	e.mu.Lock()
	still := e.handles[row.ID]
	e.mu.Unlock()
	if still != h2 {
		t.Fatal("the old timer dropped the new handle")
	}
	if r, _ := e.db.Torrents.Get(row.ID); r.Status == "error" {
		t.Fatalf("marked failed by the old timer: %q", r.Error)
	}
}

func TestCopyFileStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	write(t, src, 1<<20)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := copyFile(ctx, src, dst); err == nil {
		t.Fatal("copied despite the cancellation")
	}
	if exists(dst) {
		t.Fatal("partial copy left")
	}
}
