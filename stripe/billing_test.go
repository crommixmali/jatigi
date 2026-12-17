package jatigistripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crommixmali/jatigi"
)

// ---------- in-memory Store ----------

type memStore struct {
	mu        sync.Mutex
	plans     map[jatigi.ID]string
	customers map[jatigi.ID]string
	subs      map[string]jatigi.Subscription
	events    map[string]string
}

func newMemStore() *memStore {
	return &memStore{plans: map[jatigi.ID]string{}, customers: map[jatigi.ID]string{},
		subs: map[string]jatigi.Subscription{}, events: map[string]string{}}
}

func (m *memStore) SetPlan(_ context.Context, id jatigi.ID, plan string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plans[id] = plan
	return nil
}
func (m *memStore) BillingCustomer(_ context.Context, _ string, id jatigi.ID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.customers[id]
	if !ok {
		return "", jatigi.ErrNotFound
	}
	return c, nil
}
func (m *memStore) SetBillingCustomer(_ context.Context, _ string, id jatigi.ID, cus string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.customers[id]; !ok {
		m.customers[id] = cus
	}
	return nil
}
func (m *memStore) TenantByCustomer(_ context.Context, _ string, cus string) (jatigi.ID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.customers {
		if c == cus {
			return id, nil
		}
	}
	return "", jatigi.ErrNotFound
}
func (m *memStore) SaveSubscription(_ context.Context, s jatigi.Subscription) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subs[s.ID] = s
	return nil
}
func (m *memStore) Subscriptions(_ context.Context, _ string, id jatigi.ID) ([]jatigi.Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []jatigi.Subscription
	for _, s := range m.subs {
		if s.TenantID == id {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CurrentPeriodEnd.After(out[j].CurrentPeriodEnd) })
	return out, nil
}
func (m *memStore) BillingEventProcessed(_ context.Context, _ string, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.events[id]
	return ok, nil
}
func (m *memStore) MarkBillingEventProcessed(_ context.Context, _ string, id, typ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events[id] = typ
	return nil
}
func (m *memStore) plan(id jatigi.ID) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.plans[id]
}

// ---------- fake Stripe ----------

type fakeStripe struct {
	mu        sync.Mutex
	srv       *httptest.Server
	customers map[string]string // idempotency key -> customer ID
	subs      map[string]map[string]any
	sessions  map[string]map[string]any
	requests  []*recorded
	failNext  int // answer the next N requests with 500
	nextID    int
}

type recorded struct {
	Method, Path string
	Form         url.Values
	Header       http.Header
}

func newFakeStripe(t *testing.T) *fakeStripe {
	f := &fakeStripe{customers: map[string]string{}, subs: map[string]map[string]any{}, sessions: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStripe) id(prefix string) string {
	f.nextID++
	return fmt.Sprintf("%s_%04d", prefix, f.nextID)
}

func (f *fakeStripe) serve(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, &recorded{r.Method, r.URL.Path, r.PostForm, r.Header.Clone()})
	if f.failNext > 0 {
		f.failNext--
		w.WriteHeader(500)
		fmt.Fprint(w, `{"error":{"type":"api_error","message":"try again"}}`)
		return
	}
	if r.Header.Get("Authorization") != "Bearer sk_test_123" {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"error":{"type":"invalid_request_error","message":"bad key"}}`)
		return
	}
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/customers":
		key := r.Header.Get("Idempotency-Key")
		if _, ok := f.customers[key]; !ok {
			f.customers[key] = f.id("cus")
		}
		reply(map[string]any{"id": f.customers[key]})
	case r.Method == "POST" && r.URL.Path == "/v1/checkout/sessions":
		id := f.id("cs")
		f.sessions[id] = map[string]any{"id": id, "mode": r.PostForm.Get("mode"), "customer": r.PostForm.Get("customer"),
			"client_reference_id": r.PostForm.Get("client_reference_id"), "url": "https://checkout.stripe.test/" + id}
		reply(f.sessions[id])
	case r.Method == "POST" && r.URL.Path == "/v1/billing_portal/sessions":
		reply(map[string]any{"url": "https://billing.stripe.test/" + r.PostForm.Get("customer")})
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/subscriptions/"):
		s, ok := f.subs[strings.TrimPrefix(r.URL.Path, "/v1/subscriptions/")]
		if !ok {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such subscription"}}`)
			return
		}
		reply(s)
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/checkout/sessions/"):
		reply(f.sessions[strings.TrimPrefix(r.URL.Path, "/v1/checkout/sessions/")])
	default:
		w.WriteHeader(404)
		fmt.Fprint(w, `{"error":{"type":"invalid_request_error","message":"unknown route"}}`)
	}
}

