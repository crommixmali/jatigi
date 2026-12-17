//go:build integration

// Integration tests against a real PostgreSQL. Run with:
//
//	JATIGI_TEST_OWNER_DSN=postgres://jatigi_owner:owner@localhost/jatigi_test \
//	JATIGI_TEST_APP_DSN=postgres://jatigi_app:app@localhost/jatigi_test \
//	go test -tags integration ./...
//
// The owner role owns the schema; the app role is a plain role (no superuser,
// no BYPASSRLS), as in production. See scripts/test-db.sql for the setup.
package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/crommixmali/jatigi"
)

func openDB(t *testing.T, env string) *sql.DB {
	t.Helper()
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skipf("%s not set", env)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// setup migrates, creates an RLS-protected "notes" table and returns the
// owner and app connections with an empty database.
func setup(t *testing.T) (owner, app *sql.DB) {
	ctx := context.Background()
	owner = openDB(t, "JATIGI_TEST_OWNER_DSN")
	app = openDB(t, "JATIGI_TEST_APP_DSN")

	for _, q := range []string{
		`DROP TABLE IF EXISTS notes, jatigi_billing_events, jatigi_subscriptions, jatigi_billing_customers, jatigi_members, jatigi_tenant_domains, jatigi_tenants, jatigi_schema_migrations CASCADE`,
		`DROP FUNCTION IF EXISTS jatigi_current_tenant()`,
	} {
		mustExec(t, owner, q)
	}
	if err := Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, owner); err != nil { // idempotent
		t.Fatalf("second Migrate: %v", err)
	}
	mustExec(t, owner, `CREATE TABLE notes (
		id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		tenant_id uuid NOT NULL REFERENCES jatigi_tenants (id),
		body      text NOT NULL)`)
	if err := EnableRLS(ctx, owner, "notes"); err != nil {
		t.Fatal(err)
	}
	appRole := queryString(t, app, `SELECT current_user`)
	mustExec(t, owner, `GRANT SELECT, INSERT, UPDATE, DELETE
		ON jatigi_tenants, jatigi_tenant_domains, jatigi_members, jatigi_billing_customers, jatigi_subscriptions, jatigi_billing_events, notes TO `+appRole)
	return owner, app
}

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func queryString(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(q).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s
}

func newTenant(t *testing.T, s *Store, slug string) *jatigi.Tenant {
	t.Helper()
	tn := &jatigi.Tenant{Slug: slug, Name: strings.ToUpper(slug)}
	if err := s.CreateTenant(context.Background(), tn); err != nil {
		t.Fatal(err)
	}
	return tn
}

