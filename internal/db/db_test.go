package db

import (
	"context"
	"testing"
)

func TestMigrateUpFromEmpty(t *testing.T) {
	d, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	if err := d.Migrate(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx, "test"); err != nil { // idempotent
		t.Fatal(err)
	}
	if _, err := d.Client.User.Create().SetUsername("a").SetPasswordHash("x").Save(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"indexers", "meta_caches", "profiles", "sessions", "settings", "torrents", "torrent_files", "watch_progresses"} {
		var n int
		if err := d.SQL.QueryRow("SELECT count(*) FROM " + tbl).Scan(&n); err != nil {
			t.Fatalf("%s: %v", tbl, err)
		}
	}
}

func TestMigrateProfilesUpgrade(t *testing.T) {
	d, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	// Bring the database to the pre-profiles revision and add legacy data.
	if err := d.migrateN(ctx, "test", 1); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO users (username, password_hash, created_at) VALUES ('a-very-long-username-that-exceeds-the-limit', 'x', CURRENT_TIMESTAMP)",
		"INSERT INTO torrents (info_hash, mode, added_at, last_accessed_at) VALUES ('h', 'play', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
		"INSERT INTO watch_progresses (file_index, position_sec, duration_sec, updated_at, torrent_progress, user_progress) VALUES (3, 42, 100, CURRENT_TIMESTAMP, 1, 1)",
	} {
		if _, err := d.SQL.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := d.Migrate(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	ps, err := d.Client.Profile.Query().All(ctx)
	if err != nil || len(ps) != 1 {
		t.Fatalf("profiles: %v %v", ps, err)
	}
	p := ps[0]
	if !p.IsOwner || p.Avatar != "crimson" || p.Name != "a-very-long-username-tha" {
		t.Fatalf("owner profile: %+v", p)
	}
	wps, err := d.Client.WatchProgress.Query().WithProfile().All(ctx)
	if err != nil || len(wps) != 1 {
		t.Fatalf("progress: %v %v", wps, err)
	}
	if wps[0].Edges.Profile.ID != p.ID || wps[0].FileIndex != 3 || wps[0].PositionSec != 42 {
		t.Fatalf("progress not moved: %+v", wps[0])
	}
	// Deleting the profile cascades to its progress.
	if err := d.Client.Profile.DeleteOneID(p.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Client.WatchProgress.Query().Count(ctx); n != 0 {
		t.Fatalf("progress should cascade, have %d", n)
	}
}

func TestMigrateProfilesUpgradeNoUser(t *testing.T) {
	d, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	if err := d.migrateN(ctx, "test", 1); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Client.Profile.Query().Count(ctx); n != 0 {
		t.Fatalf("no user, no profile expected, got %d", n)
	}
}
