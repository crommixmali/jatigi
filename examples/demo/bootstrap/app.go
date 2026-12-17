package bootstrap

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/web"

	jatigilaravel "github.com/crommixmali/jatigi/laravel"

	"app/database/migrations"
	"app/database/seeders"
	"app/routes"
)

func Options() laravel.Options {
	return laravel.Options{
		Drivers: []db.Driver{postgres.Driver},
		Packages: []laravel.Package{
			jatigilaravel.New(func(c *jatigilaravel.Config) {
				c.UserID = demoUserID
			}),
		},
		Routes: laravel.Routes{
			API:    routes.API,
			Health: "/up",
		},
		Migrations: migrations.All,
		Seeders:    seeders.All,
	}
}

// demoUserID reads the user from an X-User header.
//
// DEMO ONLY: anyone can send any header. A real application returns the ID
// of the user its authentication middleware signed in.
func demoUserID(ctx context.Context) (string, bool) {
	r, ok := ctx.(*web.Request)
	if !ok {
		return "", false
	}
	id := r.Header.Get("X-User")
	return id, id != ""
}
