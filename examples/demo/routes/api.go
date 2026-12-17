package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/crommixmali/jatigi"
	jatigilaravel "github.com/crommixmali/jatigi/laravel"

	"app/handlers/notes"
)

// API routes are served under /api.
func API(route *routing.Router, cfg *config.Config) {
	// No tenant needed: says which tenant, if any, this host belongs to.
	route.Get("/whoami", whoami)

	// Tenant routes: 404 on the bare domain.
	tenant := route.Middleware(jatigilaravel.Required{})
	tenant.Get("/notes", notes.Index)
	tenant.Post("/notes", notes.Store).Middleware(jatigilaravel.RequireRole{Min: jatigi.RoleMember})

	// Admins and owners of the tenant only.
	tenant.Get("/settings", settings).Middleware(jatigilaravel.RequireRole{Min: jatigi.RoleAdmin})

	// Is the database role safe for row-level security?
	route.Get("/checks/db-role", dbRole)
}

func whoami(r *web.Request) *web.Response {
	t, ok := jatigi.FromContext(r)
	if !ok {
		return web.JSON(map[string]any{"tenant": nil})
	}
	return web.JSON(map[string]any{
		"tenant": map[string]any{"id": t.ID, "slug": t.Slug, "name": t.Name, "plan": t.Plan},
	})
}

func settings(r *web.Request) *web.Response {
	m, _ := jatigilaravel.MemberFromContext(r)
	return web.JSON(map[string]any{
		"tenant": jatigi.MustFromContext(r).Slug,
		"user":   m.UserID,
		"role":   m.Role.String(),
	})
}

func dbRole(r *web.Request) *web.Response {
	if err := jatigilaravel.VerifyRole(r); err != nil {
		return web.JSON(map[string]any{"safe": false, "error": err.Error()})
	}
	return web.JSON(map[string]any{"safe": true})
}