// completeCheckout simulates the customer paying: Stripe creates the
// subscription and marks the session complete.
func (f *fakeStripe) completeCheckout(sessionID, price string, qty int64, tenantMeta string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[sessionID]
	sub := f.id("sub")
	f.subs[sub] = map[string]any{
		"id": sub, "customer": s["customer"], "status": "active", "cancel_at_period_end": false,
		"metadata": map[string]string{metadataKey: tenantMeta},
		"items": map[string]any{"data": []any{map[string]any{
			"price": map[string]any{"id": price}, "quantity": qty,
			"current_period_end": time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC).Unix()}}},
	}
	s["subscription"] = sub
	return sub
}

func (f *fakeStripe) setSubStatus(id, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[id]["status"] = status
}

func (f *fakeStripe) count(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func (f *fakeStripe) last(method, path string) *recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if r := f.requests[i]; r.Method == method && r.Path == path {
			return r
		}
	}
	return nil
}

// ---------- helpers ----------

const secret = "whsec_test_secret"

var now = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func setup(t *testing.T) (*Billing, *fakeStripe, *memStore, *jatigi.Tenant) {
	t.Helper()
	f := newFakeStripe(t)
	store := newMemStore()
	b, err := New(Config{
		Client:         &Client{Key: "sk_test_123", BaseURL: f.srv.URL},
		Store:          store,
		WebhookSecrets: []string{secret},
		Plans:          map[string]string{"price_pro": "pro", "price_team": "team"},
		FreePlan:       "free",
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return b, f, store, &jatigi.Tenant{ID: jatigi.NewID(), Slug: "acme", Name: "Acme Inc."}
}

func thin(id, typ, objectID string) []byte {
	b, _ := json.Marshal(map[string]any{"id": id, "object": "v2.core.event", "type": "v1." + typ,
		"related_object": map[string]any{"id": objectID, "type": strings.Split(typ, ".")[0]}})
	return b
}

func snapshot(id, typ, objectID string) []byte {
	b, _ := json.Marshal(map[string]any{"id": id, "object": "event", "type": typ,
		"data": map[string]any{"object": map[string]any{"id": objectID, "status": "stale snapshot"}}})
	return b
}

func deliver(t *testing.T, b *Billing, payload []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/stripe/webhook", strings.NewReader(string(payload)))
	r.Header.Set("Stripe-Signature", Sign(payload, secret, now))
	w := httptest.NewRecorder()
	b.WebhookHandler().ServeHTTP(w, r)
	return w
}

// ---------- tests ----------

func TestNewValidates(t *testing.T) {
	ok := Config{Client: NewClient("sk"), Store: newMemStore(), WebhookSecrets: []string{"whsec"}, Plans: map[string]string{"p": "pro"}}
	if _, err := New(ok); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Config){
		"no client":  func(c *Config) { c.Client = nil },
		"no key":     func(c *Config) { c.Client = NewClient("") },
		"no store":   func(c *Config) { c.Store = nil },
		"no plans":   func(c *Config) { c.Plans = nil },
		"no secrets": func(c *Config) { c.WebhookSecrets = []string{""} },
	} {
		c := ok
		mut(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckoutAndPortal(t *testing.T) {
	ctx := context.Background()
	b, f, store, acme := setup(t)

	if _, err := b.Portal(ctx, acme, "https://x"); !errors.Is(err, ErrNoCustomer) {
		t.Fatalf("Portal before checkout: %v", err)
	}
	if _, err := b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_unknown", SuccessURL: "https://x"}); !errors.Is(err, ErrUnknownPrice) {
		t.Fatalf("unknown price: %v", err)
	}

	u, err := b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_team", Quantity: 5,
		SuccessURL: "https://acme.app.test/billing?ok=1", CancelURL: "https://acme.app.test/billing", AllowPromotionCodes: true})
	if err != nil || !strings.HasPrefix(u, "https://checkout.stripe.test/cs_") {
		t.Fatalf("Checkout = %q, %v", u, err)
	}
	req := f.last("POST", "/v1/checkout/sessions")
	cus, _ := store.BillingCustomer(ctx, Provider, acme.ID)
	want := map[string]string{
		"mode": "subscription", "customer": cus, "line_items[0][price]": "price_team", "line_items[0][quantity]": "5",
		"success_url": "https://acme.app.test/billing?ok=1", "cancel_url": "https://acme.app.test/billing",
		"client_reference_id": string(acme.ID), "subscription_data[metadata][jatigi_tenant_id]": string(acme.ID),
		"allow_promotion_codes": "true",
	}
	for k, v := range want {
		if got := req.Form.Get(k); got != v {
			t.Errorf("checkout param %s = %q, want %q", k, got, v)
		}
	}
	if req.Header.Get("Stripe-Version") != APIVersion || req.Header.Get("Idempotency-Key") == "" {
		t.Errorf("headers: version %q, idempotency %q", req.Header.Get("Stripe-Version"), req.Header.Get("Idempotency-Key"))
	}
	custReq := f.last("POST", "/v1/customers")
	if custReq.Form.Get("name") != "Acme Inc." || custReq.Form.Get("metadata[jatigi_tenant_id]") != string(acme.ID) {
		t.Errorf("customer params: %v", custReq.Form)
	}

	// A second checkout reuses the customer.
	if _, err := b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_pro", SuccessURL: "https://x"}); err != nil {
		t.Fatal(err)
	}
	if n := f.count("POST", "/v1/customers"); n != 1 {
		t.Errorf("customers created: %d, want 1", n)
	}
	if got := f.last("POST", "/v1/checkout/sessions").Form.Get("line_items[0][quantity]"); got != "1" {
		t.Errorf("default quantity %q", got)
	}

	p, err := b.Portal(ctx, acme, "https://acme.app.test/settings")
	if err != nil || p != "https://billing.stripe.test/"+cus {
		t.Fatalf("Portal = %q, %v", p, err)
	}
	if got := f.last("POST", "/v1/billing_portal/sessions").Form.Get("return_url"); got != "https://acme.app.test/settings" {
		t.Errorf("return_url %q", got)
	}
}

