package jatigistripe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"testing"
	"time"
)

// Independent reference computation of Stripe's scheme, written out step by
// step rather than reusing Sign.
func referenceSig(secret, ts string, payload []byte) string {
	signed := ts + "." + string(payload)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(signed))
	return hex.EncodeToString(m.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	payload := []byte(`{"id":"evt_1","type":"customer.subscription.updated"}`)
	at := time.Unix(1797600000, 0)
	ts := strconv.FormatInt(at.Unix(), 10)
	good := referenceSig("whsec_a", ts, payload)

	ok := []struct {
		name, header string
		secrets      []string
	}{
		{"plain", "t=" + ts + ",v1=" + good, []string{"whsec_a"}},
		{"extra entries in any order", "v0=abc,secret=whsec_****a,v1=" + good + ",t=" + ts + ",payload=1f2e", []string{"whsec_a"}},
		{"secret roll: second v1 matches", "t=" + ts + ",v1=" + referenceSig("whsec_old", ts, payload) + ",v1=" + good, []string{"whsec_a"}},
		{"secret roll: second secret matches", "t=" + ts + ",v1=" + good, []string{"whsec_new", "whsec_a"}},
		{"spaces", "t=" + ts + ", v1=" + good, []string{"whsec_a"}},
	}
	for _, c := range ok {
		if err := VerifySignature(payload, c.header, c.secrets, DefaultTolerance, at.Add(time.Minute)); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if Sign(payload, "whsec_a", at) != "t="+ts+",v1="+good {
		t.Error("Sign disagrees with the reference computation")
	}

	bad := []struct {
		name, header string
		now          time.Time
	}{
		{"empty", "", at},
		{"no v1", "t=" + ts, at},
		{"no t", "v1=" + good, at},
		{"bad timestamp", "t=abc,v1=" + good, at},
		{"not hex", "t=" + ts + ",v1=zz", at},
		{"wrong secret", "t=" + ts + ",v1=" + referenceSig("whsec_b", ts, payload), at},
		{"timestamp swapped", "t=" + strconv.FormatInt(at.Unix()+1, 10) + ",v1=" + good, at},
		{"too old", "t=" + ts + ",v1=" + good, at.Add(DefaultTolerance + time.Second)},
	}
	for _, c := range bad {
		if err := VerifySignature(payload, c.header, []string{"whsec_a"}, DefaultTolerance, c.now); !errors.Is(err, ErrInvalidSignature) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	// Tolerance 0 disables the age check.
	if err := VerifySignature(payload, "t="+ts+",v1="+good, []string{"whsec_a"}, 0, at.Add(24*time.Hour)); err != nil {
		t.Errorf("tolerance 0: %v", err)
	}
}

func TestParseEvent(t *testing.T) {
	cases := []struct {
		name, body    string
		typ, objectID string
	}{
		{"thin", `{"id":"evt_1","object":"v2.core.event","type":"v1.customer.subscription.updated","related_object":{"id":"sub_1","type":"subscription","url":"/v1/subscriptions/sub_1"}}`,
			"customer.subscription.updated", "sub_1"},
		{"snapshot", `{"id":"evt_2","object":"event","type":"checkout.session.completed","data":{"object":{"id":"cs_1","object":"checkout.session"}}}`,
			"checkout.session.completed", "cs_1"},
	}
	for _, c := range cases {
		e, err := parseEvent([]byte(c.body))
		if err != nil || e.Type != c.typ || e.ObjectID != c.objectID {
			t.Errorf("%s: %+v, %v", c.name, e, err)
		}
	}
	for _, body := range []string{"", "[]", `{"id":"evt_1"}`, `{"type":"x"}`} {
		if _, err := parseEvent([]byte(body)); !errors.Is(err, ErrBadPayload) {
			t.Errorf("parseEvent(%q) err = %v", body, err)
		}
	}
}
