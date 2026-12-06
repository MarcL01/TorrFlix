// Command diff writes a new versioned migration (Atlas format) by diffing the ent
// schema against an in-memory modernc SQLite dev database.
//
//	go run ./ent/migrate/cmd/diff <name>
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"ariga.io/atlas/sql/migrate"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"

	"github.com/torrflix/torrflix/internal/db"

	entmigrate "github.com/torrflix/torrflix/ent/migrate"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: diff <name>")
	}
	dir, err := migrate.NewLocalDir("ent/migrate/migrations")
	if err != nil {
		log.Fatalf("migrations dir (run from repo root): %v", err)
	}
	db.RegisterDriver()
	d, err := db.OpenDSN("file:dev?mode=memory&_pragma=foreign_keys(1)", "")
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	drv := entsql.OpenDB(dialect.SQLite, d.SQL)
	err = entmigrate.NewSchema(drv).NamedDiff(context.Background(), os.Args[1],
		schema.WithDir(dir), schema.WithMigrationMode(schema.ModeInspect), schema.WithDialect(dialect.SQLite), schema.WithFormatter(migrate.DefaultFormatter), schema.WithForeignKeys(true))
	if err != nil {
		log.Fatalf("diff: %v", err)
	}
	fmt.Println("migration written")
}