func TestConcurrentFirstCheckoutsShareOneCustomer(t *testing.T) {
	ctx := context.Background()
	b, f, _, acme := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_pro", SuccessURL: "https://x"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	f.mu.Lock()
	n := len(f.customers)
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("Stripe customers: %d, want 1", n)
	}
}

func TestWebhookLifecycle(t *testing.T) {
	for name, format := range map[string]func(id, typ, obj string) []byte{"thin": thin, "snapshot": snapshot} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b, f, store, acme := setup(t)

			b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_team", Quantity: 5, SuccessURL: "https://x"})
			session := f.last("POST", "/v1/checkout/sessions")
			_ = session
			var sessionID string
			for id := range f.sessions {
				sessionID = id
			}
			sub := f.completeCheckout(sessionID, "price_team", 5, string(acme.ID))

			// Customer pays: checkout.session.completed.
			if w := deliver(t, b, format("evt_1", "checkout.session.completed", sessionID)); w.Code != 200 {
				t.Fatalf("checkout.session.completed: %d %s", w.Code, w.Body)
			}
			if got := store.plan(acme.ID); got != "team" {
				t.Fatalf("plan after checkout = %q, want team", got)
			}
			saved := store.subs[sub]
			if saved.Quantity != 5 || saved.PriceID != "price_team" || saved.Status != "active" ||
				!saved.CurrentPeriodEnd.Equal(time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("saved subscription %+v", saved)
			}

			// Card fails: past_due keeps the plan.
			f.setSubStatus(sub, "past_due")
			deliver(t, b, format("evt_2", "customer.subscription.updated", sub))
			if got := store.plan(acme.ID); got != "team" {
				t.Errorf("plan while past_due = %q, want team", got)
			}

			// Redelivery of an old event is skipped.
			before := f.count("GET", "/v1/subscriptions/"+sub)
			if w := deliver(t, b, format("evt_2", "customer.subscription.updated", sub)); w.Code != 200 {
				t.Fatalf("duplicate: %d", w.Code)
			}
			if after := f.count("GET", "/v1/subscriptions/"+sub); after != before {
				t.Error("duplicate event was processed again")
			}

			// Canceled: back to the free plan, even if the event's snapshot is stale.
			f.setSubStatus(sub, "canceled")
			deliver(t, b, format("evt_3", "customer.subscription.deleted", sub))
			if got := store.plan(acme.ID); got != "free" {
				t.Errorf("plan after cancel = %q, want free", got)
			}

			// Unrelated events are acknowledged and ignored.
			if w := deliver(t, b, format("evt_4", "invoice.paid", "in_1")); w.Code != 200 {
				t.Errorf("ignored event: %d", w.Code)
			}
		})
	}
}

