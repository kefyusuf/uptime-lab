package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

var testNow = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

type fakeUsers struct {
	byName map[string]ports.UserRecord
	byID   map[domain.UserID]ports.UserRecord
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{byName: map[string]ports.UserRecord{}, byID: map[domain.UserID]ports.UserRecord{}}
}

func (fake *fakeUsers) add(record ports.UserRecord) {
	fake.byName[record.Username] = record
	fake.byID[record.ID] = record
}

func (fake *fakeUsers) CreateUser(_ context.Context, record ports.UserRecord) error {
	if _, exists := fake.byName[record.Username]; exists {
		return ports.ErrUsernameTaken
	}
	fake.add(record)
	return nil
}

func (fake *fakeUsers) GetUserByUsername(_ context.Context, username string) (ports.UserRecord, error) {
	record, ok := fake.byName[username]
	if !ok {
		return ports.UserRecord{}, ports.ErrUserNotFound
	}
	return record, nil
}

func (fake *fakeUsers) GetUserByID(_ context.Context, id domain.UserID) (ports.UserRecord, error) {
	record, ok := fake.byID[id]
	if !ok {
		return ports.UserRecord{}, ports.ErrUserNotFound
	}
	return record, nil
}

func (fake *fakeUsers) ListUsers(context.Context) ([]ports.UserRecord, error) {
	users := make([]ports.UserRecord, 0, len(fake.byID))
	for _, record := range fake.byID {
		users = append(users, record)
	}
	return users, nil
}

func (fake *fakeUsers) CountUsers(context.Context) (int, error) { return len(fake.byID), nil }

func (fake *fakeUsers) CountEnabledAdmins(context.Context) (int, error) {
	count := 0
	for _, record := range fake.byID {
		if record.Role == domain.RoleAdmin && !record.Disabled {
			count++
		}
	}
	return count, nil
}

func (fake *fakeUsers) SetUserRole(_ context.Context, id domain.UserID, role domain.Role) error {
	record, ok := fake.byID[id]
	if !ok {
		return ports.ErrUserNotFound
	}
	record.Role = role
	fake.add(record)
	return nil
}

func (fake *fakeUsers) SetUserDisabled(_ context.Context, id domain.UserID, disabled bool) error {
	record, ok := fake.byID[id]
	if !ok {
		return ports.ErrUserNotFound
	}
	record.Disabled = disabled
	fake.add(record)
	return nil
}

func (fake *fakeUsers) DeleteUser(_ context.Context, id domain.UserID) error {
	record, ok := fake.byID[id]
	if !ok {
		return ports.ErrUserNotFound
	}
	delete(fake.byID, id)
	delete(fake.byName, record.Username)
	return nil
}

type fakeSessions struct {
	byHash map[string]struct {
		userID    domain.UserID
		expiresAt time.Time
	}
	users *fakeUsers
}

func (fake *fakeSessions) CreateSession(_ context.Context, tokenHash string, userID domain.UserID, expiresAt time.Time) error {
	fake.byHash[tokenHash] = struct {
		userID    domain.UserID
		expiresAt time.Time
	}{userID, expiresAt}
	return nil
}

func (fake *fakeSessions) GetSessionUser(_ context.Context, tokenHash string) (ports.UserRecord, time.Time, error) {
	session, ok := fake.byHash[tokenHash]
	if !ok {
		return ports.UserRecord{}, time.Time{}, ports.ErrUserNotFound
	}
	record, err := fake.users.GetUserByID(context.Background(), session.userID)
	return record, session.expiresAt, err
}

func (fake *fakeSessions) DeleteSession(_ context.Context, tokenHash string) error {
	delete(fake.byHash, tokenHash)
	return nil
}

func mustUserID(t *testing.T, raw string) domain.UserID {
	t.Helper()
	id, err := domain.ParseUserID(raw)
	if err != nil {
		t.Fatalf("ParseUserID(%q) error = %v", raw, err)
	}
	return id
}

func seedUser(t *testing.T, users *fakeUsers, id, username, password string, role domain.Role) ports.UserRecord {
	t.Helper()
	hash, err := domain.HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	record := ports.UserRecord{
		ID:           mustUserID(t, id),
		Username:     username,
		PasswordHash: hash,
		Role:         role,
		CreatedAt:    testNow,
	}
	users.add(record)
	return record
}

func fixedClock() func() time.Time { return func() time.Time { return testNow } }

