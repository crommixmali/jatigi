// Package jatigilaravel installs Jatigi in a Laravel Go application.
//
// Import it as:
//
//	import jatigilaravel "github.com/crommixmali/jatigi/laravel"
//
// and list it in bootstrap/app.go:
//
//	Packages: []laravel.Package{jatigilaravel.New()},
//
// The package then:
//   - adds Jatigi's tables to your migrations;
//   - appends the Identify middleware to the web and API groups, which finds
//     the tenant of each request and puts it in the context;
//   - registers itself as a service, so InTenant, Store and the middleware
//     below can reach it from any context.
//
// Settings come from the environment:
//
//	JATIGI_BASE_DOMAIN=app.example.com  # acme.app.example.com -> tenant "acme"
//	JATIGI_RESERVED=www,api             # subdomains that are never tenants
//	JATIGI_CUSTOM_DOMAINS=true          # also look tenants up by full host name
//	JATIGI_HEADER=X-Tenant              # also accept a tenant header (APIs)
//
// The application must connect to PostgreSQL as a role without SUPERUSER or
// BYPASSRLS; Register cannot check that before the database is reachable, so
// call VerifyRole from a start-up hook or health check.
package jatigilaravel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"github.com/crommixmali/jatigi"
	"github.com/crommixmali/jatigi/pgstore"
)

// Config holds the package's settings. Environment variables fill it first;
// options passed to New change it afterwards.
type Config struct {
	// BaseDomain enables subdomain resolution: with "app.example.com",
	// "acme.app.example.com" belongs to tenant "acme". JATIGI_BASE_DOMAIN.
	BaseDomain string
	// Reserved subdomains are never tenants. JATIGI_RESERVED, comma-separated;
	// default www and api.
	Reserved []string
	// CustomDomains looks tenants up by their own domain ("app.acme.com")
	// when the host is not under BaseDomain. JATIGI_CUSTOM_DOMAINS.
	CustomDomains bool
	// Header names a request header carrying the tenant slug or ID, for API
	// clients. Empty disables it. JATIGI_HEADER.
	Header string
	// Resolver, when set, replaces all of the above.
	Resolver jatigi.Resolver
	// UserID returns the signed-in user's ID. RequireRole needs it; set it
	// with your authentication package's accessor.
	UserID func(ctx context.Context) (string, bool)
}

// Jatigi is the Laravel Go package. Create it with New.
type Jatigi struct {
	opts     []func(*Config)
	cfg      Config
	resolver jatigi.Resolver
}

// New returns the package. Options run after the environment is read:
//
//	jatigilaravel.New(func(c *jatigilaravel.Config) {
//		c.UserID = func(ctx context.Context) (string, bool) { ... }
//	})
func New(opts ...func(*Config)) *Jatigi {
	return &Jatigi{opts: opts}
}

// Register installs the package. Laravel calls it at start-up.
func (j *Jatigi) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		BaseDomain:    strings.ToLower(strings.Trim(strings.TrimSpace(env.String("JATIGI_BASE_DOMAIN")), ".")),
		Reserved:      splitList(env.String("JATIGI_RESERVED")),
		CustomDomains: env.Bool("JATIGI_CUSTOM_DOMAINS", false),
		Header:        strings.TrimSpace(env.String("JATIGI_HEADER")),
	}
	if cfg.Reserved == nil {
		cfg.Reserved = []string{"www", "api"}
	}
	for _, o := range j.opts {
		o(&cfg)
	}
	res, err := buildResolver(cfg)
	if err != nil {
		return err
	}
	j.cfg, j.resolver = cfg, res

	app.Services(j)
	app.Migrations(Migrations()...)
	app.Middleware(func(m *laravel.Middleware) {
		m.Web.Append(Identify{})
		m.API.Append(Identify{})
	})
	return nil
}

func buildResolver(cfg Config) (jatigi.Resolver, error) {
	if cfg.Resolver != nil {
		return cfg.Resolver, nil
	}
	var chain []jatigi.Resolver
	if cfg.BaseDomain != "" {
		chain = append(chain, jatigi.Subdomain(cfg.BaseDomain, cfg.Reserved...))
	}
	if cfg.CustomDomains {
		chain = append(chain, customDomain(cfg.BaseDomain))
	}
	if cfg.Header != "" {
		chain = append(chain, jatigi.Header(cfg.Header))
	}
	if len(chain) == 0 {
		return nil, errors.New("jatigi: no way to identify tenants; set JATIGI_BASE_DOMAIN, JATIGI_CUSTOM_DOMAINS or JATIGI_HEADER, or Config.Resolver")
	}
	return jatigi.Chain(chain...), nil
}

