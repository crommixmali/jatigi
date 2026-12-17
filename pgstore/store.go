// Package pgstore is Jatigi's PostgreSQL layer: the tenant and membership
// tables, a jatigi.Store backed by them, and row-level security helpers that
// keep each tenant's rows invisible to every other tenant.
//
// It uses database/sql only, so it works with any PostgreSQL driver (pgx's
// stdlib package, lib/pq) and with frameworks that expose a *sql.DB.
//
// Setup, once per database:
//
//	pgstore.Migrate(ctx, ownerDB)                  // Jatigi's own tables
//	pgstore.EnableRLS(ctx, ownerDB, "projects")    // each tenant-owned table
//
// At start-up, with the application's (non-owner) connection:
//
//	pgstore.VerifyRole(ctx, appDB) // refuse to run as a role that bypasses RLS
//	store := pgstore.New(appDB)
//	handler := jatigi.Middleware(resolver, store)(app)
//
// In handlers:
//
//	err := pgstore.InTenant(r.Context(), appDB, func(tx *sql.Tx) error {
//		_, err := tx.ExecContext(ctx, `INSERT INTO projects (name) VALUES ($1)`, name)
//		return err // tenant_id filled in, other tenants' rows invisible
//	})
package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/crommixmali/jatigi"
)

// ErrNotMember means the user has no membership in the tenant.
var ErrNotMember = errors.New("pgstore: user is not a member of the tenant")

var slugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Store reads and writes Jatigi's landlord tables. It implements jatigi.Store.
type Store struct {
	db *sql.DB
}

var _ jatigi.Store = (*Store)(nil)

// New returns a Store using db.
func New(db *sql.DB) *Store { return &Store{db: db} }

const tenantCols = `t.id::text, t.slug, t.name, t.status, t.plan, t.created_at`

// Lookup finds a tenant by ID, slug or custom domain.
func (s *Store) Lookup(ctx context.Context, key string) (*jatigi.Tenant, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return nil, jatigi.ErrNotFound
	}
	var row *sql.Row
	if id, err := jatigi.ParseID(key); err == nil {
		row = s.db.QueryRowContext(ctx, `SELECT `+tenantCols+` FROM jatigi_tenants t WHERE t.id = $1`, string(id))
	} else {
		row = s.db.QueryRowContext(ctx, `SELECT `+tenantCols+` FROM jatigi_tenants t WHERE t.slug = $1
			UNION ALL
			SELECT `+tenantCols+` FROM jatigi_tenants t JOIN jatigi_tenant_domains d ON d.tenant_id = t.id WHERE d.domain = $1
			LIMIT 1`, key)
	}
	t, err := scanTenant(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, jatigi.ErrNotFound
	}
	return t, err
}

// CreateTenant inserts t. An empty ID is filled with jatigi.NewID, an empty
// Status with active; CreatedAt is set from the database.
func (s *Store) CreateTenant(ctx context.Context, t *jatigi.Tenant) error {
	if t.ID == "" {
		t.ID = jatigi.NewID()
	}
	if t.Status == "" {
		t.Status = jatigi.StatusActive
	}
	t.Slug = strings.ToLower(strings.TrimSpace(t.Slug))
	if !slugRe.MatchString(t.Slug) {
		return fmt.Errorf("pgstore: invalid slug %q: use 1-63 lowercase letters, digits or hyphens", t.Slug)
	}
	return s.db.QueryRowContext(ctx,
		`INSERT INTO jatigi_tenants (id, slug, name, status, plan) VALUES ($1, $2, $3, $4, $5) RETURNING created_at`,
		string(t.ID), t.Slug, t.Name, string(t.Status), t.Plan,
	).Scan(&t.CreatedAt)
}

// AddDomain maps a custom domain to a tenant, for jatigi.Domain resolution.
func (s *Store) AddDomain(ctx context.Context, id jatigi.ID, domain string) error {
	domain = strings.ToLower(strings.Trim(strings.TrimSpace(domain), "."))
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO jatigi_tenant_domains (domain, tenant_id) VALUES ($1, $2)`, domain, string(id))
	return err
}

// SetStatus changes a tenant's status (suspend or reactivate).
func (s *Store) SetStatus(ctx context.Context, id jatigi.ID, st jatigi.Status) error {
	return s.updateOne(ctx, `UPDATE jatigi_tenants SET status = $2 WHERE id = $1`, string(id), string(st))
}

// SetPlan records the tenant's plan key; the billing layer calls it.
func (s *Store) SetPlan(ctx context.Context, id jatigi.ID, plan string) error {
	return s.updateOne(ctx, `UPDATE jatigi_tenants SET plan = $2 WHERE id = $1`, string(id), plan)
}

// AddMember adds a user to a tenant, or changes their role if present.
func (s *Store) AddMember(ctx context.Context, m jatigi.Member) error {
	if !m.Role.AtLeast(jatigi.RoleMember) {
		return fmt.Errorf("pgstore: invalid role %v", m.Role)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO jatigi_members (tenant_id, user_id, role) VALUES ($1, $2, $3)
		 ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
		string(m.TenantID), m.UserID, m.Role.String())
	return err
}

// RemoveMember removes a user from a tenant.
func (s *Store) RemoveMember(ctx context.Context, id jatigi.ID, userID string) error {
	return s.updateOne(ctx, `DELETE FROM jatigi_members WHERE tenant_id = $1 AND user_id = $2`, string(id), userID)
}

// Member returns the user's membership in the tenant, or ErrNotMember.
func (s *Store) Member(ctx context.Context, id jatigi.ID, userID string) (jatigi.Member, error) {
	var role string
	err := s.db.QueryRowContext(ctx,
		`SELECT role FROM jatigi_members WHERE tenant_id = $1 AND user_id = $2`, string(id), userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return jatigi.Member{}, ErrNotMember
	}
	if err != nil {
		return jatigi.Member{}, err
	}
	r, err := jatigi.ParseRole(role)
	if err != nil {
		return jatigi.Member{}, err
	}
	return jatigi.Member{TenantID: id, UserID: userID, Role: r}, nil
}

// TenantsOf lists the tenants a user belongs to, oldest membership first,
// for a tenant switcher.
func (s *Store) TenantsOf(ctx context.Context, userID string) ([]*jatigi.Tenant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tenantCols+`
		FROM jatigi_tenants t JOIN jatigi_members m ON m.tenant_id = t.id
		WHERE m.user_id = $1 ORDER BY m.created_at, t.slug`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*jatigi.Tenant
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) updateOne(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return jatigi.ErrNotFound
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

func scanTenant(r scanner) (*jatigi.Tenant, error) {
	var t jatigi.Tenant
	var id, status string
	var created time.Time
	if err := r.Scan(&id, &t.Slug, &t.Name, &status, &t.Plan, &created); err != nil {
		return nil, err
	}
	t.ID, t.Status, t.CreatedAt = jatigi.ID(id), jatigi.Status(status), created
	return &t, nil
}
