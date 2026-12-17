# jatigi/stripe

Stripe subscriptions for [Jatigi](../README.md) tenants: hosted **Checkout** to subscribe, the **Customer Portal** to manage billing, and **webhooks** that keep each tenant's plan in step with Stripe.

- **Stripe owns money:** customers, subscriptions, invoices, tax.
- **Jatigi owns access:** a local copy of each subscription sets `tenant.Plan`. `tenant.OnPlan("pro")` never calls Stripe.

Standard library only, pinned to Stripe API version `2026-11-18.endive`.

## Set up

1. In Stripe, create a product and a recurring price per plan (for example Pro monthly, Pro yearly, Team).
2. Add a webhook destination pointing at your endpoint (for example `https://app.example.com/stripe/webhook`), in the **thin** format (Stripe's recommendation) or snapshot. Both work. Select these events:
   - `checkout.session.completed`
   - `customer.subscription.created`, `customer.subscription.updated`, `customer.subscription.deleted`
     (in thin format, the `v1.`-prefixed names, for example `v1.customer.subscription.updated`; any other `customer.subscription.*` event is handled too)
3. Run Jatigi's migrations (`pgstore` adds the billing tables).

```go
billing, err := jatigistripe.New(jatigistripe.Config{
    Client:         jatigistripe.NewClient(os.Getenv("STRIPE_SECRET_KEY")),
    Store:          pgstore.New(appDB),
    WebhookSecrets: []string{os.Getenv("STRIPE_WEBHOOK_SECRET")},
    Plans: map[string]string{
        "price_1ProMonthly": "pro",
        "price_1ProYearly":  "pro",
        "price_1Team":       "team",
    },
    FreePlan: "free",
})
```

Use a [restricted key](https://docs.stripe.com/keys/restricted-api-keys) with write access to Customers, Checkout Sessions and Customer Portal sessions, and read access to Subscriptions.

## Use

```go
// "Upgrade" button: send the user to Stripe Checkout.
url, err := billing.Checkout(ctx, tenant, jatigistripe.CheckoutOptions{
    PriceID:    "price_1Team",
    Quantity:   seats,                                   // optional, default 1
    SuccessURL: "https://acme.app.example.com/billing?done=1",
    CancelURL:  "https://acme.app.example.com/billing",  // optional
})
http.Redirect(w, r, url, http.StatusSeeOther)

// "Manage billing" link: the Stripe Customer Portal.
url, err := billing.Portal(ctx, tenant, "https://acme.app.example.com/settings")

// Webhook endpoint (net/http):
mux.Handle("POST /stripe/webhook", billing.WebhookHandler())

// Or from any framework: pass the raw body and the header.
err := billing.HandleWebhook(ctx, rawBody, r.Header.Get("Stripe-Signature"))
```

The plan changes when the webhook arrives, not when `Checkout` returns: a customer can close the tab before paying.

## What the webhook does

1. Verifies the `Stripe-Signature` header (HMAC-SHA256, 5-minute replay window, several secrets during a roll). Anything unsigned answers **400**.
2. Skips events already processed (Stripe can deliver an event twice).
3. Fetches the subscription's **current** state from the API. It never trusts the event body, which may be stale or arrive out of order.
4. Saves it and sets the tenant's plan: the plan of its entitled subscription (`active`, `trialing` or `past_due`), else `FreePlan`.
5. On any failure answers **500**, so Stripe retries for up to three days.

Unknown prices give no plan. Subscriptions of customers Jatigi didn't create, such as another app on the same Stripe account, are ignored.

`past_due` keeps the plan while Stripe retries the card. When Stripe gives up, the subscription becomes `canceled` or `unpaid` and the tenant drops to `FreePlan`.

## Testing your integration

`jatigistripe.Sign(payload, secret, time.Now())` builds a valid `Stripe-Signature` header for tests of your webhook route. With the Stripe CLI:

```sh
stripe listen --forward-to localhost:8000/stripe/webhook   # prints the whsec_ secret to use
```

## Maintenance

- `billing.Sync(ctx, "sub_...")` re-reads one subscription from Stripe, for repairs after an outage longer than Stripe's retry window.
- `pgstore.Store.PruneBillingEvents(ctx, 30*24*time.Hour)` trims the processed-events table. Run it from a daily job.
