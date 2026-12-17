package jatigi

import (
	"context"
	"time"
)

// Status is a tenant's lifecycle state.
type Status string

const (
	// StatusActive tenants are served normally.
	StatusActive Status = "active"
	// StatusSuspended tenants are refused by Middleware (403 by default).
	StatusSuspended Status = "suspended"
)

// Tenant is one customer organization of the application.
type Tenant struct {
	ID        ID
	Slug      string // URL-safe handle, e.g. the subdomain: "acme"
	Name      string // display name: "Acme Inc."
	Status    Status
	Plan      string // plan key set by the billing layer, e.g. "free", "pro"
	CreatedAt time.Time
}

// Active reports whether the tenant may be served.
func (t *Tenant) Active() bool { return t != nil && t.Status == StatusActive }

// OnPlan reports whether the tenant is on one of the given plans.
// It is the simple plan check of the open core; structured entitlements,
// seats and usage limits live in jatigi-pro.
func (t *Tenant) OnPlan(plans ...string) bool {
	if t == nil {
		return false
	}
	for _, p := range plans {
		if t.Plan == p {
			return true
		}
	}
	return false
}

type ctxKey struct{}

// WithTenant returns a copy of ctx that carries t.
func WithTenant(ctx context.Context, t *Tenant) context.Context {
	return context.WithValue(ctx, ctxKey{}, t)
}

// FromContext returns the tenant carried by ctx, if any.
func FromContext(ctx context.Context) (*Tenant, bool) {
	t, ok := ctx.Value(ctxKey{}).(*Tenant)
	return t, ok && t != nil
}

// MustFromContext returns the tenant carried by ctx and panics if there is
// none. Use it in handlers mounted behind Middleware without Optional.
func MustFromContext(ctx context.Context) *Tenant {
	t, ok := FromContext(ctx)
	if !ok {
		panic("jatigi: no tenant in context; is the handler behind jatigi.Middleware?")
	}
	return t
}
