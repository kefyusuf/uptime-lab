package domain

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// Identity is the authenticated operator resolved by the platform
// authenticator and carried in the request context for role enforcement.
type Identity struct {
	UserID   string
	Username string
	Role     Role
}

type identityContextKey struct{}

// WithIdentity stores the authenticated identity in the request context.
func WithIdentity(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, identityContextKey{}, identity)
}

// IdentityFromContext returns the authenticated identity, if any.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(identityContextKey{}).(Identity)
	return identity, ok && identity.UserID != ""
}

// SessionCookieName is the browser session cookie issued at login.
const SessionCookieName = "uptime_lab_session"

// Role is the closed operator authorization vocabulary. Roles are ordered:
// viewer < operator < admin.
type Role string

const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

// Valid reports whether the role is in the closed vocabulary.
func (role Role) Valid() bool {
	switch role {
	case RoleViewer, RoleOperator, RoleAdmin:
		return true
	}
	return false
}

// Rank orders roles for hierarchy comparisons.
func (role Role) Rank() int {
	switch role {
	case RoleViewer:
		return 1
	case RoleOperator:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// AtLeast reports whether role ranks at or above minimum.
func (role Role) AtLeast(minimum Role) bool {
	return role.Valid() && minimum.Valid() && role.Rank() >= minimum.Rank()
}

var (
	ErrInvalidUsername = errors.New("invalid username")
	ErrInvalidUserID   = errors.New("invalid user id")
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)

// Username normalizes and validates an operator username: trimmed,
// lowercased, 3–64 chars from [a-z0-9._-], starting alphanumeric.
func Username(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if !usernamePattern.MatchString(normalized) {
		return "", ErrInvalidUsername
	}
	return normalized, nil
}

// UserID is the stable identity of one operator user (canonical UUID text).
type UserID string

const zeroUUID = "00000000-0000-0000-0000-000000000000"

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ParseUserID validates canonical nonzero UUID text.
func ParseUserID(value string) (UserID, error) {
	normalized := strings.ToLower(value)
	if normalized == zeroUUID || !uuidPattern.MatchString(normalized) {
		return "", ErrInvalidUserID
	}
	return UserID(normalized), nil
}

// String returns the canonical UUID text.
func (id UserID) String() string {
	return string(id)
}
