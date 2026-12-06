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
	for _, tbl := range []string{"indexers", "meta_caches", "sessions", "settings", "torrents", "torrent_files", "watch_progresses"} {
		var n int
		if err := d.SQL.QueryRow("SELECT count(*) FROM " + tbl).Scan(&n); err != nil {
			t.Fatalf("%s: %v", tbl, err)
		}
	}
}
