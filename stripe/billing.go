// Package jatigistripe connects Jatigi tenants to Stripe subscriptions:
// hosted Checkout to subscribe, the Customer Portal to manage billing, and
// webhooks that keep each tenant's plan in step with Stripe.
//
// Stripe owns money (customers, subscriptions, invoices, tax). Jatigi keeps
// a local copy of each subscription and sets the tenant's plan from it, so
// access checks (tenant.OnPlan) never call Stripe.
//
// Import it as:
//
//	import jatigistripe "github.com/crommixmali/jatigi/stripe"
package jatigistripe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/crommixmali/jatigi"
)

// Provider is the name Jatigi stores Stripe billing state under.
const Provider = "stripe"

// metadataKey links Stripe customers and subscriptions back to tenants.
const metadataKey = "jatigi_tenant_id"

var (
	// ErrUnknownPrice means a checkout asked for a price that is not in
	// Config.Plans. Only configured prices can be bought.
	ErrUnknownPrice = errors.New("stripe: price is not one of the configured plans")
	// ErrNoCustomer means the tenant has never checked out, so it has no
	// Stripe customer and no billing portal.
	ErrNoCustomer = errors.New("stripe: tenant has no Stripe customer yet")
)

// Store keeps billing state. *pgstore.Store implements it.
type Store interface {
	SetPlan(ctx context.Context, id jatigi.ID, plan string) error
	BillingCustomer(ctx context.Context, provider string, id jatigi.ID) (string, error)
	SetBillingCustomer(ctx context.Context, provider string, id jatigi.ID, customerID string) error
	TenantByCustomer(ctx context.Context, provider, customerID string) (jatigi.ID, error)
	SaveSubscription(ctx context.Context, sub jatigi.Subscription) error
	Subscriptions(ctx context.Context, provider string, id jatigi.ID) ([]jatigi.Subscription, error)
	BillingEventProcessed(ctx context.Context, provider, eventID string) (bool, error)
	MarkBillingEventProcessed(ctx context.Context, provider, eventID, eventType string) error
}

// Config sets up Billing.
type Config struct {
	Client *Client
	Store  Store
	// WebhookSecrets are the endpoint signing secrets (whsec_...). Give two
	// while rolling a secret.
	WebhookSecrets []string
	// Plans maps Stripe price IDs to Jatigi plan keys:
	//	{"price_1Pro...": "pro", "price_1ProYearly...": "pro", "price_1Team...": "team"}
	Plans map[string]string
	// FreePlan is the plan of a tenant with no entitled subscription. Often "".
	FreePlan string
	// Tolerance for webhook timestamps; DefaultTolerance if zero.
	Tolerance time.Duration
	// Now is the clock, for tests; time.Now if nil.
	Now func() time.Time
}

// Billing is Jatigi's Stripe integration. Create it with New.
type Billing struct{ cfg Config }

// New checks cfg and returns a Billing.
func New(cfg Config) (*Billing, error) {
	switch {
	case cfg.Client == nil || cfg.Client.Key == "":
		return nil, errors.New("stripe: Config.Client with an API key is required")
	case cfg.Store == nil:
		return nil, errors.New("stripe: Config.Store is required")
	case len(cfg.Plans) == 0:
		return nil, errors.New("stripe: Config.Plans needs at least one price")
	}
	secrets := 0
	for _, s := range cfg.WebhookSecrets {
		if s != "" {
			secrets++
		}
	}
	if secrets == 0 {
		return nil, errors.New("stripe: Config.WebhookSecrets needs the endpoint's signing secret")
	}
	if cfg.Tolerance == 0 {
		cfg.Tolerance = DefaultTolerance
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Billing{cfg: cfg}, nil
}

// CheckoutOptions describe a subscription purchase.
type CheckoutOptions struct {
	PriceID             string // must be a key of Config.Plans
	Quantity            int64  // seats; 1 if zero
	SuccessURL          string // where Stripe sends the customer after paying
	CancelURL           string // optional: where the back button goes
	AllowPromotionCodes bool
}

// Checkout starts a Stripe Checkout for the tenant and returns the URL to
// redirect the user to. The tenant's Stripe customer is created on first use
// and reused after. The plan changes when the webhook confirms payment, not
// here.
func (b *Billing) Checkout(ctx context.Context, t *jatigi.Tenant, o CheckoutOptions) (string, error) {
	if _, ok := b.cfg.Plans[o.PriceID]; !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownPrice, o.PriceID)
	}
	if o.SuccessURL == "" {
		return "", errors.New("stripe: CheckoutOptions.SuccessURL is required")
	}
	if o.Quantity <= 0 {
		o.Quantity = 1
	}
	cus, err := b.customerFor(ctx, t)
	if err != nil {
		return "", err
	}
	form := url.Values{
		"mode":                    {"subscription"},
		"customer":                {cus},
		"line_items[0][price]":    {o.PriceID},
		"line_items[0][quantity]": {strconv.FormatInt(o.Quantity, 10)},
		"success_url":             {o.SuccessURL},
		"client_reference_id":     {string(t.ID)},
		"subscription_data[metadata][" + metadataKey + "]": {string(t.ID)},
	}
	if o.CancelURL != "" {
		form.Set("cancel_url", o.CancelURL)
	}
	if o.AllowPromotionCodes {
		form.Set("allow_promotion_codes", "true")
	}
	s, err := b.cfg.Client.createCheckoutSession(ctx, form)
	if err != nil {
		return "", err
	}
	return s.URL, nil
}

