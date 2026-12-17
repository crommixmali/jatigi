package jatigi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"testing"
	"time"
)

var uuidv7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewIDFormat(t *testing.T) {
	seen := map[ID]bool{}
	for i := 0; i < 1000; i++ {
		id := NewID()
		if !uuidv7.MatchString(string(id)) {
			t.Fatalf("not a UUIDv7: %s", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %s", id)
		}
		seen[id] = true
	}
}

func TestNewIDTimeOrdered(t *testing.T) {
	base := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var ids []string
	for i := 0; i < 50; i++ {
		ids = append(ids, string(newIDAt(base.Add(time.Duration(i)*time.Millisecond))))
	}
	if !sort.StringsAreSorted(ids) {
		t.Fatal("ids from increasing milliseconds should sort by time")
	}
}

func TestParseID(t *testing.T) {
	id := NewID()
	got, err := ParseID(string(id))
	if err != nil || got != id {
		t.Fatalf("ParseID(%s) = %s, %v", id, got, err)
	}
	upper := "0193A5B2-7C4D-7E8F-9A0B-1C2D3E4F5A6B"
	got, err = ParseID(upper)
	if err != nil || got != "0193a5b2-7c4d-7e8f-9a0b-1c2d3e4f5a6b" {
		t.Fatalf("ParseID(upper) = %s, %v", got, err)
	}
	for _, bad := range []string{"", "acme", "0193a5b2-7c4d-7e8f-9a0b-1c2d3e4f5a6", "0193a5b2x7c4d-7e8f-9a0b-1c2d3e4f5a6b", "0193a5b2-7c4d-7e8f-9a0b-1c2d3e4f5a6z"} {
		if _, err := ParseID(bad); !errors.Is(err, ErrInvalidID) {
			t.Errorf("ParseID(%q) err = %v, want ErrInvalidID", bad, err)
		}
	}
}

func req(host string, header map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	return r
}

func TestSubdomain(t *testing.T) {
	res := Subdomain("app.example.com", "www", "API")
	cases := []struct {
		host, want string
		err        error
	}{
		{"acme.app.example.com", "acme", nil},
		{"ACME.App.Example.com:8443", "acme", nil},
		{"app.example.com", "", ErrNoTenant},
		{"a.b.app.example.com", "", ErrNoTenant},
		{"www.app.example.com", "", ErrNoTenant},
		{"api.app.example.com", "", ErrNoTenant},
		{"acme.example.com", "", ErrNoTenant},
		{"evilapp.example.com", "", ErrNoTenant},
	}
	for _, c := range cases {
		got, err := res.Resolve(req(c.host, nil))
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: got %q, %v; want %q, %v", c.host, got, err, c.want, c.err)
		}
	}
}

func TestHeaderAndDomain(t *testing.T) {
	if got, err := Header("X-Tenant").Resolve(req("x.test", map[string]string{"X-Tenant": " acme "})); got != "acme" || err != nil {
		t.Errorf("Header = %q, %v", got, err)
	}
	if _, err := Header("X-Tenant").Resolve(req("x.test", nil)); !errors.Is(err, ErrNoTenant) {
		t.Errorf("empty header err = %v", err)
	}
	dom := Domain("app.example.com")
	if got, _ := dom.Resolve(req("App.Acme.com:443", nil)); got != "app.acme.com" {
		t.Errorf("Domain = %q", got)
	}
	if _, err := dom.Resolve(req("app.example.com", nil)); !errors.Is(err, ErrNoTenant) {
		t.Errorf("own domain err = %v", err)
	}
}

func TestChain(t *testing.T) {
	boom := errors.New("boom")
	failing := ResolverFunc(func(*http.Request) (string, error) { return "", boom })
	res := Chain(Subdomain("app.example.com"), Header("X-Tenant"))

	if got, _ := res.Resolve(req("acme.app.example.com", map[string]string{"X-Tenant": "other"})); got != "acme" {
		t.Errorf("first resolver should win, got %q", got)
	}
	if got, _ := res.Resolve(req("app.example.com", map[string]string{"X-Tenant": "other"})); got != "other" {
		t.Errorf("fallback should resolve, got %q", got)
	}
	if _, err := res.Resolve(req("app.example.com", nil)); !errors.Is(err, ErrNoTenant) {
		t.Errorf("empty chain result err = %v", err)
	}
	if _, err := Chain(failing, Header("X-Tenant")).Resolve(req("x", map[string]string{"X-Tenant": "a"})); !errors.Is(err, boom) {
		t.Errorf("real errors should stop the chain, got %v", err)
	}
}

