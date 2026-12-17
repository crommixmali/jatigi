# Jatigi demo (Laravel Go)

A small JSON API with two tenants, **acme** and **globex**, on subdomains of `localhost`. Each sees only its own notes, and the notes handlers never mention a tenant: Jatigi and PostgreSQL row-level security do that.

## Run it

Needs Go 1.27+ and PostgreSQL 14+.

```sh
# 1. Database: a plain role (not a superuser) that owns its own database
psql -U postgres -c "CREATE ROLE jatigi_demo LOGIN PASSWORD 'demo'"
psql -U postgres -c "CREATE DATABASE jatigi_demo OWNER jatigi_demo"

# 2. App
cd examples/demo
cp .env.example .env
go get go.laravel.com@latest
go run . migrate
go run . db:seed
go run .
```

If Laravel asks for an application key or other settings in `.env`, add them as its message says.

## Try it

`*.localhost` points to your own machine, so `acme.localhost` and `globex.localhost` work without editing your hosts file. Use the port the app prints (8000 below).

```sh
# Which tenant is this host?
curl http://localhost:8000/api/whoami          # {"tenant":null}
curl http://acme.localhost:8000/api/whoami     # {"tenant":{"slug":"acme",...,"plan":"pro"}}
curl http://ghost.localhost:8000/api/whoami    # 404: no such tenant

# Each tenant sees only its own notes
curl http://acme.localhost:8000/api/notes      # Acme: launch plan, Acme: hire two engineers
curl http://globex.localhost:8000/api/notes    # Globex: secret project
curl http://localhost:8000/api/notes           # 404: tenant routes need a tenant

# Writing needs membership (demo users come from an X-User header)
curl -X POST -d body=hello http://acme.localhost:8000/api/notes                     # 401: no user
curl -X POST -d body=hello -H "X-User: bob" http://acme.localhost:8000/api/notes    # 403: bob is globex's
curl -X POST -d body=hello -H "X-User: carol" http://acme.localhost:8000/api/notes  # created in acme

# Admin-only route
curl -H "X-User: carol" http://acme.localhost:8000/api/settings   # 403: carol is a member
curl -H "X-User: alice" http://acme.localhost:8000/api/settings   # {"role":"owner",...}

# Is the database role safe?
curl http://localhost:8000/api/checks/db-role  # {"safe":true}
```

Look in the database too. Connected as `jatigi_demo` without a tenant set, `select * from notes` returns **nothing**. That is row-level security failing closed.

## What to read

| File | What it shows |
| --- | --- |
| `bootstrap/app.go` | Installing Jatigi: one package line |
| `database/migrations/migrations.go` | A tenant-owned table and `EnableRLS` |
| `handlers/notes/notes.go` | Queries with no tenant filter, scoped by `InTenant` |
| `routes/api.go` | `Required` and `RequireRole` |
| `database/seeders/seeders.go` | Creating tenants and members, `InTenantID` outside a request |

**Demo shortcuts:** users come from an `X-User` header that anyone can set, and one database role both runs migrations and serves requests. In production, use your real authentication and a separate migration role (see [the adapter's checklist](../../laravel/README.md#production-checklist)).
