package jatigilaravel

import (
	"errors"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/crommixmali/jatigi"
)

func resolve(t *testing.T, cfg Config, host string, header map[string]string) (string, error) {
	t.Helper()
	res, err := buildResolver(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://"+host+"/", nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	return res.Resolve(r)
}

func TestBuildResolverNeedsAMethod(t *testing.T) {
	if _, err := buildResolver(Config{}); err == nil {
		t.Fatal("a config with no resolution method should fail at start-up")
	}
}

func TestResolution(t *testing.T) {
	cfg := Config{
		BaseDomain:    "app.example.com",
		Reserved:      []string{"www", "api"},
		CustomDomains: true,
		Header:        "X-Tenant",
	}
	cases := []struct {
		host   string
		header string
		want   string
		err    error
	}{
		{"acme.app.example.com", "", "acme", nil},
		{"app.acme.com", "", "app.acme.com", nil},           // custom domain
		{"app.acme.com:8443", "", "app.acme.com", nil},      // port ignored
		{"app.example.com", "", "", jatigi.ErrNoTenant},     // the app itself
		{"www.app.example.com", "", "", jatigi.ErrNoTenant}, // reserved, not a custom domain
		{"api.app.example.com", "globex", "globex", nil},    // API host, header
		{"a.b.app.example.com", "", "", jatigi.ErrNoTenant}, // too deep, not a custom domain
	}
	for _, c := range cases {
		h := map[string]string{}
		if c.header != "" {
			h["X-Tenant"] = c.header
		}
		got, err := resolve(t, cfg, c.host, h)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: got %q, %v; want %q, %v", c.host, got, err, c.want, c.err)
		}
	}
}

func TestCustomResolverWins(t *testing.T) {
	cfg := Config{BaseDomain: "app.example.com", Resolver: jatigi.Header("X-Org")}
	got, err := resolve(t, cfg, "acme.app.example.com", map[string]string{"X-Org": "initech"})
	if got != "initech" || err != nil {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMigrations(t *testing.T) {
	ms := Migrations()
	if len(ms) == 0 {
		t.Fatal("no migrations")
	}
	var names []string
	for _, m := range ms {
		if !strings.HasPrefix(m.Name, migrationEpoch+"_") || !strings.Contains(m.Name, "_jatigi_") || m.Run == nil {
			t.Errorf("bad migration %+v", m)
		}
		names = append(names, m.Name)
	}
	if !sort.StringsAreSorted(names) {
		t.Errorf("migration names must sort in version order: %v", names)
	}
	if ms[0].Name != "2026_12_17_000001_jatigi_init" {
		t.Errorf("first migration name %q", ms[0].Name)
	}
}

func TestSplitList(t *testing.T) {
	got := splitList(" WWW, api,,  ")
	if strings.Join(got, "|") != "www|api" {
		t.Fatalf("got %q", got)
	}
	if splitList("") != nil {
		t.Fatal("empty list should be nil, so the default applies")
	}
}