func TestLoginSuccessIssuesSession(t *testing.T) {
	users := newFakeUsers()
	sessions := &fakeSessions{byHash: map[string]struct {
		userID    domain.UserID
		expiresAt time.Time
	}{}, users: users}
	seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", "operator1", "correct-horse-battery", domain.RoleOperator)

	result, err := NewLogin(users, sessions, fixedClock(), "", "").Execute(context.Background(), "Operator1", "correct-horse-battery")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if result.Token == "" || len(result.Token) != 64 {
		t.Fatalf("token = %q, want 64 hex chars", result.Token)
	}
	if result.User.Username() != "operator1" || result.User.Role() != domain.RoleOperator {
		t.Fatalf("user = %+v", result.User)
	}
	if len(sessions.byHash) != 1 {
		t.Fatalf("stored sessions = %d, want 1 hashed session", len(sessions.byHash))
	}
	for hash := range sessions.byHash {
		if hash == result.Token {
			t.Fatal("raw session token must never be stored")
		}
	}

	identity, err := NewValidateSession(sessions, fixedClock()).Execute(context.Background(), result.Token)
	if err != nil {
		t.Fatalf("ValidateSession() error = %v", err)
	}
	if identity.Username() != "operator1" || identity.Role() != domain.RoleOperator {
		t.Fatalf("identity = %+v", identity)
	}
}

func TestLoginFailuresAreGeneric(t *testing.T) {
	users := newFakeUsers()
	sessions := &fakeSessions{byHash: map[string]struct {
		userID    domain.UserID
		expiresAt time.Time
	}{}, users: users}
	seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", "operator1", "correct-horse-battery", domain.RoleOperator)
	disabled := seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3", "disabled1", "correct-horse-battery", domain.RoleViewer)
	disabled.Disabled = true
	users.add(disabled)

	login := NewLogin(users, sessions, fixedClock(), "", "")
	for _, tc := range []struct{ username, password string }{
		{username: "operator1", password: "wrong-password"},
		{username: "unknown-user", password: "correct-horse-battery"},
		{username: "disabled1", password: "correct-horse-battery"},
		{username: "not a user!", password: "correct-horse-battery"},
	} {
		if _, err := login.Execute(context.Background(), tc.username, tc.password); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("Login(%q) error = %v, want ErrInvalidCredentials", tc.username, err)
		}
	}
	if len(sessions.byHash) != 0 {
		t.Fatalf("failed logins created %d sessions, want 0", len(sessions.byHash))
	}
}

func TestLoginSelfHealsBootstrapAdminWhenStoreEmpty(t *testing.T) {
	users := newFakeUsers()
	sessions := &fakeSessions{byHash: map[string]struct {
		userID    domain.UserID
		expiresAt time.Time
	}{}, users: users}

	// Wrong bootstrap password still fails generically and creates nothing
	// usable for other credentials.
	login := NewLogin(users, sessions, fixedClock(), "rootadmin", "bootstrap-password-1")
	if _, err := login.Execute(context.Background(), "rootadmin", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong bootstrap login error = %v, want ErrInvalidCredentials", err)
	}

	result, err := login.Execute(context.Background(), "rootadmin", "bootstrap-password-1")
	if err != nil {
		t.Fatalf("bootstrap login error = %v", err)
	}
	if result.User.Role() != domain.RoleAdmin || result.User.Username() != "rootadmin" {
		t.Fatalf("bootstrap login user = %+v, want admin rootadmin", result.User)
	}
	record, err := users.GetUserByUsername(context.Background(), "rootadmin")
	if err != nil || record.PasswordHash == "bootstrap-password-1" {
		t.Fatalf("bootstrap record = %+v, %v; password must be hashed", record, err)
	}

	// Once users exist, bootstrap credentials no longer create accounts.
	other := NewLogin(users, sessions, fixedClock(), "secondadmin", "bootstrap-password-2")
	if _, err := other.Execute(context.Background(), "secondadmin", "bootstrap-password-2"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("post-bootstrap login error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := users.GetUserByUsername(context.Background(), "secondadmin"); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("secondadmin lookup error = %v, want not found", err)
	}
}

func TestValidateSessionRejectsExpiredAndRevoked(t *testing.T) {
	users := newFakeUsers()
	sessions := &fakeSessions{byHash: map[string]struct {
		userID    domain.UserID
		expiresAt time.Time
	}{}, users: users}
	seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", "operator1", "correct-horse-battery", domain.RoleOperator)
	login := NewLogin(users, sessions, fixedClock(), "", "")
	result, err := login.Execute(context.Background(), "operator1", "correct-horse-battery")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	later := func() time.Time { return testNow.Add(13 * time.Hour) }
	if _, err := NewValidateSession(sessions, later).Execute(context.Background(), result.Token); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expired session error = %v, want ErrInvalidCredentials", err)
	}

	if err := NewLogout(sessions).Execute(context.Background(), result.Token); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if _, err := NewValidateSession(sessions, fixedClock()).Execute(context.Background(), result.Token); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("revoked session error = %v, want ErrInvalidCredentials", err)
	}
	if err := NewLogout(sessions).Execute(context.Background(), ""); err != nil {
		t.Fatalf("Logout(empty) error = %v, want nil", err)
	}
}

