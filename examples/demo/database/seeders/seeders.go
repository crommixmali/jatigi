package seeders

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"github.com/crommixmali/jatigi"
	jatigilaravel "github.com/crommixmali/jatigi/laravel"
)

var All = []laravel.Seeder{
	{Name: "tenants", Run: tenants},
}

// tenants creates two companies with their own users and notes:
//
//	acme   (pro plan)  alice: owner, carol: member
//	globex (free plan) bob: owner
func tenants(ctx context.Context) error {
	store := jatigilaravel.Store(ctx)
	for _, s := range []struct {
		slug, name, plan string
		members          map[string]jatigi.Role
		notes            []string
	}{
		{"acme", "Acme Inc.", "pro",
			map[string]jatigi.Role{"alice": jatigi.RoleOwner, "carol": jatigi.RoleMember},
			[]string{"Acme: launch plan", "Acme: hire two engineers"}},
		{"globex", "Globex Corporation", "free",
			map[string]jatigi.Role{"bob": jatigi.RoleOwner},
			[]string{"Globex: secret project"}},
	} {
		t := &jatigi.Tenant{Slug: s.slug, Name: s.name, Plan: s.plan}
		if err := store.CreateTenant(ctx, t); err != nil {
			return err
		}
		for user, role := range s.members {
			if err := store.AddMember(ctx, jatigi.Member{TenantID: t.ID, UserID: user, Role: role}); err != nil {
				return err
			}
		}
		err := jatigilaravel.InTenantID(ctx, t.ID, func(ctx context.Context) error {
			for _, body := range s.notes {
				if _, err := db.Exec(ctx, "insert into notes (body) values (?)", body); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
