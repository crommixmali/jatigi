package jatigi

import (
	"errors"
	"net/http"
)

// ErrorHandler writes the response when a tenant cannot be served.
type ErrorHandler func(w http.ResponseWriter, r *http.Request, err error)

// Option configures Middleware.
type Option func(*config)

type config struct {
	optional bool
	onError  ErrorHandler
}

// Optional lets requests without a tenant identifier through, with no tenant
// in their context, instead of failing them. Use it for routes such as a
// marketing page or sign-up that serve both cases. A key that matches no
// tenant, or a suspended tenant, still fails.
func Optional() Option { return func(c *config) { c.optional = true } }

// OnError replaces the default error response. The error wraps ErrNoTenant,
// ErrNotFound, ErrSuspended, or is the error a Resolver or Store returned.
func OnError(h ErrorHandler) Option { return func(c *config) { c.onError = h } }

// DefaultErrorHandler answers 404 for a missing or unknown tenant (so tenant
// slugs can't be probed), 403 for a suspended one and 500 otherwise.
func DefaultErrorHandler(w http.ResponseWriter, _ *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNoTenant), errors.Is(err, ErrNotFound):
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	case errors.Is(err, ErrSuspended):
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	default:
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

// Middleware resolves the tenant for each request, looks it up in store and
// puts it in the request context (read it with FromContext). It is standard
// net/http middleware, usable with any router or framework built on net/http.
func Middleware(res Resolver, store Store, opts ...Option) func(http.Handler) http.Handler {
	cfg := config{onError: DefaultErrorHandler}
	for _, o := range opts {
		o(&cfg)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key, err := res.Resolve(r)
			if errors.Is(err, ErrNoTenant) && cfg.optional {
				next.ServeHTTP(w, r)
				return
			}
			if err != nil {
				cfg.onError(w, r, err)
				return
			}
			t, err := store.Lookup(r.Context(), key)
			if err != nil {
				cfg.onError(w, r, err)
				return
			}
			if !t.Active() {
				cfg.onError(w, r, ErrSuspended)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithTenant(r.Context(), t)))
		})
	}
}
