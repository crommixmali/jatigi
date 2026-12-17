package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/crommixmali/jatigi"
)

// The methods below store billing state for the billing modules
// (jatigi/stripe). They take a provider name ("stripe") so the tables can
// hold more than one provider.

// BillingCustomer returns the tenant's customer ID at provider, or
// jatigi.ErrNotFound.
func (s *Store) BillingCustomer(ctx context.Context, provider string, id jatigi.ID) (string, error) {
	var cus string
	err := s.db.QueryRowContext(ctx,
		`SELECT customer_id FROM jatigi_billing_customers WHERE tenant_id = $1 AND provider = $2`,
		string(id), provider).Scan(&cus)
	if errors.Is(err, sql.ErrNoRows) {
		return "", jatigi.ErrNotFound
	}
	return cus, err
}

// SetBillingCustomer links a tenant to its customer at provider. An
// existing link is kept: the first customer created for a tenant wins, so
// two concurrent checkouts cannot leave two customers linked.
func (s *Store) SetBillingCustomer(ctx context.Context, provider string, id jatigi.ID, customerID string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO jatigi_billing_customers (tenant_id, provider, customer_id) VALUES ($1, $2, $3)
		 ON CONFLICT DO NOTHING`,
		string(id), provider, customerID)
	return err
}

// TenantByCustomer returns the tenant linked to a customer at provider, or
// jatigi.ErrNotFound.
func (s *Store) TenantByCustomer(ctx context.Context, provider, customerID string) (jatigi.ID, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT tenant_id::text FROM jatigi_billing_customers WHERE provider = $1 AND customer_id = $2`,
		provider, customerID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", jatigi.ErrNotFound
	}
	return jatigi.ID(id), err
}

// SaveSubscription inserts or replaces the local copy of a subscription.
func (s *Store) SaveSubscription(ctx context.Context, sub jatigi.Subscription) error {
	var periodEnd any
	if !sub.CurrentPeriodEnd.IsZero() {
		periodEnd = sub.CurrentPeriodEnd
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO jatigi_subscriptions
			(provider, id, tenant_id, customer_id, status, price_id, quantity, current_period_end, cancel_at_period_end, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		ON CONFLICT (provider, id) DO UPDATE SET
			tenant_id = EXCLUDED.tenant_id, customer_id = EXCLUDED.customer_id, status = EXCLUDED.status,
			price_id = EXCLUDED.price_id, quantity = EXCLUDED.quantity,
			current_period_end = EXCLUDED.current_period_end,
			cancel_at_period_end = EXCLUDED.cancel_at_period_end, updated_at = now()`,
		sub.Provider, sub.ID, string(sub.TenantID), sub.CustomerID, sub.Status, sub.PriceID,
		sub.Quantity, periodEnd, sub.CancelAtPeriodEnd)
	return err
}

// Subscriptions lists a tenant's subscriptions at provider, the one ending
// last first.
func (s *Store) Subscriptions(ctx context.Context, provider string, id jatigi.ID) ([]jatigi.Subscription, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, tenant_id::text, customer_id, status, price_id, quantity, current_period_end, cancel_at_period_end
		FROM jatigi_subscriptions WHERE provider = $1 AND tenant_id = $2
		ORDER BY current_period_end DESC NULLS LAST, id`, provider, string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []jatigi.Subscription
	for rows.Next() {
		sub := jatigi.Subscription{Provider: provider}
		var tid string
		var end sql.NullTime
		if err := rows.Scan(&sub.ID, &tid, &sub.CustomerID, &sub.Status, &sub.PriceID, &sub.Quantity, &end, &sub.CancelAtPeriodEnd); err != nil {
			return nil, err
		}
		sub.TenantID = jatigi.ID(tid)
		if end.Valid {
			sub.CurrentPeriodEnd = end.Time.UTC()
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// BillingEventProcessed reports whether a webhook event was already handled.
func (s *Store) BillingEventProcessed(ctx context.Context, provider, eventID string) (bool, error) {
	var done bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM jatigi_billing_events WHERE provider = $1 AND event_id = $2)`,
		provider, eventID).Scan(&done)
	return done, err
}

// MarkBillingEventProcessed records a handled webhook event.
func (s *Store) MarkBillingEventProcessed(ctx context.Context, provider, eventID, eventType string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO jatigi_billing_events (provider, event_id, type) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		provider, eventID, eventType)
	return err
}

// PruneBillingEvents deletes handled-event records older than age. Stripe
// stops redelivering an event after three days, so keeping a month is
// plenty.
func (s *Store) PruneBillingEvents(ctx context.Context, age time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM jatigi_billing_events WHERE processed_at < now() - $1 * interval '1 second'`,
		int64(age/time.Second))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
