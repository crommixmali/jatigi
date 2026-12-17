package jatigi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/crommixmali/jatigi"
)

func Example() {
	store := jatigi.NewMemoryStore()
	store.Add(jatigi.Tenant{
		ID:     jatigi.NewID(),
		Slug:   "acme",
		Name:   "Acme Inc.",
		Status: jatigi.StatusActive,
		Plan:   "pro",
	})

	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := jatigi.MustFromContext(r.Context())
		fmt.Fprintf(w, "hello %s (pro: %t)", t.Name, t.OnPlan("pro"))
	})

	resolve := jatigi.Chain(
		jatigi.Subdomain("app.example.com", "www"),
		jatigi.Header("X-Tenant"),
	)
	handler := jatigi.Middleware(resolve, store)(app)

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "http://acme.app.example.com/", nil))
	fmt.Println(w.Body.String())
	// Output: hello Acme Inc. (pro: true)
}
