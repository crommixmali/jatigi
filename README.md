# Jatigi

*jatigi* (ja-ti-gi) is Bambara for **host**: the one who takes in a stranger and looks after them.

Jatigi is a multi-tenancy toolkit for SaaS applications written in Go. It figures out which tenant each request belongs to, keeps tenants' data apart, and (with `jatigi-pro`) enforces what each tenant has paid for.

This repository is the **core**: it depends on the Go standard library only and works with plain `net/http` or any framework built on it. Using Laravel Go? Start with [`jatigi/laravel`](laravel/README.md), and try the [demo app](examples/demo/README.md): two tenants on `acme.localhost` and `globex.localhost`, each seeing only its own data.

> Status: early development (v0). APIs will change.

## Install

```sh
go get github.com/crommixmali/jatigi
```

Requires Go 1.22 or later.

## Quick start

```go
store := jatigi.NewMemoryStore() // jatigi/pgstore for PostgreSQL
store.Add(jatigi.Tenant{ID: jatigi.NewID(), Slug: "acme", Name: "Acme Inc.", Status: jatigi.StatusActive})

resolve := jatigi.Chain(
    jatigi.Subdomain("app.example.com", "www", "api"), // acme.app.example.com -> "acme"
    jatigi.Header("X-Tenant"),                          // API clients
)

http.ListenAndServe(":8080", jatigi.Middleware(resolve, store)(app))
```

Inside a handler:

```go
t := jatigi.MustFromContext(r.Context())
if t.OnPlan("pro") { /* ... */ }
```

## What's in the core

| Piece | What it does |
| --- | --- |
| `Tenant`, `ID` | Tenant model; IDs are UUIDv7 (`NewID`, `ParseID`) |
| `WithTenant`, `FromContext`, `MustFromContext` | Carry the tenant in `context.Context` |
| `Resolver`: `Subdomain`, `Domain`, `Header`, `Chain` | Find the tenant key in a request |
| `Store`, `MemoryStore` | Look tenants up by ID, slug or custom domain |
| `Middleware`, `Optional`, `OnError` | Standard `func(http.Handler) http.Handler` middleware |
| `Member`, `Role` | Tenant membership with owner / admin / member roles |

Default responses: unknown or missing tenant → **404** (slugs can't be probed), suspended tenant → **403**.

## Security notes

- Resolving a tenant identifies it; it does **not** authorize the user. Always check that the signed-in user is a `Member` of the tenant.
- `Header` trusts the client. Use it only where callers are authenticated separately.
- Database isolation (PostgreSQL row-level security) comes with [`jatigi/pgstore`](pgstore/README.md).

## Modules

| Module | Status |
| --- | --- |
| `github.com/crommixmali/jatigi` (core) | in progress |
| [`github.com/crommixmali/jatigi/pgstore`](pgstore/README.md) | in progress |
| [`github.com/crommixmali/jatigi/laravel`](laravel/README.md) (Laravel Go adapter) | in progress |
| [`github.com/crommixmali/jatigi/stripe`](stripe/README.md) (Checkout, Customer Portal, webhooks → plan) | in progress |
| `github.com/crommixmali/jatigi-pro` (commercial: entitlements, seats, usage) | planned |

## License

MIT. See [LICENSE](LICENSE).
