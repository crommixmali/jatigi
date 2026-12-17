package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"

	"github.com/crommixmali/jatigi"
)

// ErrUnsafeRole means the database role can bypass row-level security, so
// tenant isolation would silently not apply.
var ErrUnsafeRole = errors.New("pgstore: database role bypasses row-level security")

var identRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}(\.[a-z_][a-z0-9_]{0,62})?$`)

// RLSStatements returns the SQL that puts a tenant-owned table under
// row-level security. The table must have a tenant_id uuid column.
//
// The statements:
//   - enable and force row-level security (FORCE applies it to the table
//     owner too);
//   - add a policy letting a transaction see and write only rows of its own
//     tenant (no tenant set: no rows);
//   - default tenant_id to the current tenant, so inserts can omit it.
//
// table is a lowercase identifier, optionally schema-qualified ("notes",
// "app.notes"); anything else is rejected rather than quoted.
func RLSStatements(table string) ([]string, error) {
	if !identRe.MatchString(table) {
		return nil, fmt.Errorf("pgstore: invalid table name %q", table)
	}
	return []string{
		fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, table),
		fmt.Sprintf(`ALTER TABLE %s FORCE ROW LEVEL SECURITY`, table),
		fmt.Sprintf(`CREATE POLICY jatigi_tenant_isolation ON %s
    USING (tenant_id = jatigi_current_tenant())
    WITH CHECK (tenant_id = jatigi_current_tenant())`, table),
		fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN tenant_id SET DEFAULT jatigi_current_tenant()`, table),
	}, nil
}

// Execer is satisfied by *sql.DB and *sql.Tx.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// EnableRLS runs RLSStatements(table). Call it from a migration, as the role
// that owns the table.
func EnableRLS(ctx context.Context, db Execer, table string) error {
	stmts, err := RLSStatements(table)
	if err != nil {
		return err
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("pgstore: enabling RLS on %s: %w", table, err)
		}
	}
	return nil
}

// VerifyRole returns ErrUnsafeRole if the role db connects as is a superuser
// or has BYPASSRLS: PostgreSQL skips row-level security for such roles even
// on FORCE tables. Call it at application start-up.
func VerifyRole(ctx context.Context, db *sql.DB) error {
	var role string
	var super, bypass bool
	err := db.QueryRowContext(ctx,
		`SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`,
	).Scan(&role, &super, &bypass)
	if err != nil {
		return fmt.Errorf("pgstore: checking role: %w", err)
	}
	if super || bypass {
		return fmt.Errorf("%w: %q (superuser=%t, bypassrls=%t); connect the application as a plain role",
			ErrUnsafeRole, role, super, bypass)
	}
	return nil
}

// InTenant runs fn in a transaction scoped to the tenant carried by ctx: every
// row-level-security table then shows and accepts only that tenant's rows.
// It returns jatigi.ErrNoTenant if ctx carries no tenant. The transaction
// commits if fn returns nil and rolls back otherwise.
func InTenant(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	t, ok := jatigi.FromContext(ctx)
	if !ok {
		return jatigi.ErrNoTenant
	}
	return InTenantID(ctx, db, t.ID, fn)
}

// InTenantID is InTenant for an explicit tenant ID, for code without a
// request context such as queue jobs.
func InTenantID(ctx context.Context, db *sql.DB, id jatigi.ID, fn func(*sql.Tx) error) (err error) {
	if _, err := jatigi.ParseID(string(id)); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback()
			panic(p)
		}
		if err != nil {
			tx.Rollback()
		}
	}()
	// is_local = true: the setting ends with the transaction, so a pooled
	// connection can never carry this tenant into another request.
	if _, err = tx.ExecContext(ctx, `SELECT set_config('jatigi.tenant_id', $1, true)`, string(id)); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