// customDomain resolves by full host name, except for hosts under base
// (the app's own domain and its reserved subdomains are not custom domains).
func customDomain(base string) jatigi.Resolver {
	domain := jatigi.Domain(base)
	return jatigi.ResolverFunc(func(r *http.Request) (string, error) {
		host := strings.ToLower(r.Host)
		if h, _, ok := strings.Cut(host, ":"); ok {
			host = h
		}
		if base != "" && (host == base || strings.HasSuffix(host, "."+base)) {
			return "", jatigi.ErrNoTenant
		}
		return domain.Resolve(r)
	})
}

// From returns the package installed in ctx's application.
func From(ctx context.Context) *Jatigi {
	return laravel.ServicesOf[*Jatigi](ctx)
}

// Config returns the settings in effect.
func (j *Jatigi) Config() Config { return j.cfg }

// Store returns the tenant store on ctx's database connection, for creating
// tenants, managing members and looking tenants up.
//
// It uses the connection's *sql.DB, so its queries do not join a Laravel
// transaction in progress.
func Store(ctx context.Context) *pgstore.Store {
	return pgstore.New(db.From(ctx).Pool())
}

// VerifyRole returns pgstore.ErrUnsafeRole if the application's database
// role would bypass row-level security. Call it once the database is up.
func VerifyRole(ctx context.Context) error {
	return pgstore.VerifyRole(ctx, db.From(ctx).Pool())
}

// InTenant runs fn in a Laravel transaction scoped to the tenant in ctx.
// Queries, the query builder and models given fn's ctx see and write only
// that tenant's rows in row-level-security tables. It returns
// jatigi.ErrNoTenant if ctx carries no tenant.
func InTenant(ctx context.Context, fn func(ctx context.Context) error) error {
	t, ok := jatigi.FromContext(ctx)
	if !ok {
		return jatigi.ErrNoTenant
	}
	return InTenantID(ctx, t.ID, fn)
}

// InTenantID is InTenant for an explicit tenant, for queued jobs and
// commands. Store the tenant ID in the job's fields.
func InTenantID(ctx context.Context, id jatigi.ID, fn func(ctx context.Context) error) error {
	if _, err := jatigi.ParseID(string(id)); err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		// true: the setting ends with the transaction.
		if _, err := db.Exec(ctx, `select set_config('jatigi.tenant_id', ?, true)`, string(id)); err != nil {
			return fmt.Errorf("jatigi: setting tenant: %w", err)
		}
		return fn(ctx)
	})
}

// InTenantValue is InTenant for a function that returns a value.
func InTenantValue[T any](ctx context.Context, fn func(ctx context.Context) (T, error)) (T, error) {
	var out T
	err := InTenant(ctx, func(ctx context.Context) error {
		var err error
		out, err = fn(ctx)
		return err
	})
	return out, err
}

// EnableRLS puts one of your tables under tenant isolation. Call it in a
// migration after creating the table; the table needs a
//
//	tenant_id uuid not null references jatigi_tenants (id)
//
// column. See pgstore.RLSStatements for what it does.
func EnableRLS(ctx context.Context, table string) error {
	stmts, err := pgstore.RLSStatements(table)
	if err != nil {
		return err
	}
	for _, s := range stmts {
		if _, err := db.Exec(ctx, s); err != nil {
			return fmt.Errorf("jatigi: enabling row-level security on %s: %w", table, err)
		}
	}
	return nil
}

// migrationEpoch orders Jatigi's migrations before tables you create after
// installing it, which reference jatigi_tenants.
const migrationEpoch = "2026_12_17"

// Migrations returns Jatigi's schema as Laravel Go migrations. Register adds
// them for you; use this only if you install migrations by hand.
func Migrations() []db.Migration {
	var out []db.Migration
	for _, m := range pgstore.Migrations() {
		stmts := m.Statements
		out = append(out, db.Migration{
			Name: fmt.Sprintf("%s_%06d_jatigi_%s", migrationEpoch, m.Version, m.Name),
			Run: func(ctx context.Context) error {
				for _, s := range stmts {
					if _, err := db.Exec(ctx, s); err != nil {
						return err
					}
				}
				return nil
			},
		})
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}
