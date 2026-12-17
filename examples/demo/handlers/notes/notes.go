// Package notes is a tenant-scoped resource. Its handlers never mention a
// tenant: InTenant scopes every query, and PostgreSQL row-level security
// hides other tenants' rows.
package notes

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	jatigilaravel "github.com/crommixmali/jatigi/laravel"
)

type Note struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Index lists the tenant's notes: GET /api/notes
func Index(r *web.Request) *web.Response {
	notes, err := jatigilaravel.InTenantValue(r, func(ctx context.Context) ([]Note, error) {
		// No "where tenant_id = ?": the database adds it.
		return db.Select[Note](ctx, "select id, body, created_at from notes order by id")
	})
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"notes": notes})
}

// Store adds a note: POST /api/notes with form field "body".
func Store(r *web.Request) *web.Response {
	body := strings.TrimSpace(r.FormValue("body"))
	if body == "" {
		return web.Abort(http.StatusUnprocessableEntity)
	}
	note, err := jatigilaravel.InTenantValue(r, func(ctx context.Context) (Note, error) {
		// tenant_id is filled in from the transaction's tenant.
		return db.SelectOne[Note](ctx,
			"insert into notes (body) values (?) returning id, body, created_at", body)
	})
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(note)
}
