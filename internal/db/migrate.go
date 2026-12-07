package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"ariga.io/atlas/sql/migrate"
	"ariga.io/atlas/sql/sqlite"

	"github.com/torrflix/torrflix/ent/migrate/migrations"
)

const revisionsTable = "atlas_schema_revisions"

// Migrate applies pending embedded migrations. Before applying anything to an
// existing database it copies the DB file to torrflix.db.bak-<version>.
func (d *DB) Migrate(ctx context.Context, version string) error { return d.migrateN(ctx, version, 0) }

// migrateN applies at most n pending migrations (0 = all).
func (d *DB) migrateN(ctx context.Context, version string, n int) error {
	dir := &migrate.MemDir{}
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == "embed.go" {
			continue
		}
		b, err := migrations.FS.ReadFile(e.Name())
		if err != nil {
			return err
		}
		if err := dir.WriteFile(e.Name(), b); err != nil {
			return err
		}
	}
	if err := migrate.Validate(dir); err != nil {
		return fmt.Errorf("migration directory is corrupt: %w", err)
	}
	drv, err := sqlite.Open(d.SQL)
	if err != nil {
		return err
	}
	rrw := &revisions{db: d.SQL}
	ex, err := migrate.NewExecutor(drv, dir, rrw, migrate.WithOperatorVersion("torrflix "+version))
	if err != nil {
		return err
	}
	pending, err := ex.Pending(ctx)
	if errors.Is(err, migrate.ErrNoPendingFiles) {
		return nil
	}
	if err != nil {
		return err
	}
	if d.Path != "" && fileExists(d.Path) && hasRevisions(ctx, d.SQL) {
		if err := d.backup(ctx, version); err != nil {
			slog.Warn("database backup before migration failed", "err", err)
		}
	}
	slog.Info("applying database migrations", "pending", len(pending))
	if err := ex.ExecuteN(ctx, n); err != nil && !errors.Is(err, migrate.ErrNoPendingFiles) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

func hasRevisions(ctx context.Context, db *sql.DB) bool {
	var n int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+revisionsTable).Scan(&n)
	return err == nil && n > 0
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func (d *DB) backup(ctx context.Context, version string) error {
	if _, err := d.SQL.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	dst := d.Path + ".bak-" + strings.NewReplacer("/", "_", " ", "_").Replace(version)
	in, err := os.Open(d.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// revisions is a migrate.RevisionReadWriter on a plain table.
type revisions struct{ db *sql.DB }

func (r *revisions) Ident() *migrate.TableIdent { return &migrate.TableIdent{Name: revisionsTable} }

func (r *revisions) init(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+revisionsTable+` (
		version TEXT PRIMARY KEY, description TEXT NOT NULL, type INTEGER NOT NULL,
		applied INTEGER NOT NULL, total INTEGER NOT NULL, executed_at DATETIME NOT NULL,
		execution_time INTEGER NOT NULL, error TEXT, error_stmt TEXT, hash TEXT NOT NULL,
		partial_hashes TEXT, operator_version TEXT NOT NULL)`)
	return err
}

const revCols = "version, description, type, applied, total, executed_at, execution_time, COALESCE(error,''), COALESCE(error_stmt,''), hash, COALESCE(partial_hashes,''), operator_version"

func scanRev(sc interface{ Scan(...any) error }) (*migrate.Revision, error) {
	var (
		rv      migrate.Revision
		typ     int
		execNs  int64
		partial string
	)
	if err := sc.Scan(&rv.Version, &rv.Description, &typ, &rv.Applied, &rv.Total, &rv.ExecutedAt, &execNs, &rv.Error, &rv.ErrorStmt, &rv.Hash, &partial, &rv.OperatorVersion); err != nil {
		return nil, err
	}
	rv.Type = migrate.RevisionType(typ)
	rv.ExecutionTime = time.Duration(execNs)
	if partial != "" {
		rv.PartialHashes = strings.Split(partial, ",")
	}
	return &rv, nil
}

func (r *revisions) ReadRevisions(ctx context.Context) ([]*migrate.Revision, error) {
	if err := r.init(ctx); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+revCols+" FROM "+revisionsTable)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*migrate.Revision
	for rows.Next() {
		rv, err := scanRev(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, rows.Err()
}

func (r *revisions) ReadRevision(ctx context.Context, v string) (*migrate.Revision, error) {
	if err := r.init(ctx); err != nil {
		return nil, err
	}
	rv, err := scanRev(r.db.QueryRowContext(ctx, "SELECT "+revCols+" FROM "+revisionsTable+" WHERE version = ?", v))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, migrate.ErrRevisionNotExist
	}
	return rv, err
}

func (r *revisions) WriteRevision(ctx context.Context, rv *migrate.Revision) error {
	if err := r.init(ctx); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, "INSERT OR REPLACE INTO "+revisionsTable+
		" (version, description, type, applied, total, executed_at, execution_time, error, error_stmt, hash, partial_hashes, operator_version) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
		rv.Version, rv.Description, int(rv.Type), rv.Applied, rv.Total, rv.ExecutedAt, int64(rv.ExecutionTime),
		rv.Error, rv.ErrorStmt, rv.Hash, strings.Join(rv.PartialHashes, ","), rv.OperatorVersion)
	return err
}

func (r *revisions) DeleteRevision(ctx context.Context, v string) error {
	if err := r.init(ctx); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, "DELETE FROM "+revisionsTable+" WHERE version = ?", v)
	return err
}