// Portal returns a Stripe Customer Portal URL where the tenant manages its
// subscription, payment methods and invoices. It returns ErrNoCustomer if
// the tenant never checked out.
func (b *Billing) Portal(ctx context.Context, t *jatigi.Tenant, returnURL string) (string, error) {
	cus, err := b.cfg.Store.BillingCustomer(ctx, Provider, t.ID)
	if errors.Is(err, jatigi.ErrNotFound) {
		return "", ErrNoCustomer
	}
	if err != nil {
		return "", err
	}
	form := url.Values{"customer": {cus}}
	if returnURL != "" {
		form.Set("return_url", returnURL)
	}
	s, err := b.cfg.Client.createPortalSession(ctx, form)
	if err != nil {
		return "", err
	}
	return s.URL, nil
}

// customerFor returns the tenant's Stripe customer, creating it if needed.
// The idempotency key makes concurrent first checkouts share one customer
// at Stripe, and the store keeps the first link.
func (b *Billing) customerFor(ctx context.Context, t *jatigi.Tenant) (string, error) {
	cus, err := b.cfg.Store.BillingCustomer(ctx, Provider, t.ID)
	if err == nil {
		return cus, nil
	}
	if !errors.Is(err, jatigi.ErrNotFound) {
		return "", err
	}
	form := url.Values{"metadata[" + metadataKey + "]": {string(t.ID)}}
	if t.Name != "" {
		form.Set("name", t.Name)
	}
	c, err := b.cfg.Client.createCustomer(ctx, form, "jatigi-customer-"+string(t.ID))
	if err != nil {
		return "", err
	}
	if err := b.cfg.Store.SetBillingCustomer(ctx, Provider, t.ID, c.ID); err != nil {
		return "", err
	}
	return b.cfg.Store.BillingCustomer(ctx, Provider, t.ID)
}

// HandleWebhook verifies and processes one webhook delivery: the raw body
// and the Stripe-Signature header. Return its error to Stripe as a non-2xx
// status so Stripe retries; ErrInvalidSignature and ErrBadPayload are the
// caller's 400s.
//
// It handles checkout.session.completed and every customer.subscription.*
// event, in Stripe's thin or snapshot format, and ignores the rest. An
// event already processed is skipped.
func (b *Billing) HandleWebhook(ctx context.Context, payload []byte, signature string) error {
	if err := VerifySignature(payload, signature, b.cfg.WebhookSecrets, b.cfg.Tolerance, b.cfg.Now()); err != nil {
		return err
	}
	ev, err := parseEvent(payload)
	if err != nil {
		return err
	}
	done, err := b.cfg.Store.BillingEventProcessed(ctx, Provider, ev.ID)
	if err != nil || done {
		return err
	}
	switch {
	case ev.Type == "checkout.session.completed":
		err = b.checkoutCompleted(ctx, ev.ObjectID)
	case strings.HasPrefix(ev.Type, "customer.subscription."):
		err = b.Sync(ctx, ev.ObjectID)
	}
	if err != nil {
		return fmt.Errorf("stripe: event %s (%s): %w", ev.ID, ev.Type, err)
	}
	return b.cfg.Store.MarkBillingEventProcessed(ctx, Provider, ev.ID, ev.Type)
}

