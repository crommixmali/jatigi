package pgstore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crommixmali/jatigi"
)

func TestMigrationsOrdered(t *testing.T) {
	ms := Migrations()
	if len(ms) == 0 {
		t.Fatal("no migrations embedded")
	}
	for i, m := range ms {
		if m.Version != i+1 {
			t.Fatalf("migration %d has version %d; versions must be 1..n without gaps", i, m.Version)
		}
		if strings.TrimSpace(m.SQL) == "" || m.Name == "" {
			t.Fatalf("migration %d is empty or unnamed", m.Version)
		}
	}
}

func TestRLSStatements(t *testing.T) {
	stmts, err := RLSStatements("app.notes")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(stmts, "\n")
	for _, want := range []string{"ENABLE ROW LEVEL SECURITY", "FORCE ROW LEVEL SECURITY", "jatigi_current_tenant()", "WITH CHECK", "SET DEFAULT"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"", "Notes", "notes; drop table x", "a.b.c", `"notes"`, "1notes"} {
		if _, err := RLSStatements(bad); err == nil {
			t.Errorf("RLSStatements(%q) should fail", bad)
		}
	}
}

func TestInTenantNeedsTenant(t *testing.T) {
	err := InTenant(context.Background(), nil, nil)
	if !errors.Is(err, jatigi.ErrNoTenant) {
		t.Fatalf("err = %v, want ErrNoTenant", err)
	}
	if err := InTenantID(context.Background(), nil, "not-an-id", nil); !errors.Is(err, jatigi.ErrInvalidID) {
		t.Fatalf("err = %v, want ErrInvalidID", err)
	}
}

func TestSplitStatements(t *testing.T) {
	script := `-- header comment; not a statement
CREATE TABLE a (x text DEFAULT 'semi;colon', "we;ird" int);
/* block; comment */
CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1; $$;
CREATE FUNCTION g() RETURNS text LANGUAGE sql AS $body$ SELECT 'it''s; fine' $body$;
SELECT 'trailing'   -- no semicolon
`
	got := splitStatements(script)
	want := []string{
		"-- header comment; not a statement\nCREATE TABLE a (x text DEFAULT 'semi;colon', \"we;ird\" int)",
		"/* block; comment */\nCREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1; $$",
		"CREATE FUNCTION g() RETURNS text LANGUAGE sql AS $body$ SELECT 'it''s; fine' $body$",
		"SELECT 'trailing'   -- no semicolon",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d statements: %q", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("statement %d:\n got %q\nwant %q", i, got[i], want[i])
		}
	}
	if n := len(splitStatements("-- only a comment\n;\n  ;")); n != 0 {
		t.Errorf("comment-only script gave %d statements", n)
	}
}

func TestMigrationsHaveNoQuestionMarks(t *testing.T) {
	// Laravel Go rewrites ? into bind parameters, so migration SQL must not contain one.
	for _, m := range Migrations() {
		for _, s := range m.Statements {
			if strings.Contains(s, "?") {
				t.Errorf("migration %d contains '?': %s", m.Version, s)
			}
		}
	}
	stmts, _ := RLSStatements("notes")
	for _, s := range stmts {
		if strings.Contains(s, "?") {
			t.Errorf("RLS statement contains '?': %s", s)
		}
	}
}
