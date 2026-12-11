package ports

import (
	"context"
	"errors"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
)

var (
	// ErrUserNotFound is the stable missing-user result.
	ErrUserNotFound = errors.New("user not found")
	// ErrUsernameTaken is the stable duplicate-username result.
	ErrUsernameTaken = errors.New("username taken")
)

// UserRecord is the persistence-neutral shape of one operator user.
type UserRecord struct {
	ID           domain.UserID
	Username     string
	PasswordHash string
	Role         domain.Role
	Disabled     bool
	CreatedAt    time.Time
}

// UserRepository defines the durable operator-user capability.
type UserRepository interface {
	CreateUser(context.Context, UserRecord) error
	GetUserByUsername(context.Context, string) (UserRecord, error)
	GetUserByID(context.Context, domain.UserID) (UserRecord, error)
	ListUsers(context.Context) ([]UserRecord, error)
	CountUsers(context.Context) (int, error)
	CountEnabledAdmins(context.Context) (int, error)
	SetUserRole(context.Context, domain.UserID, domain.Role) error
	SetUserDisabled(context.Context, domain.UserID, bool) error
	DeleteUser(context.Context, domain.UserID) error
}

// SessionRepository defines the durable opaque-session capability. Only the
// SHA-256 hash of a session token is ever persisted.
type SessionRepository interface {
	CreateSession(context.Context, string, domain.UserID, time.Time) error
	GetSessionUser(context.Context, string) (UserRecord, time.Time, error)
	DeleteSession(context.Context, string) error
}
