package jatigi

import (
	"errors"
	"net"
	"net/http"
	"strings"
)

// A Resolver extracts a tenant key (a slug, ID or custom domain) from a
// request. It returns ErrNoTenant when the request carries no key it
// recognizes. A Resolver only identifies the tenant; it never authorizes.
type Resolver interface {
	Resolve(r *http.Request) (key string, err error)
}

// ResolverFunc adapts a function to the Resolver interface.
type ResolverFunc func(r *http.Request) (string, error)

// Resolve calls f(r).
func (f ResolverFunc) Resolve(r *http.Request) (string, error) { return f(r) }

// Header resolves the tenant from a request header, such as "X-Tenant".
//
// Clients control headers, so use this for API or service traffic where the
// caller is authenticated separately, and always check membership.
func Header(name string) Resolver {
	return ResolverFunc(func(r *http.Request) (string, error) {
		v := strings.TrimSpace(r.Header.Get(name))
		if v == "" {
			return "", ErrNoTenant
		}
		return v, nil
	})
}

// Subdomain resolves the tenant from the label directly left of base:
// with base "app.example.com", "acme.app.example.com" resolves to "acme".
// The bare base, deeper names ("a.b.app.example.com") and reserved labels
// (for example "www", "api") return ErrNoTenant. Matching ignores case and
// any port.
func Subdomain(base string, reserved ...string) Resolver {
	suffix := "." + strings.ToLower(strings.Trim(base, "."))
	skip := make(map[string]bool, len(reserved))
	for _, r := range reserved {
		skip[strings.ToLower(r)] = true
	}
	return ResolverFunc(func(r *http.Request) (string, error) {
		host := strings.ToLower(hostOnly(r.Host))
		label, ok := strings.CutSuffix(host, suffix)
		if !ok || label == "" || strings.Contains(label, ".") || skip[label] {
			return "", ErrNoTenant
		}
		return label, nil
	})
}

// Domain resolves the tenant from the full host name, for tenants that bring
// their own domain ("app.acme.com"). The store must index tenants by domain.
// Hosts listed in own (your application's domains) return ErrNoTenant.
func Domain(own ...string) Resolver {
	skip := make(map[string]bool, len(own))
	for _, d := range own {
		skip[strings.ToLower(strings.Trim(d, "."))] = true
	}
	return ResolverFunc(func(r *http.Request) (string, error) {
		host := strings.ToLower(strings.TrimSuffix(hostOnly(r.Host), "."))
		if host == "" || skip[host] {
			return "", ErrNoTenant
		}
		return host, nil
	})
}

// Chain tries resolvers in order and returns the first key found. A resolver
// error other than ErrNoTenant stops the chain and is returned.
func Chain(resolvers ...Resolver) Resolver {
	return ResolverFunc(func(r *http.Request) (string, error) {
		for _, res := range resolvers {
			key, err := res.Resolve(r)
			if err == nil {
				return key, nil
			}
			if !errors.Is(err, ErrNoTenant) {
				return "", err
			}
		}
		return "", ErrNoTenant
	})
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}
