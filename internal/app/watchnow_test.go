package app

import (
	"testing"
	"time"

	"github.com/torrflix/torrflix/internal/store"
)

func TestWatchNowListsStreamableDownloadsOnePerTitle(t *testing.T) {
	e := setup(t)
	e.json(t, "POST", "/api/setup", map[string]string{"username": "admin", "password": "pw-long-enough"}, 200, nil)
	now := time.Now()
	video := []store.TorrentFile{{Index: 0, Path: "a.mkv", Size: 100, IsVideo: true, Priority: 1}}
	str := func(s string) *string { return &s }
	put := func(ih, imdb, mode, status string, done int64, ago time.Duration, files []store.TorrentFile) *store.Torrent {
		r := &store.Torrent{InfoHash: ih, Name: "n-" + ih, Mode: mode, Status: status, Size: 100, BytesCompleted: done,
			AddedAt: now.Add(-ago), LastAccessedAt: now.Add(-ago), Files: files}
		if imdb != "" {
			r.ImdbID = str(imdb)
		}
		if err := e.app.DB.Torrents.Put(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	full := put("a1", "tt1", store.ModeDownload, store.StatusCompleted, 100, 3*time.Hour, video)
	put("a2", "tt1", store.ModeDownload, store.StatusDownloading, 50, time.Hour, video) // newer, less complete copy
	put("b", "tt2", store.ModeDownload, store.StatusPaused, 10, 2*time.Hour, video)
	put("c", "tt3", store.ModeDownload, store.StatusFetchingMetadata, 0, 0, nil)
	put("d", "tt4", store.ModeDownload, store.StatusError, 0, 0, video)
	put("e", "tt5", store.ModeDownload, store.StatusCompleted, 100, 0, []store.TorrentFile{{Path: "a.iso", IsVideo: false, Priority: 1}})
	put("f", "tt6", store.ModePlay, store.StatusCompleted, 100, 0, video)
	loose := put("g", "", store.ModeDownload, store.StatusCompleted, 100, time.Minute, video)

	var items []struct {
		ImdbID    string
		TorrentID *int
		Progress  *float64
	}
	e.json(t, "GET", "/api/catalog/watch-now", nil, 200, &items)
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(items), items)
	}
	if items[0].ImdbID != "" || *items[0].TorrentID != loose.ID {
		t.Errorf("first should be the most recently used (the unmatched one): %+v", items[0])
	}
	if items[1].ImdbID != "tt1" || *items[1].TorrentID != full.ID || *items[1].Progress != 1 {
		t.Errorf("tt1 should be second (used an hour ago) with its complete copy: %+v", items[1])
	}
	if items[2].ImdbID != "tt2" {
		t.Errorf("third should be tt2: %+v", items[2])
	}

	var home struct {
		Rows []struct {
			ID, Title string
			Items     []any
		}
	}
	e.json(t, "GET", "/api/catalog/home", nil, 200, &home)
	for _, r := range home.Rows {
		if r.ID == "downloads" {
			if r.Title != "Watch Now" || len(r.Items) != 3 {
				t.Fatalf("home row %q has %d items", r.Title, len(r.Items))
			}
			return
		}
	}
	t.Fatal("no Watch Now row on the home page")
}
