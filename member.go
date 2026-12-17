package jatigi

import (
	"fmt"
	"strings"
)

// Role is a user's role inside one tenant. Roles are ordered:
// RoleMember < RoleAdmin < RoleOwner. Jatigi deliberately keeps to these
// three; fine-grained permissions belong to the application.
type Role int

const (
	RoleMember Role = iota + 1
	RoleAdmin
	RoleOwner
)

// ParseRole parses "member", "admin" or "owner" (case-insensitive).
func ParseRole(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "member":
		return RoleMember, nil
	case "admin":
		return RoleAdmin, nil
	case "owner":
		return RoleOwner, nil
	}
	return 0, fmt.Errorf("jatigi: unknown role %q", s)
}

// String returns the role's name.
func (r Role) String() string {
	switch r {
	case RoleMember:
		return "member"
	case RoleAdmin:
		return "admin"
	case RoleOwner:
		return "owner"
	}
	return fmt.Sprintf("Role(%d)", int(r))
}

// AtLeast reports whether r grants at least the rights of min.
func (r Role) AtLeast(min Role) bool { return r >= min && r <= RoleOwner }

// Member links a user to a tenant with a role. UserID is the application's
// own user identifier; Jatigi does not manage users or authentication.
type Member struct {
	TenantID ID
	UserID   string
	Role     Role
}

// Can reports whether the member belongs to tenant t with at least role min.
func (m Member) Can(t *Tenant, min Role) bool {
	return t != nil && m.TenantID == t.ID && m.Role.AtLeast(min)
}
