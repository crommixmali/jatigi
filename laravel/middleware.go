package jatigilaravel

import (
	"context"
	"errors"
	"net/http"

	"go.laravel.com/web"

	"github.com/crommixmali/jatigi"
	"github.com/crommixmali/jatigi/pgstore"
)

// Identify finds the request's tenant and puts it in the context, where
// jatigi.FromContext reads it. Register appends it to the web and API groups.
//
// A request with no tenant identifier passes through without one (your
// marketing pages and sign-up still work); add Required to routes that need
// a tenant. An identifier that matches no tenant answers 404, and a
// suspended tenant 403.
type Identify struct{}

// Handle implements web.Middleware.
func (Identify) Handle(r *web.Request, next web.Next) *web.Response {
	key, err := From(r).resolver.Resolve(r.Request)
	if errors.Is(err, jatigi.ErrNoTenant) {
		return next(r)
	}
	if err != nil {
		return web.Fail(err)
	}
	t, err := Store(r).Lookup(r, key)
	switch {
	case errors.Is(err, jatigi.ErrNotFound):
		return web.Abort(http.StatusNotFound)
	case err != nil:
		return web.Fail(err)
	case !t.Active():
		return web.Abort(http.StatusForbidden)
	}
	return next(r.WithContext(jatigi.WithTenant(r.Context(), t)))
}

// Required answers 404 when Identify found no tenant. Use it on routes that
// only make sense inside a tenant:
//
//	app := route.Middleware(jatigilaravel.Required{})
type Required struct{}

// Handle implements web.Middleware.
func (Required) Handle(r *web.Request, next web.Next) *web.Response {
	if _, ok := jatigi.FromContext(r); !ok {
		return web.Abort(http.StatusNotFound)
	}
	return next(r)
}

// RequireRole answers 403 unless the signed-in user is a member of the
// request's tenant with at least role Min, and puts the membership in the
// context (MemberFromContext). It needs Config.UserID and must run after
// your authentication middleware:
//
//	route.Middleware(auth.Authenticate{}, jatigilaravel.RequireRole{Min: jatigi.RoleAdmin})
type RequireRole struct {
	Min jatigi.Role
}

// Handle implements web.Middleware.
func (m RequireRole) Handle(r *web.Request, next web.Next) *web.Response {
	t, ok := jatigi.FromContext(r)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	userID := From(r).cfg.UserID
	if userID == nil {
		return web.Fail(errors.New("jatigi: RequireRole needs Config.UserID; set it in jatigilaravel.New"))
	}
	uid, ok := userID(r)
	if !ok {
		return web.Abort(http.StatusUnauthorized)
	}
	min := m.Min
	if min == 0 {
		min = jatigi.RoleMember
	}
	member, err := Store(r).Member(r, t.ID, uid)
	switch {
	case errors.Is(err, pgstore.ErrNotMember):
		return web.Abort(http.StatusForbidden)
	case err != nil:
		return web.Fail(err)
	case !member.Role.AtLeast(min):
		return web.Abort(http.StatusForbidden)
	}
	return next(r.WithContext(context.WithValue(r.Context(), memberKey{}, member)))
}

type memberKey struct{}

// MemberFromContext returns the membership RequireRole checked.
func MemberFromContext(ctx context.Context) (jatigi.Member, bool) {
	m, ok := ctx.Value(memberKey{}).(jatigi.Member)
	return m, ok
}