func countNotes(t *testing.T, app *sql.DB, id jatigi.ID) (n int) {
	t.Helper()
	err := InTenantID(context.Background(), app, id, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FROM notes`).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIntegrationIsolation(t *testing.T) {
	ctx := context.Background()
	owner, app := setup(t)
	s := New(app)
	a, b := newTenant(t, s, "acme"), newTenant(t, s, "globex")

	insert := func(id jatigi.ID, bodies ...string) {
		t.Helper()
		err := InTenantID(ctx, app, id, func(tx *sql.Tx) error {
			for _, body := range bodies {
				if _, err := tx.Exec(`INSERT INTO notes (body) VALUES ($1)`, body); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(a.ID, "a1", "a2")
	insert(b.ID, "b1")

	if n := countNotes(t, app, a.ID); n != 2 {
		t.Errorf("tenant A sees %d rows, want 2", n)
	}
	if n := countNotes(t, app, b.ID); n != 1 {
		t.Errorf("tenant B sees %d rows, want 1", n)
	}

	var n int
	if err := app.QueryRow(`SELECT count(*) FROM notes`).Scan(&n); err != nil || n != 0 {
		t.Errorf("no tenant: %d rows, %v; want 0 rows", n, err)
	}
	if err := owner.QueryRow(`SELECT count(*) FROM notes`).Scan(&n); err != nil || n != 0 {
		t.Errorf("table owner without tenant: %d rows, %v; want 0 (FORCE)", n, err)
	}

	// A writes aimed at B.
	err := InTenantID(ctx, app, a.ID, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO notes (tenant_id, body) VALUES ($1, 'sneaky')`, string(b.ID))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "row-level security") {
		t.Errorf("A inserting for B: err = %v, want row-level security violation", err)
	}
	err = InTenantID(ctx, app, a.ID, func(tx *sql.Tx) error {
		for _, q := range []string{`UPDATE notes SET body = 'x' WHERE tenant_id = $1`, `DELETE FROM notes WHERE tenant_id = $1`} {
			res, err := tx.Exec(q, string(b.ID))
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 0 {
				t.Errorf("%s affected %d of B's rows", q, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = InTenantID(ctx, app, a.ID, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE notes SET tenant_id = $1`, string(b.ID))
		return err
	})
	if err == nil {
		t.Error("A moved its rows to B")
	}
	if n := countNotes(t, app, b.ID); n != 1 {
		t.Errorf("B has %d rows after A's attempts, want 1", n)
	}

	// The tenant setting must not outlive its transaction on a pooled connection.
	app.SetMaxOpenConns(1)
	_ = countNotes(t, app, a.ID)
	if err := app.QueryRow(`SELECT count(*) FROM notes`).Scan(&n); err != nil || n != 0 {
		t.Errorf("after InTenant, same connection sees %d rows, want 0", n)
	}

	// A failing fn rolls back.
	boom := errors.New("boom")
	err = InTenantID(ctx, app, a.ID, func(tx *sql.Tx) error {
		tx.Exec(`INSERT INTO notes (body) VALUES ('rolled back')`)
		return boom
	})
	if !errors.Is(err, boom) || countNotes(t, app, a.ID) != 2 {
		t.Errorf("rollback: err = %v, rows = %d", err, countNotes(t, app, a.ID))
	}

	// InTenant reads the tenant from the context.
	ctxA := jatigi.WithTenant(ctx, a)
	if err := InTenant(ctxA, app, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT count(*) FROM notes`).Scan(&n)
	}); err != nil || n != 2 {
		t.Errorf("InTenant: %d rows, %v", n, err)
	}
}

func TestIntegrationStore(t *testing.T) {
	ctx := context.Background()
	_, app := setup(t)
	s := New(app)
	a := newTenant(t, s, "acme")

	if _, err := jatigi.ParseID(string(a.ID)); err != nil || a.CreatedAt.IsZero() || a.Status != jatigi.StatusActive {
		t.Fatalf("CreateTenant did not fill defaults: %+v", a)
	}
	if err := s.CreateTenant(ctx, &jatigi.Tenant{Slug: "Bad Slug"}); err == nil {
		t.Error("invalid slug accepted")
	}
	if err := s.CreateTenant(ctx, &jatigi.Tenant{Slug: "acme"}); err == nil {
		t.Error("duplicate slug accepted")
	}
	if err := s.AddDomain(ctx, a.ID, "App.Acme.com."); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{string(a.ID), "acme", "ACME", "app.acme.com"} {
		got, err := s.Lookup(ctx, key)
		if err != nil || got.ID != a.ID {
			t.Errorf("Lookup(%q) = %v, %v", key, got, err)
		}
	}
	if _, err := s.Lookup(ctx, "ghost"); !errors.Is(err, jatigi.ErrNotFound) {
		t.Errorf("Lookup(ghost) err = %v", err)
	}
	if _, err := s.Lookup(ctx, string(jatigi.NewID())); !errors.Is(err, jatigi.ErrNotFound) {
		t.Errorf("Lookup(unknown id) err = %v", err)
	}

	if err := s.SetPlan(ctx, a.ID, "pro"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, a.ID, jatigi.StatusSuspended); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Lookup(ctx, "acme")
	if !got.OnPlan("pro") || got.Active() {
		t.Errorf("after SetPlan/SetStatus: %+v", got)
	}
	if err := s.SetPlan(ctx, jatigi.NewID(), "pro"); !errors.Is(err, jatigi.ErrNotFound) {
		t.Errorf("SetPlan(unknown) err = %v", err)
	}

	m := jatigi.Member{TenantID: a.ID, UserID: "u1", Role: jatigi.RoleAdmin}
	if err := s.AddMember(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.Role = jatigi.RoleOwner
	if err := s.AddMember(ctx, m); err != nil { // upsert changes the role
		t.Fatal(err)
	}
	if got, err := s.Member(ctx, a.ID, "u1"); err != nil || got.Role != jatigi.RoleOwner {
		t.Errorf("Member = %+v, %v", got, err)
	}
	if _, err := s.Member(ctx, a.ID, "nobody"); !errors.Is(err, ErrNotMember) {
		t.Errorf("Member(nobody) err = %v", err)
	}
	b := newTenant(t, s, "globex")
	s.AddMember(ctx, jatigi.Member{TenantID: b.ID, UserID: "u1", Role: jatigi.RoleMember})
	if ts, err := s.TenantsOf(ctx, "u1"); err != nil || len(ts) != 2 {
		t.Errorf("TenantsOf = %d tenants, %v", len(ts), err)
	}
	if err := s.RemoveMember(ctx, b.ID, "u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, b.ID, "u1"); !errors.Is(err, jatigi.ErrNotFound) {
		t.Errorf("second RemoveMember err = %v", err)
	}
}

func TestIntegrationVerifyRole(t *testing.T) {
	app := openDB(t, "JATIGI_TEST_APP_DSN")
	if err := VerifyRole(context.Background(), app); err != nil {
		t.Errorf("app role rejected: %v", err)
	}
	if dsn := os.Getenv("JATIGI_TEST_SUPERUSER_DSN"); dsn != "" {
		su, _ := sql.Open("pgx", dsn)
		defer su.Close()
		if err := VerifyRole(context.Background(), su); !errors.Is(err, ErrUnsafeRole) {
			t.Errorf("superuser accepted: %v", err)
		}
	}
}

func TestIntegrationBilling(t *testing.T) {
	ctx := context.Background()
	_, app := setup(t)
	s := New(app)
	a := newTenant(t, s, "acme")

	if _, err := s.BillingCustomer(ctx, "stripe", a.ID); !errors.Is(err, jatigi.ErrNotFound) {
		t.Fatalf("no customer yet: %v", err)
	}
	s.SetBillingCustomer(ctx, "stripe", a.ID, "cus_1")
	s.SetBillingCustomer(ctx, "stripe", a.ID, "cus_2") // first link wins
	if c, err := s.BillingCustomer(ctx, "stripe", a.ID); err != nil || c != "cus_1" {
		t.Fatalf("BillingCustomer = %q, %v", c, err)
	}
	if id, err := s.TenantByCustomer(ctx, "stripe", "cus_1"); err != nil || id != a.ID {
		t.Fatalf("TenantByCustomer = %q, %v", id, err)
	}

	end := time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC)
	sub := jatigi.Subscription{Provider: "stripe", ID: "sub_1", TenantID: a.ID, CustomerID: "cus_1",
		Status: "active", PriceID: "price_pro", Quantity: 3, CurrentPeriodEnd: end}
	if err := s.SaveSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	sub.Status, sub.CancelAtPeriodEnd = "canceled", true
	if err := s.SaveSubscription(ctx, sub); err != nil { // upsert
		t.Fatal(err)
	}
	subs, err := s.Subscriptions(ctx, "stripe", a.ID)
	if err != nil || len(subs) != 1 || subs[0].Status != "canceled" || !subs[0].CancelAtPeriodEnd ||
		subs[0].Quantity != 3 || !subs[0].CurrentPeriodEnd.Equal(end) {
		t.Fatalf("Subscriptions = %+v, %v", subs, err)
	}

	if done, _ := s.BillingEventProcessed(ctx, "stripe", "evt_1"); done {
		t.Fatal("unseen event reported processed")
	}
	s.MarkBillingEventProcessed(ctx, "stripe", "evt_1", "customer.subscription.updated")
	s.MarkBillingEventProcessed(ctx, "stripe", "evt_1", "customer.subscription.updated")
	if done, _ := s.BillingEventProcessed(ctx, "stripe", "evt_1"); !done {
		t.Fatal("processed event not recorded")
	}
	if n, err := s.PruneBillingEvents(ctx, time.Hour); err != nil || n != 0 {
		t.Fatalf("prune of fresh events removed %d, %v", n, err)
	}
}
