package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

const sessionLifetime = 12 * time.Hour

// User is the public-safe view of one operator user. It never carries the
// password hash.
type User struct {
	id        domain.UserID
	username  string
	role      domain.Role
	disabled  bool
	createdAt time.Time
}

// ID returns the stable user identity.
func (user User) ID() domain.UserID { return user.id }

// Username returns the normalized username.
func (user User) Username() string { return user.username }

// Role returns the assigned role.
func (user User) Role() domain.Role { return user.role }

// Disabled reports whether the user is disabled.
func (user User) Disabled() bool { return user.disabled }

// CreatedAt returns the creation instant in UTC.
func (user User) CreatedAt() time.Time { return user.createdAt }

func userFromRecord(record ports.UserRecord) User {
	return User{
		id:        record.ID,
		username:  record.Username,
		role:      record.Role,
		disabled:  record.Disabled,
		createdAt: record.CreatedAt.UTC(),
	}
}

// SessionIdentity is the authenticated operator resolved from a session.
type SessionIdentity struct {
	userID   domain.UserID
	username string
	role     domain.Role
}

// UserID returns the authenticated user identity.
func (identity SessionIdentity) UserID() domain.UserID { return identity.userID }

// Username returns the authenticated username.
func (identity SessionIdentity) Username() string { return identity.username }

// Role returns the authenticated role.
func (identity SessionIdentity) Role() domain.Role { return identity.role }

// LoginResult carries the freshly issued opaque session token (shown to the
// client exactly once) and the authenticated user view.
type LoginResult struct {
	Token string
	User  User
}

type clockFunc func() time.Time
type idFunc func() (domain.UserID, error)

func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newSessionToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(raw)
	return token, hashSessionToken(token), nil
}

func mapRepositoryError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, ports.ErrUserNotFound):
		return ErrUserNotFound
	case errors.Is(err, ports.ErrUsernameTaken):
		return ErrUsernameTaken
	default:
		return ErrPersistence
	}
}

// Login authenticates one operator by username and password, issuing a
// server-side session. All credential failures collapse to
// ErrInvalidCredentials; unknown and disabled users still pay a dummy
// password verification so timing does not enumerate accounts.
type Login struct {
	users    ports.UserRepository
	sessions ports.SessionRepository
	now      clockFunc
	// Bootstrap credentials (optional): when the user store is empty — the
	// canonical startup order applies migrations after the API first boots,
	// so startup bootstrap can miss — the first login attempt self-heals by
	// creating the configured admin before verifying credentials.
	bootstrapUsername string
	bootstrapPassword string
}

// NewLogin constructs the login use case.
func NewLogin(users ports.UserRepository, sessions ports.SessionRepository, now func() time.Time, bootstrapUsername, bootstrapPassword string) Login {
	return Login{users: users, sessions: sessions, now: now, bootstrapUsername: bootstrapUsername, bootstrapPassword: bootstrapPassword}
}

func (useCase Login) maybeBootstrap(ctx context.Context) {
	if useCase.bootstrapUsername == "" || useCase.bootstrapPassword == "" {
		return
	}
	normalized, err := domain.Username(useCase.bootstrapUsername)
	if err != nil {
		return
	}
	count, err := useCase.users.CountUsers(ctx)
	if err != nil || count > 0 {
		return
	}
	hash, err := domain.HashPassword(useCase.bootstrapPassword)
	if err != nil {
		return
	}
	id, err := newRandomUserID()
	if err != nil {
		return
	}
	_ = useCase.users.CreateUser(ctx, ports.UserRecord{
		ID:           id,
		Username:     normalized,
		PasswordHash: hash,
		Role:         domain.RoleAdmin,
		CreatedAt:    useCase.now(),
	})
}

