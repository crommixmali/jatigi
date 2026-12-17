package jatigistripe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrInvalidSignature means a webhook request was not signed by Stripe
	// with one of the configured endpoint secrets, or is too old.
	ErrInvalidSignature = errors.New("stripe: invalid webhook signature")
	// ErrBadPayload means a correctly signed webhook body is not an event.
	ErrBadPayload = errors.New("stripe: webhook payload is not an event")
)

// DefaultTolerance is how old a signed webhook may be before it is refused,
// which limits replays of captured requests. Stripe's libraries use the same.
const DefaultTolerance = 5 * time.Minute

// VerifySignature checks the Stripe-Signature header of a webhook request.
//
// Stripe signs "<timestamp>.<raw body>" with HMAC-SHA256, keyed by the
// endpoint's signing secret (whsec_...), and sends the timestamp as t= and
// the hex signature as v1=. During a secret roll Stripe sends one v1 per
// active secret, and you can pass several secrets: any match is accepted.
// Other entries in the header (v0, debug metadata) are ignored.
func VerifySignature(payload []byte, header string, secrets []string, tolerance time.Duration, now time.Time) error {
	var ts string
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			if b, err := hex.DecodeString(v); err == nil {
				sigs = append(sigs, b)
			}
		}
	}
	if ts == "" || len(sigs) == 0 {
		return fmt.Errorf("%w: missing t or v1", ErrInvalidSignature)
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: bad timestamp", ErrInvalidSignature)
	}
	if tolerance > 0 && now.Sub(time.Unix(sec, 0)) > tolerance {
		return fmt.Errorf("%w: timestamp older than %s", ErrInvalidSignature, tolerance)
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts))
		mac.Write([]byte("."))
		mac.Write(payload)
		want := mac.Sum(nil)
		for _, sig := range sigs {
			if hmac.Equal(sig, want) {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: no matching signature", ErrInvalidSignature)
}

// Sign returns a Stripe-Signature header for payload, as Stripe would send
// it. Use it in tests of your webhook route.
func Sign(payload []byte, secret string, at time.Time) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(payload)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// event is what Jatigi reads from a webhook body, in either of Stripe's
// formats:
//
//	thin:     {"id":"evt_...","object":"v2.core.event","type":"v1.customer.subscription.updated",
//	           "related_object":{"id":"sub_...","type":"subscription",...}}
//	snapshot: {"id":"evt_...","object":"event","type":"customer.subscription.updated",
//	           "data":{"object":{"id":"sub_...",...}}}
//
// Either way, Jatigi fetches the object's current state from the API before
// acting, so stale snapshots and out-of-order delivery do no harm.
type event struct {
	ID       string // evt_...
	Type     string // without the thin "v1." prefix: "customer.subscription.updated"
	ObjectID string // the related object's ID
}

func parseEvent(payload []byte) (event, error) {
	var raw struct {
		ID            string `json:"id"`
		Type          string `json:"type"`
		RelatedObject *struct {
			ID string `json:"id"`
		} `json:"related_object"`
		Data *struct {
			Object struct {
				ID string `json:"id"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return event{}, fmt.Errorf("%w: %v", ErrBadPayload, err)
	}
	e := event{ID: raw.ID, Type: strings.TrimPrefix(raw.Type, "v1.")}
	switch {
	case raw.RelatedObject != nil:
		e.ObjectID = raw.RelatedObject.ID
	case raw.Data != nil:
		e.ObjectID = raw.Data.Object.ID
	}
	if e.ID == "" || e.Type == "" {
		return event{}, fmt.Errorf("%w: missing id or type", ErrBadPayload)
	}
	return e, nil
}
