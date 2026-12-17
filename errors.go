package jatigi

import "errors"

var (
	// ErrNoTenant means the request carries no tenant identifier.
	// Resolvers return it when they find nothing to resolve.
	ErrNoTenant = errors.New("jatigi: no tenant in request")

	// ErrNotFound means a tenant identifier was found but matches no tenant.
	ErrNotFound = errors.New("jatigi: tenant not found")

	// ErrSuspended means the tenant exists but is not active.
	ErrSuspended = errors.New("jatigi: tenant suspended")

	// ErrInvalidID means a string is not a valid tenant ID.
	ErrInvalidID = errors.New("jatigi: invalid id")
)