func TestMemoryStore(t *testing.T) {
	s := NewMemoryStore()
	acme := Tenant{ID: NewID(), Slug: "acme", Name: "Acme", Status: StatusActive}
	s.Add(acme, "App.Acme.com")

	for _, key := range []string{string(acme.ID), "acme", "ACME", "app.acme.com"} {
		got, err := s.Lookup(context.Background(), key)
		if err != nil || got.ID != acme.ID {
			t.Errorf("Lookup(%q) = %v, %v", key, got, err)
		}
	}
	got, _ := s.Lookup(context.Background(), "acme")
	got.Name = "changed"
	again, _ := s.Lookup(context.Background(), "acme")
	if again.Name != "Acme" {
		t.Error("Lookup must return a copy")
	}
	if _, err := s.Lookup(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing key err = %v", err)
	}
}

func TestMiddleware(t *testing.T) {
	s := NewMemoryStore()
	s.Add(Tenant{ID: NewID(), Slug: "acme", Status: StatusActive})
	s.Add(Tenant{ID: NewID(), Slug: "frozen", Status: StatusSuspended})

	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t, ok := FromContext(r.Context()); ok {
			w.Write([]byte(t.Slug))
			return
		}
		w.Write([]byte("no tenant"))
	})
	res := Subdomain("app.example.com")
	strict := Middleware(res, s)(app)
	optional := Middleware(res, s, Optional())(app)

	cases := []struct {
		name    string
		handler http.Handler
		host    string
		code    int
		body    string
	}{
		{"active tenant", strict, "acme.app.example.com", 200, "acme"},
		{"unknown tenant", strict, "ghost.app.example.com", 404, ""},
		{"suspended tenant", strict, "frozen.app.example.com", 403, ""},
		{"no tenant, strict", strict, "app.example.com", 404, ""},
		{"no tenant, optional", optional, "app.example.com", 200, "no tenant"},
		{"unknown tenant, optional", optional, "ghost.app.example.com", 404, ""},
		{"suspended, optional", optional, "frozen.app.example.com", 403, ""},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		c.handler.ServeHTTP(w, req(c.host, nil))
		if w.Code != c.code {
			t.Errorf("%s: code %d, want %d", c.name, w.Code, c.code)
		}
		if c.body != "" && w.Body.String() != c.body {
			t.Errorf("%s: body %q, want %q", c.name, w.Body.String(), c.body)
		}
	}
}

func TestMiddlewareOnError(t *testing.T) {
	var got error
	h := Middleware(Header("X-Tenant"), NewMemoryStore(), OnError(func(w http.ResponseWriter, r *http.Request, err error) {
		got = err
		w.WriteHeader(http.StatusTeapot)
	}))(http.NotFoundHandler())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req("x.test", map[string]string{"X-Tenant": "ghost"}))
	if w.Code != http.StatusTeapot || !errors.Is(got, ErrNotFound) {
		t.Fatalf("code %d, err %v", w.Code, got)
	}
}

func TestContext(t *testing.T) {
	if _, ok := FromContext(context.Background()); ok {
		t.Error("empty context should hold no tenant")
	}
	if _, ok := FromContext(WithTenant(context.Background(), nil)); ok {
		t.Error("nil tenant should not count")
	}
	defer func() {
		if recover() == nil {
			t.Error("MustFromContext should panic without a tenant")
		}
	}()
	MustFromContext(context.Background())
}

func TestPlanAndRoles(t *testing.T) {
	tn := &Tenant{ID: NewID(), Plan: "pro", Status: StatusActive}
	if !tn.OnPlan("team", "pro") || tn.OnPlan("free") || (*Tenant)(nil).OnPlan("pro") {
		t.Error("OnPlan")
	}
	for _, s := range []string{"member", "Admin", " OWNER "} {
		if _, err := ParseRole(s); err != nil {
			t.Errorf("ParseRole(%q): %v", s, err)
		}
	}
	if _, err := ParseRole("root"); err == nil {
		t.Error("ParseRole should reject unknown roles")
	}
	if !RoleOwner.AtLeast(RoleAdmin) || RoleMember.AtLeast(RoleAdmin) || Role(99).AtLeast(RoleMember) || Role(0).AtLeast(RoleMember) {
		t.Error("AtLeast")
	}
	m := Member{TenantID: tn.ID, UserID: "u1", Role: RoleAdmin}
	other := &Tenant{ID: NewID()}
	if !m.Can(tn, RoleMember) || m.Can(tn, RoleOwner) || m.Can(other, RoleMember) || m.Can(nil, RoleMember) {
		t.Error("Can")
	}
}