func TestSubscriptionEventBeforeCheckoutEvent(t *testing.T) {
	// Stripe does not guarantee order: the subscription event can arrive
	// before checkout.session.completed. The metadata Checkout set links it.
	ctx := context.Background()
	b, f, store, acme := setup(t)
	b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_pro", SuccessURL: "https://x"})
	var sessionID string
	for id := range f.sessions {
		sessionID = id
	}
	sub := f.completeCheckout(sessionID, "price_pro", 1, string(acme.ID))
	store.customers = map[jatigi.ID]string{} // as if the customer link were never saved

	if w := deliver(t, b, thin("evt_1", "customer.subscription.created", sub)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := store.plan(acme.ID); got != "pro" {
		t.Fatalf("plan = %q, want pro", got)
	}
	if _, err := store.TenantByCustomer(ctx, Provider, f.subs[sub]["customer"].(string)); err != nil {
		t.Error("customer link not restored from metadata")
	}
}

func TestForeignSubscriptionIgnored(t *testing.T) {
	b, f, store, _ := setup(t)
	f.subs["sub_other"] = map[string]any{"id": "sub_other", "customer": "cus_other", "status": "active",
		"items": map[string]any{"data": []any{map[string]any{"price": map[string]any{"id": "price_pro"}, "quantity": 1}}}}
	if w := deliver(t, b, thin("evt_x", "customer.subscription.created", "sub_other")); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	if len(store.subs) != 0 || len(store.plans) != 0 {
		t.Error("a subscription of an unknown customer was stored")
	}
}

func TestWebhookRejectsBadRequests(t *testing.T) {
	b, _, store, _ := setup(t)
	payload := thin("evt_1", "customer.subscription.updated", "sub_1")
	cases := map[string]struct {
		sig  string
		body []byte
	}{
		"no signature":     {"", payload},
		"wrong secret":     {Sign(payload, "whsec_other", now), payload},
		"tampered body":    {Sign(payload, secret, now), append([]byte(nil), append(payload, ' ')...)},
		"replayed (old)":   {Sign(payload, secret, now.Add(-6*time.Minute)), payload},
		"not json":         {Sign([]byte("nope"), secret, now), []byte("nope")},
		"event without id": {Sign([]byte(`{"type":"x"}`), secret, now), []byte(`{"type":"x"}`)},
	}
	for name, c := range cases {
		r := httptest.NewRequest("POST", "/", strings.NewReader(string(c.body)))
		r.Header.Set("Stripe-Signature", c.sig)
		w := httptest.NewRecorder()
		b.WebhookHandler().ServeHTTP(w, r)
		if w.Code != 400 {
			t.Errorf("%s: %d, want 400", name, w.Code)
		}
	}
	if len(store.events) != 0 {
		t.Error("a rejected request was recorded")
	}
	w := httptest.NewRecorder()
	b.WebhookHandler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 405 {
		t.Errorf("GET: %d", w.Code)
	}
}

func TestWebhookFailureIsRetried(t *testing.T) {
	// A Stripe API failure answers 500 and leaves the event unrecorded, so
	// Stripe's redelivery processes it.
	ctx := context.Background()
	b, f, store, acme := setup(t)
	b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_pro", SuccessURL: "https://x"})
	var sessionID string
	for id := range f.sessions {
		sessionID = id
	}
	sub := f.completeCheckout(sessionID, "price_pro", 1, string(acme.ID))

	f.mu.Lock()
	f.failNext = 3 // more than the client's retries
	f.mu.Unlock()
	if w := deliver(t, b, thin("evt_1", "customer.subscription.created", sub)); w.Code != 500 {
		t.Fatalf("code %d, want 500", w.Code)
	}
	if len(store.events) != 0 {
		t.Fatal("failed event marked processed")
	}
	if w := deliver(t, b, thin("evt_1", "customer.subscription.created", sub)); w.Code != 200 {
		t.Fatalf("redelivery: %d", w.Code)
	}
	if store.plan(acme.ID) != "pro" {
		t.Error("plan not set after redelivery")
	}
}

func TestClientRetriesTransientErrors(t *testing.T) {
	ctx := context.Background()
	b, f, _, acme := setup(t)
	f.mu.Lock()
	f.failNext = 2 // within the client's 3 attempts
	f.mu.Unlock()
	if _, err := b.Checkout(ctx, acme, CheckoutOptions{PriceID: "price_pro", SuccessURL: "https://x"}); err != nil {
		t.Fatalf("Checkout after 2 transient failures: %v", err)
	}
	// The retried customer creation reused one idempotency key.
	keys := map[string]bool{}
	f.mu.Lock()
	for _, r := range f.requests {
		if r.Path == "/v1/customers" {
			keys[r.Header.Get("Idempotency-Key")] = true
		}
	}
	f.mu.Unlock()
	if len(keys) != 1 {
		t.Errorf("customer retries used %d idempotency keys, want 1", len(keys))
	}
}

func TestAPIErrors(t *testing.T) {
	ctx := context.Background()
	f := newFakeStripe(t)
	c := &Client{Key: "sk_wrong", BaseURL: f.srv.URL}
	_, err := c.getSubscription(ctx, "sub_1")
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 || apiErr.Message != "bad key" {
		t.Fatalf("err = %v", err)
	}
	c.Key = "sk_test_123"
	if _, err := c.getSubscription(ctx, "sub_missing"); !IsNotFound(err) {
		t.Fatalf("missing subscription err = %v", err)
	}
	if n := f.count("GET", "/v1/subscriptions/sub_missing"); n != 1 {
		t.Errorf("404 was retried %d times", n-1)
	}
}