func TestBootstrapAdminOnlyWhenEmpty(t *testing.T) {
	users := newFakeUsers()
	newID := func() (domain.UserID, error) {
		return mustUserID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"), nil
	}
	bootstrap := NewBootstrapAdmin(users, fixedClock(), newID)

	created, err := bootstrap.Execute(context.Background(), "RootAdmin", "bootstrap-password-1")
	if err != nil || !created {
		t.Fatalf("first BootstrapAdmin = %v, %v; want true, nil", created, err)
	}
	record, err := users.GetUserByUsername(context.Background(), "rootadmin")
	if err != nil || record.Role != domain.RoleAdmin {
		t.Fatalf("bootstrap record = %+v, %v; want admin", record, err)
	}
	if record.PasswordHash == "bootstrap-password-1" {
		t.Fatal("bootstrap password stored in plaintext")
	}

	created, err = bootstrap.Execute(context.Background(), "second", "bootstrap-password-2")
	if err != nil || created {
		t.Fatalf("second BootstrapAdmin = %v, %v; want false, nil", created, err)
	}
	if _, err := users.GetUserByUsername(context.Background(), "second"); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("second bootstrap user lookup error = %v, want not found", err)
	}

	empty := newFakeUsers()
	if _, err := NewBootstrapAdmin(empty, fixedClock(), newID).Execute(context.Background(), "rootadmin", "short"); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("short bootstrap password error = %v, want ErrInvalidUserInput", err)
	}
}

func TestUserAdministrationGuards(t *testing.T) {
	users := newFakeUsers()
	ctx := context.Background()
	admin := seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", "admin1", "correct-horse-battery", domain.RoleAdmin)
	operator := seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3", "operator1", "correct-horse-battery", domain.RoleOperator)

	// Last-admin protections.
	if err := NewSetUserRole(users).Execute(ctx, admin.ID, domain.RoleViewer); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote last admin error = %v, want ErrLastAdmin", err)
	}
	if err := NewSetUserDisabled(users).Execute(ctx, admin.ID, true); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("disable last admin error = %v, want ErrLastAdmin", err)
	}
	if err := NewDeleteUser(users).Execute(ctx, operator.ID, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete last admin error = %v, want ErrLastAdmin", err)
	}
	// Self-deletion is rejected regardless of role counts.
	if err := NewDeleteUser(users).Execute(ctx, operator.ID, operator.ID); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("self delete error = %v, want ErrInvalidUserInput", err)
	}

	// With a second admin, demotion and deletion proceed.
	second := seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb4", "admin2", "correct-horse-battery", domain.RoleAdmin)
	if err := NewSetUserRole(users).Execute(ctx, second.ID, domain.RoleOperator); err != nil {
		t.Fatalf("demote second admin error = %v", err)
	}
	if err := NewSetUserDisabled(users).Execute(ctx, operator.ID, true); err != nil {
		t.Fatalf("disable operator error = %v", err)
	}
	if err := NewDeleteUser(users).Execute(ctx, admin.ID, operator.ID); err != nil {
		t.Fatalf("delete operator error = %v", err)
	}
	if _, err := users.GetUserByID(ctx, operator.ID); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("deleted operator lookup error = %v, want not found", err)
	}
}

func TestCreateUserValidation(t *testing.T) {
	users := newFakeUsers()
	seedUser(t, users, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", "taken1", "correct-horse-battery", domain.RoleViewer)
	newID := func() (domain.UserID, error) {
		return mustUserID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3"), nil
	}
	create := NewCreateUser(users, fixedClock(), newID)
	ctx := context.Background()

	if _, err := create.Execute(ctx, "Taken1", "correct-horse-battery", domain.RoleViewer); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate create error = %v, want ErrUsernameTaken", err)
	}
	if _, err := create.Execute(ctx, "validuser", "short", domain.RoleViewer); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("short password error = %v, want ErrInvalidUserInput", err)
	}
	if _, err := create.Execute(ctx, "validuser", "correct-horse-battery", domain.Role("superuser")); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("invalid role error = %v, want ErrInvalidUserInput", err)
	}
	user, err := create.Execute(ctx, "ValidUser", "correct-horse-battery", domain.RoleViewer)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	if user.Username() != "validuser" || user.Role() != domain.RoleViewer || user.Disabled() {
		t.Fatalf("created user = %+v", user)
	}
}