func (b *Billing) checkoutCompleted(ctx context.Context, sessionID string) error {
	s, err := b.cfg.Client.getCheckoutSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if s.Mode != "subscription" || s.Subscription == "" {
		return nil
	}
	if id, err := jatigi.ParseID(s.ClientReferenceID); err == nil && s.Customer != "" {
		if err := b.cfg.Store.SetBillingCustomer(ctx, Provider, id, s.Customer); err != nil {
			return err
		}
	}
	return b.Sync(ctx, s.Subscription)
}

// Sync fetches a subscription from Stripe, stores it and resets its
// tenant's plan. Webhooks call it; call it yourself to repair state, for
// example after an outage longer than Stripe's three days of retries.
// Subscriptions of customers Jatigi does not know are ignored.
func (b *Billing) Sync(ctx context.Context, subscriptionID string) error {
	if subscriptionID == "" {
		return errors.New("no subscription ID")
	}
	sub, err := b.cfg.Client.getSubscription(ctx, subscriptionID)
	if err != nil {
		return err
	}
	tenantID, err := b.tenantOf(ctx, sub)
	if errors.Is(err, jatigi.ErrNotFound) {
		return nil // not ours: another app on the same Stripe account
	}
	if err != nil {
		return err
	}
	local := jatigi.Subscription{
		Provider:          Provider,
		ID:                sub.ID,
		TenantID:          tenantID,
		CustomerID:        sub.Customer,
		Status:            sub.Status,
		CancelAtPeriodEnd: sub.CancelAtPeriodEnd,
	}
	if item, ok := b.mainItem(sub); ok {
		local.PriceID = item.Price.ID
		local.Quantity = item.Quantity
		if item.CurrentPeriodEnd > 0 {
			local.CurrentPeriodEnd = time.Unix(item.CurrentPeriodEnd, 0).UTC()
		}
	}
	if err := b.cfg.Store.SaveSubscription(ctx, local); err != nil {
		return err
	}
	return b.refreshPlan(ctx, tenantID)
}

func (b *Billing) tenantOf(ctx context.Context, sub *subscription) (jatigi.ID, error) {
	id, err := b.cfg.Store.TenantByCustomer(ctx, Provider, sub.Customer)
	if !errors.Is(err, jatigi.ErrNotFound) {
		return id, err
	}
	// The customer link is missing (for example checkout.session.completed
	// has not arrived yet): fall back to the metadata Checkout set.
	id, perr := jatigi.ParseID(sub.Metadata[metadataKey])
	if perr != nil {
		return "", jatigi.ErrNotFound
	}
	if err := b.cfg.Store.SetBillingCustomer(ctx, Provider, id, sub.Customer); err != nil {
		return "", err
	}
	return id, nil
}

// mainItem picks the item that decides the plan: the first whose price is
// configured, else the first.
func (b *Billing) mainItem(sub *subscription) (subscriptionItem, bool) {
	for _, it := range sub.Items.Data {
		if _, ok := b.cfg.Plans[it.Price.ID]; ok {
			return it, true
		}
	}
	if len(sub.Items.Data) > 0 {
		return sub.Items.Data[0], true
	}
	return subscriptionItem{}, false
}

// refreshPlan sets the tenant's plan from its entitled subscriptions: the
// one running longest wins; with none, FreePlan.
func (b *Billing) refreshPlan(ctx context.Context, id jatigi.ID) error {
	subs, err := b.cfg.Store.Subscriptions(ctx, Provider, id)
	if err != nil {
		return err
	}
	plan := b.cfg.FreePlan
	for _, s := range subs {
		if p, ok := b.cfg.Plans[s.PriceID]; ok && s.Entitled() {
			plan = p
			break
		}
	}
	return b.cfg.Store.SetPlan(ctx, id, plan)
}

// WebhookHandler is a net/http handler for Stripe's webhook endpoint:
// 200 when handled, 400 for a bad signature or body (Stripe stops
// retrying), 500 otherwise (Stripe retries for up to three days).
func (b *Billing) WebhookHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		err = b.HandleWebhook(r.Context(), payload, r.Header.Get("Stripe-Signature"))
		switch {
		case errors.Is(err, ErrInvalidSignature), errors.Is(err, ErrBadPayload):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case err != nil:
			http.Error(w, "webhook processing failed", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"received":true}`))
		}
	})
}
