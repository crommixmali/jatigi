package migrations

import (
	"context"

	"go.laravel.com/db"

	jatigilaravel "github.com/crommixmali/jatigi/laravel"
)

// All are the application's migrations. Jatigi's own (2026_12_17_000001_...)
// come from the package and run first, so notes can reference jatigi_tenants.
var All = []db.Migration{
	{Name: "2026_12_17_100000_create_notes_table", Run: createNotesTable},
}

func createNotesTable(ctx context.Context) error {
	for _, q := range []string{
		`create table notes (
			id         bigserial   primary key,
			tenant_id  uuid        not null references jatigi_tenants (id) on delete cascade,
			body       text        not null,
			created_at timestamptz not null default now()
		)`,
		`create index notes_tenant_id_id on notes (tenant_id, id)`,
	} {
		if _, err := db.Exec(ctx, q); err != nil {
			return err
		}
	}
	return jatigilaravel.EnableRLS(ctx, "notes")
}
