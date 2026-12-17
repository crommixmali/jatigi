# jatigi/pgstore

PostgreSQL storage and tenant isolation for [Jatigi](../README.md).

- **Tables:** `jatigi_tenants`, `jatigi_tenant_domains`, `jatigi_members`, plus billing state for [`jatigi/stripe`](../stripe/README.md) (`jatigi_billing_customers`, `jatigi_subscriptions`, `jatigi_billing_events`). Forward-only migrations, embedded.
- **`Store`:** implements `jatigi.Store` (lookup by ID, slug or custom domain) plus tenant and membership management.
- **Row-level security:** `EnableRLS(ctx, db, "projects")` makes a tenant-owned table show and accept only the current tenant's rows. `InTenant` runs your queries scoped to the request's tenant.
- **Safety check:** `VerifyRole` refuses to run as a superuser or `BYPASSRLS` role, because PostgreSQL silently skips RLS for those.

Uses `database/sql` only, so it works with any driver (`github.com/jackc/pgx/v5/stdlib`, `lib/pq`). Requires PostgreSQL 14 or later.

## Use

```go
// Once, as the role that owns the schema (e.g. in your migrations):
pgstore.Migrate(ctx, ownerDB)
// your table needs: tenant_id uuid NOT NULL REFERENCES jatigi_tenants (id)
pgstore.EnableRLS(ctx, ownerDB, "projects")

// At start-up, with the application's connection (a plain role):
if err := pgstore.VerifyRole(ctx, appDB); err != nil {
    log.Fatal(err)
}
store := pgstore.New(appDB)
handler := jatigi.Middleware(resolver, store)(app)

// In a handler:
err := pgstore.InTenant(r.Context(), appDB, func(tx *sql.Tx) error {
    _, err := tx.ExecContext(ctx, `INSERT INTO projects (name) VALUES ($1)`, name)
    return err // tenant_id is filled in; other tenants' rows are invisible
})
```

Queue jobs without a request context use `InTenantID(ctx, db, tenantID, fn)`.

## Rules that keep isolation intact

1. The application connects as a role that does **not** own the tables and has no `SUPERUSER` or `BYPASSRLS`. Check with `VerifyRole` at start-up.
2. Every query on a tenant-owned table runs inside `InTenant` / `InTenantID`. Outside them, those tables return no rows.
3. Tenant-owned tables reference `jatigi_tenants (id)` and lead their indexes with `tenant_id`.

## Tests

```sh
go test ./...                                   # unit tests, no database
psql -U postgres -f scripts/test-db.sql         # once: test roles and database
JATIGI_TEST_OWNER_DSN=postgres://jatigi_owner:owner@localhost/jatigi_test \
JATIGI_TEST_APP_DSN=postgres://jatigi_app:app@localhost/jatigi_test \
go test -tags integration ./...                 # isolation tests on a real PostgreSQL
```
