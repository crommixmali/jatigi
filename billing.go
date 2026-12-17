package jatigi

import "time"

// Subscription is a tenant's subscription with a billing provider, mirrored
// locally so access decisions never wait on the provider. The provider is
// the source of truth for money; Jatigi only reads these fields.
type Subscription struct {
	Provider          string // "stripe"
	ID                string // provider's ID, e.g. "sub_..."
	TenantID          ID
	CustomerID        string // provider's customer ID
	Status            string // provider's status, e.g. "active", "past_due", "canceled"
	PriceID           string // the subscribed price; the billing layer maps it to a plan
	Quantity          int64  // seats or units on the price
	CurrentPeriodEnd  time.Time
	CancelAtPeriodEnd bool
}

// Entitled reports whether the subscription currently grants its plan:
// while active or trialing, and while past_due, so a failed card retry does
// not lock a customer out before the provider gives up.
func (s Subscription) Entitled() bool {
	switch s.Status {
	case "active", "trialing", "past_due":
		return true
	}
	return false
}
