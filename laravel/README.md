# jatigi/laravel

Installs [Jatigi](../README.md) in a [Laravel Go](https://laravel.com/go/docs) application: tenant identification on every request, PostgreSQL row-level isolation, and membership checks.

> Laravel Go is in beta (0.x). This adapter tracks its latest minor version.

## Install

```sh
go get github.com/crommixmali/jatigi/laravel
```

```go
// bootstrap/app.go
import (
    laravel "go.laravel.com"
    "go.laravel.com/db"
    "go.laravel.com/db/postgres"

    jatigilaravel "github.com/crommixmali/jatigi/laravel"
)

func Options() laravel.Options {
    return laravel.Options{
        Drivers:  []db.Driver{postgres.Driver},
        Packages: []laravel.Package{jatigilaravel.New()},
        // ...
    }
}
```

```sh
# .env
JATIGI_BASE_DOMAIN=app.example.com   # acme.app.example.com -> tenant "acme"
JATIGI_RESERVED=www,api              # never tenants (default: www,api)
JATIGI_CUSTOM_DOMAINS=false          # true: also look up tenants by their own domain
JATIGI_HEADER=                       # e.g. X-Tenant, for API clients
```

Then `migrate`. Jatigi's tables (`jatigi_tenants`, `jatigi_tenant_domains`, `jatigi_members`) run with your migrations.

## Isolate your tables

Give each tenant-owned table a `tenant_id` and turn on isolation in its migration:

```go
func createProjectsTable(ctx context.Context) error {
    if _, err := db.Exec(ctx, `create table projects (
        id         bigserial primary key,
        tenant_id  uuid not null references jatigi_tenants (id),
        name       text not null,
        created_at timestamptz not null default now()
    )`); err != nil {
        return err
    }
    if _, err := db.Exec(ctx, `create index projects_tenant_id on projects (tenant_id)`); err != nil {
        return err
    }
    return jatigilaravel.EnableRLS(ctx, "projects")
}
```

From then on, `projects` only shows and accepts the current tenant's rows, and `tenant_id` fills itself in on insert.

## Use it

```go
func Store(r *web.Request) *web.Response {
    err := jatigilaravel.InTenant(r, func(ctx context.Context) error {
        _, err := db.Exec(ctx, "insert into projects (name) values (?)", r.FormValue("name"))
        return err
    })
    if err != nil {
        return web.Fail(err)
    }
    return web.Redirect("/projects")
}

func Index(r *web.Request) *web.Response {
    projects, err := jatigilaravel.InTenantValue(r, func(ctx context.Context) ([]Project, error) {
        return db.Select[Project](ctx, "select id, name from projects order by created_at desc")
    })
    // ...
}
```

Always pass the `ctx` that `InTenant` gives you to queries, the query builder and models: that is what puts them inside the tenant's transaction. Outside `InTenant`, isolated tables return no rows.

The current tenant, anywhere you have a context:

```go
t := jatigi.MustFromContext(r)
t.Slug; t.Name; t.OnPlan("pro")
```

### Routes

`Identify` runs on every web and API request. Requests without a tenant (your landing page, sign-up) pass through; protect tenant pages with `Required`, and check membership with `RequireRole`:

```go
func Web(route *routing.Router, cfg *config.Config) {
    route.Get("/", home.Show) // landing page, no tenant

    app := route.Middleware(jatigilaravel.Required{}, auth.Authenticate{}, jatigilaravel.RequireRole{})
    app.Get("/projects", projects.Index)

    admin := app.Middleware(jatigilaravel.RequireRole{Min: jatigi.RoleAdmin})
    admin.Get("/settings", settings.Show)
}
```

`RequireRole` needs to know who is signed in:

```go
jatigilaravel.New(func(c *jatigilaravel.Config) {
    c.UserID = func(ctx context.Context) (string, bool) {
        // return your authenticated user's ID
    }
})
```

### Jobs and commands

Jobs have no request, so store the tenant ID and scope the work explicitly:

```go
type SendReport struct{ TenantID jatigi.ID }

func (j SendReport) Handle(ctx context.Context) error {
    return jatigilaravel.InTenantID(ctx, j.TenantID, func(ctx context.Context) error {
        // queries here see only this tenant
    })
}
```

### Tenants and members

```go
s := jatigilaravel.Store(ctx)
t := &jatigi.Tenant{Slug: "acme", Name: "Acme Inc."}
err := s.CreateTenant(ctx, t)
err = s.AddMember(ctx, jatigi.Member{TenantID: t.ID, UserID: userID, Role: jatigi.RoleOwner})
tenants, err := s.TenantsOf(ctx, userID) // for a tenant switcher
```

## Production checklist

- The app's `DATABASE_URL` role must not own the tables and must not be `SUPERUSER` or `BYPASSRLS`: PostgreSQL skips row-level security for those. Run migrations with a separate owner role, and call `jatigilaravel.VerifyRole(ctx)` at start-up or in a health check.
- Grant the app role `select, insert, update, delete` on Jatigi's tables and yours.
- Lead your indexes on isolated tables with `tenant_id`.
