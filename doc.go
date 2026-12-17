// Package jatigi is the framework-independent core of Jatigi, a multi-tenancy
// toolkit for SaaS applications written in Go.
//
// Jatigi (ja-ti-gi) is Bambara for "host": the one who takes in a stranger and
// looks after them. This package takes in tenants and keeps them apart.
//
// The core answers one question on every request: which tenant is this?
// It depends on the Go standard library only, so it works with plain net/http
// and with any framework built on it, including Laravel Go (through the
// jatigi/laravel adapter module).
//
// A typical setup:
//
//	store := jatigi.NewMemoryStore() // or a database-backed Store
//	resolve := jatigi.Chain(
//		jatigi.Subdomain("app.example.com", "www", "api"),
//		jatigi.Header("X-Tenant"),
//	)
//	handler := jatigi.Middleware(resolve, store)(app)
//
// Inside a handler, the tenant comes from the request context:
//
//	t := jatigi.MustFromContext(r.Context())
//
// Resolving a tenant identifies it; it does not authorize the user. Always
// check that the signed-in user is a member of the tenant (see Member and
// Role) before serving tenant data.
package jatigi
