package pgstore

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migration is one forward-only schema change. Frameworks with their own
// migration runner (such as the Laravel Go adapter) wrap Migrations() instead
// of calling Migrate.
type Migration struct {
	Version    int      // from the file name: 0001_init.sql -> 1
	Name       string   // "init"
	SQL        string   // the whole script
	Statements []string // SQL split into single statements, for runners that execute one at a time
}

// Migrations returns Jatigi's schema migrations in order.
func Migrations() []Migration {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		panic(err) // embedded at build time; cannot fail
	}
	var out []Migration
	for _, e := range entries {
		base := strings.TrimSuffix(e.Name(), ".sql")
		num, name, ok := strings.Cut(base, "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil {
			panic(fmt.Sprintf("pgstore: bad migration file name %q", e.Name()))
		}
		body, _ := migrationFiles.ReadFile("migrations/" + e.Name())
		out = append(out, Migration{Version: v, Name: name, SQL: string(body), Statements: splitStatements(string(body))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

// Migrate applies every migration not yet recorded in jatigi_schema_migrations,
// in one transaction. A transaction-level advisory lock keeps concurrent
// instances from migrating at the same time. Run it as the role that owns the
// schema, not as the application role.
func Migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Lock key: an arbitrary constant, "jatigi" in ASCII.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(106097116105103105)`); err != nil {
		return fmt.Errorf("pgstore: locking migrations: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS jatigi_schema_migrations (
		version    integer     PRIMARY KEY,
		name       text        NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("pgstore: creating migrations table: %w", err)
	}
	for _, m := range Migrations() {
		var done bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM jatigi_schema_migrations WHERE version = $1)`, m.Version,
		).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		for _, stmt := range m.Statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("pgstore: migration %04d_%s: %w", m.Version, m.Name, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO jatigi_schema_migrations (version, name) VALUES ($1, $2)`, m.Version, m.Name,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}
