package jatigistripe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIVersion is the Stripe API version every request is pinned to.
const APIVersion = "2026-11-18.endive"

// DefaultBaseURL is Stripe's API host.
const DefaultBaseURL = "https://api.stripe.com"

// Client calls the few Stripe API endpoints Jatigi needs. It uses only the
// standard library.
type Client struct {
	Key        string       // secret or restricted key: sk_... or rk_...
	BaseURL    string       // DefaultBaseURL if empty; tests point it at a fake server
	HTTPClient *http.Client // a 30-second client if nil
}

// NewClient returns a Client for key.
func NewClient(key string) *Client { return &Client{Key: key} }

// Error is an error response from Stripe.
type Error struct {
	StatusCode int
	Type       string `json:"type"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	Param      string `json:"param"`
	RequestID  string `json:"-"`
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("stripe: %d %s", e.StatusCode, e.Type)
	if e.Code != "" {
		msg += " (" + e.Code + ")"
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.RequestID != "" {
		msg += " [request " + e.RequestID + "]"
	}
	return msg
}

// IsNotFound reports whether err is Stripe's 404 for a missing object.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.StatusCode == http.StatusNotFound
}

// --- Stripe objects, only the fields Jatigi reads ---

type subscription struct {
	ID                string            `json:"id"`
	Customer          string            `json:"customer"`
	Status            string            `json:"status"`
	CancelAtPeriodEnd bool              `json:"cancel_at_period_end"`
	Metadata          map[string]string `json:"metadata"`
	Items             struct {
		Data []subscriptionItem `json:"data"`
	} `json:"items"`
}

type subscriptionItem struct {
	Price struct {
		ID string `json:"id"`
	} `json:"price"`
	Quantity         int64 `json:"quantity"`
	CurrentPeriodEnd int64 `json:"current_period_end"`
}

type checkoutSession struct {
	ID                string `json:"id"`
	Mode              string `json:"mode"`
	Customer          string `json:"customer"`
	Subscription      string `json:"subscription"`
	ClientReferenceID string `json:"client_reference_id"`
	URL               string `json:"url"`
}

type portalSession struct {
	URL string `json:"url"`
}

type customer struct {
	ID string `json:"id"`
}

// --- endpoints ---

func (c *Client) createCustomer(ctx context.Context, form url.Values, idempotencyKey string) (*customer, error) {
	var out customer
	return &out, c.do(ctx, http.MethodPost, "/v1/customers", form, idempotencyKey, &out)
}

func (c *Client) createCheckoutSession(ctx context.Context, form url.Values) (*checkoutSession, error) {
	var out checkoutSession
	return &out, c.do(ctx, http.MethodPost, "/v1/checkout/sessions", form, "", &out)
}

func (c *Client) createPortalSession(ctx context.Context, form url.Values) (*portalSession, error) {
	var out portalSession
	return &out, c.do(ctx, http.MethodPost, "/v1/billing_portal/sessions", form, "", &out)
}

func (c *Client) getSubscription(ctx context.Context, id string) (*subscription, error) {
	var out subscription
	return &out, c.do(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(id), nil, "", &out)
}

func (c *Client) getCheckoutSession(ctx context.Context, id string) (*checkoutSession, error) {
	var out checkoutSession
	return &out, c.do(ctx, http.MethodGet, "/v1/checkout/sessions/"+url.PathEscape(id), nil, "", &out)
}

// do sends one request. Every POST carries an idempotency key (a random one
// if none is given), so POSTs, like GETs, are safe to retry: on network
// errors, 409, 429 and 5xx, do retries twice with backoff.
func (c *Client) do(ctx context.Context, method, path string, form url.Values, idempotencyKey string, out any) error {
	if c.Key == "" {
		return errors.New("stripe: no API key")
	}
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	if method == http.MethodPost && idempotencyKey == "" {
		idempotencyKey = "jatigi-" + randomHex(16)
	}
	body := ""
	if form != nil {
		body = form.Encode()
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * 500 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Key)
		req.Header.Set("Stripe-Version", APIVersion)
		req.Header.Set("User-Agent", "jatigi-stripe/0")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Idempotency-Key", idempotencyKey)
		}
		resp, err := hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = fmt.Errorf("stripe: %s %s: %w", method, path, err)
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("stripe: reading response: %w", err)
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("stripe: decoding %s response: %w", path, err)
			}
			return nil
		}
		apiErr := &Error{StatusCode: resp.StatusCode, RequestID: resp.Header.Get("Request-Id")}
		var wrapper struct {
			Error *Error `json:"error"`
		}
		wrapper.Error = apiErr
		if json.Unmarshal(data, &wrapper) != nil || apiErr.Type == "" {
			apiErr.Type = "api_error"
			apiErr.Message = strings.TrimSpace(string(bytes.TrimSpace(data)))
		}
		lastErr = apiErr
		if !retryable(resp.StatusCode) {
			return apiErr
		}
	}
	return lastErr
}

func retryable(status int) bool {
	return status == http.StatusConflict || status == http.StatusTooManyRequests || status >= 500
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("jatigi: reading random bytes: %v", err))
	}
	return hex.EncodeToString(b)
}