func newRandomUserID() (domain.UserID, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	raw[6] = raw[6]&0x0f | 0x70
	raw[8] = raw[8]&0x3f | 0x80
	return domain.ParseUserID(fmt.Sprintf(
		"%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]))
}

// Execute verifies credentials and creates a session.
func (useCase Login) Execute(ctx context.Context, username, password string) (LoginResult, error) {
	normalized, err := domain.Username(username)
	if err != nil {
		domain.VerifyPassword(password, domain.DummyPasswordHash)
		return LoginResult{}, ErrInvalidCredentials
	}
	record, err := useCase.users.GetUserByUsername(ctx, normalized)
	if err != nil {
		if errors.Is(err, ports.ErrUserNotFound) {
			useCase.maybeBootstrap(ctx)
			record, err = useCase.users.GetUserByUsername(ctx, normalized)
			if errors.Is(err, ports.ErrUserNotFound) {
				domain.VerifyPassword(password, domain.DummyPasswordHash)
				return LoginResult{}, ErrInvalidCredentials
			}
			if err != nil {
				return LoginResult{}, mapRepositoryError(err)
			}
		} else {
			return LoginResult{}, mapRepositoryError(err)
		}
	}
	if record.Disabled {
		domain.VerifyPassword(password, record.PasswordHash)
		return LoginResult{}, ErrInvalidCredentials
	}
	if !domain.VerifyPassword(password, record.PasswordHash) {
		return LoginResult{}, ErrInvalidCredentials
	}
	token, tokenHash, err := newSessionToken()
	if err != nil {
		return LoginResult{}, ErrPersistence
	}
	expiresAt := useCase.now().Add(sessionLifetime)
	if err := useCase.sessions.CreateSession(ctx, tokenHash, record.ID, expiresAt); err != nil {
		return LoginResult{}, mapRepositoryError(err)
	}
	return LoginResult{Token: token, User: userFromRecord(record)}, nil
}

// Logout terminates one session by presented token. Unknown tokens are a
// successful no-op so logout is idempotent.
type Logout struct {
	sessions ports.SessionRepository
}

// NewLogout constructs the logout use case.
func NewLogout(sessions ports.SessionRepository) Logout {
	return Logout{sessions: sessions}
}

// Execute deletes the session backing the presented token, if any.
func (useCase Logout) Execute(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if err := useCase.sessions.DeleteSession(ctx, hashSessionToken(token)); err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

// ValidateSession resolves one presented session token to its identity.
// Expired, revoked, unknown, and disabled-user sessions all collapse to
// ErrInvalidCredentials.
type ValidateSession struct {
	sessions ports.SessionRepository
	now      clockFunc
}

// NewValidateSession constructs the session validation use case.
func NewValidateSession(sessions ports.SessionRepository, now func() time.Time) ValidateSession {
	return ValidateSession{sessions: sessions, now: now}
}

// Execute resolves the token to an authenticated identity.
func (useCase ValidateSession) Execute(ctx context.Context, token string) (SessionIdentity, error) {
	if token == "" {
		return SessionIdentity{}, ErrInvalidCredentials
	}
	record, expiresAt, err := useCase.sessions.GetSessionUser(ctx, hashSessionToken(token))
	if err != nil {
		if errors.Is(err, ports.ErrUserNotFound) {
			return SessionIdentity{}, ErrInvalidCredentials
		}
		return SessionIdentity{}, mapRepositoryError(err)
	}
	if record.Disabled || !expiresAt.After(useCase.now()) {
		return SessionIdentity{}, ErrInvalidCredentials
	}
	return SessionIdentity{userID: record.ID, username: record.Username, role: record.Role}, nil
}

// BootstrapAdmin creates the first admin from startup configuration when no
// users exist yet. It reports whether a user was created.
type BootstrapAdmin struct {
	users ports.UserRepository
	now   clockFunc
	newID idFunc
}

// NewBootstrapAdmin constructs the bootstrap use case.
func NewBootstrapAdmin(users ports.UserRepository, now func() time.Time, newID func() (domain.UserID, error)) BootstrapAdmin {
	return BootstrapAdmin{users: users, now: now, newID: newID}
}

// Execute creates the bootstrap admin iff the user store is empty.
func (useCase BootstrapAdmin) Execute(ctx context.Context, username, password string) (bool, error) {
	count, err := useCase.users.CountUsers(ctx)
	if err != nil {
		return false, mapRepositoryError(err)
	}
	if count > 0 {
		return false, nil
	}
	normalized, err := domain.Username(username)
	if err != nil {
		return false, ErrInvalidUserInput
	}
	hash, err := domain.HashPassword(password)
	if err != nil {
		return false, ErrInvalidUserInput
	}
	id, err := useCase.newID()
	if err != nil {
		return false, ErrPersistence
	}
	err = useCase.users.CreateUser(ctx, ports.UserRecord{
		ID:           id,
		Username:     normalized,
		PasswordHash: hash,
		Role:         domain.RoleAdmin,
		CreatedAt:    useCase.now(),
	})
	if err != nil {
		return false, mapRepositoryError(err)
	}
	return true, nil
}

// CreateUser adds one operator user. Authorization (admin actor) is enforced
// by the adapter; this use case owns input validation and uniqueness.
type CreateUser struct {
	users ports.UserRepository
	now   clockFunc
	newID idFunc
}

// NewCreateUser constructs the create-user use case.
func NewCreateUser(users ports.UserRepository, now func() time.Time, newID func() (domain.UserID, error)) CreateUser {
	return CreateUser{users: users, now: now, newID: newID}
}

// Execute creates a user with the requested role.
func (useCase CreateUser) Execute(ctx context.Context, username, password string, role domain.Role) (User, error) {
	normalized, err := domain.Username(username)
	if err != nil || !role.Valid() {
		return User{}, ErrInvalidUserInput
	}
	hash, err := domain.HashPassword(password)
	if err != nil {
		return User{}, ErrInvalidUserInput
	}
	id, err := useCase.newID()
	if err != nil {
		return User{}, ErrPersistence
	}
	record := ports.UserRecord{
		ID:           id,
		Username:     normalized,
		PasswordHash: hash,
		Role:         role,
		CreatedAt:    useCase.now(),
	}
	if err := useCase.users.CreateUser(ctx, record); err != nil {
		return User{}, mapRepositoryError(err)
	}
	return userFromRecord(record), nil
}

// ListUsers returns every operator user, sanitized through the public view.
type ListUsers struct {
	users ports.UserRepository
}

// NewListUsers constructs the list-users use case.
func NewListUsers(users ports.UserRepository) ListUsers {
	return ListUsers{users: users}
}

// Execute lists all users in repository order.
func (useCase ListUsers) Execute(ctx context.Context) ([]User, error) {
	records, err := useCase.users.ListUsers(ctx)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	users := make([]User, 0, len(records))
	for _, record := range records {
		users = append(users, userFromRecord(record))
	}
	return users, nil
}

// SetUserRole changes one user's role, protecting the last enabled admin.
type SetUserRole struct {
	users ports.UserRepository
}

// NewSetUserRole constructs the set-role use case.
func NewSetUserRole(users ports.UserRepository) SetUserRole {
	return SetUserRole{users: users}
}

// Execute assigns the role after the last-admin guard.
func (useCase SetUserRole) Execute(ctx context.Context, target domain.UserID, role domain.Role) error {
	if !role.Valid() {
		return ErrInvalidUserInput
	}
	record, err := useCase.users.GetUserByID(ctx, target)
	if err != nil {
		return mapRepositoryError(err)
	}
	if record.Role == domain.RoleAdmin && role != domain.RoleAdmin && !record.Disabled {
		admins, err := useCase.users.CountEnabledAdmins(ctx)
		if err != nil {
			return mapRepositoryError(err)
		}
		if admins <= 1 {
			return ErrLastAdmin
		}
	}
	if err := useCase.users.SetUserRole(ctx, target, role); err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

// SetUserDisabled enables or disables one user, protecting the last admin.
type SetUserDisabled struct {
	users ports.UserRepository
}

// NewSetUserDisabled constructs the set-disabled use case.
func NewSetUserDisabled(users ports.UserRepository) SetUserDisabled {
	return SetUserDisabled{users: users}
}

// Execute applies the disabled flag after the last-admin guard.
func (useCase SetUserDisabled) Execute(ctx context.Context, target domain.UserID, disabled bool) error {
	record, err := useCase.users.GetUserByID(ctx, target)
	if err != nil {
		return mapRepositoryError(err)
	}
	if disabled && record.Role == domain.RoleAdmin && !record.Disabled {
		admins, err := useCase.users.CountEnabledAdmins(ctx)
		if err != nil {
			return mapRepositoryError(err)
		}
		if admins <= 1 {
			return ErrLastAdmin
		}
	}
	if err := useCase.users.SetUserDisabled(ctx, target, disabled); err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

// DeleteUser removes one user (and, via cascade, their sessions). Self
// deletion and last-admin deletion are rejected.
type DeleteUser struct {
	users ports.UserRepository
}

// NewDeleteUser constructs the delete-user use case.
func NewDeleteUser(users ports.UserRepository) DeleteUser {
	return DeleteUser{users: users}
}

// Execute deletes the target after self/last-admin guards.
func (useCase DeleteUser) Execute(ctx context.Context, actor, target domain.UserID) error {
	if actor != "" && actor == target {
		return ErrInvalidUserInput
	}
	record, err := useCase.users.GetUserByID(ctx, target)
	if err != nil {
		return mapRepositoryError(err)
	}
	if record.Role == domain.RoleAdmin && !record.Disabled {
		admins, err := useCase.users.CountEnabledAdmins(ctx)
		if err != nil {
			return mapRepositoryError(err)
		}
		if admins <= 1 {
			return ErrLastAdmin
		}
	}
	if err := useCase.users.DeleteUser(ctx, target); err != nil {
		return mapRepositoryError(err)
	}
	return nil
}
