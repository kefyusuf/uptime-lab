//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

func openIdentityPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig("")
	if err != nil {
		t.Fatalf("pgxpool.ParseConfig() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("pgxpool.NewWithConfig() error = %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping() error = %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE monitoring.sessions, monitoring.users"); err != nil {
		t.Fatalf("truncate identity state: %v", err)
	}
	return pool
}

func mustIdentityUserID(t *testing.T, raw string) domain.UserID {
	t.Helper()
	id, err := domain.ParseUserID(raw)
	if err != nil {
		t.Fatalf("ParseUserID(%q) error = %v", raw, err)
	}
	return id
}

func TestIdentityRepositoryUserAndSessionLifecycle(t *testing.T) {
	pool := openIdentityPool(t)
	repository := NewRepository(pool)
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	adminID := mustIdentityUserID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2")
	operatorID := mustIdentityUserID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3")
	hash, err := domain.HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	if err := repository.CreateUser(ctx, ports.UserRecord{
		ID: adminID, Username: "admin1", PasswordHash: hash, Role: domain.RoleAdmin, CreatedAt: now,
	}); err != nil {
		t.Fatalf("CreateUser(admin) error = %v", err)
	}
	if err := repository.CreateUser(ctx, ports.UserRecord{
		ID: operatorID, Username: "admin1", PasswordHash: hash, Role: domain.RoleViewer, CreatedAt: now,
	}); !errors.Is(err, ports.ErrUsernameTaken) {
		t.Fatalf("duplicate CreateUser error = %v, want ErrUsernameTaken", err)
	}
	if err := repository.CreateUser(ctx, ports.UserRecord{
		ID: operatorID, Username: "operator1", PasswordHash: hash, Role: domain.RoleOperator, CreatedAt: now,
	}); err != nil {
		t.Fatalf("CreateUser(operator) error = %v", err)
	}

	got, err := repository.GetUserByUsername(ctx, "operator1")
	if err != nil || got.Role != domain.RoleOperator || got.PasswordHash != hash {
		t.Fatalf("GetUserByUsername = %+v, %v", got, err)
	}
	if _, err := repository.GetUserByUsername(ctx, "missing"); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("missing user error = %v, want ErrUserNotFound", err)
	}

	count, err := repository.CountUsers(ctx)
	if err != nil || count != 2 {
		t.Fatalf("CountUsers = %d, %v; want 2", count, err)
	}
	admins, err := repository.CountEnabledAdmins(ctx)
	if err != nil || admins != 1 {
		t.Fatalf("CountEnabledAdmins = %d, %v; want 1", admins, err)
	}

	users, err := repository.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("ListUsers = %d users, %v", len(users), err)
	}

	if err := repository.SetUserRole(ctx, operatorID, domain.RoleViewer); err != nil {
		t.Fatalf("SetUserRole() error = %v", err)
	}
	if err := repository.SetUserDisabled(ctx, operatorID, true); err != nil {
		t.Fatalf("SetUserDisabled() error = %v", err)
	}

	tokenHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	expiresAt := now.Add(time.Hour)
	if err := repository.CreateSession(ctx, tokenHash, operatorID, expiresAt); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	record, gotExpiry, err := repository.GetSessionUser(ctx, tokenHash)
	if err != nil || record.Username != "operator1" || !record.Disabled || !gotExpiry.Equal(expiresAt) {
		t.Fatalf("GetSessionUser = %+v expiry %v err %v", record, gotExpiry, err)
	}
	if err := repository.DeleteSession(ctx, tokenHash); err != nil {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	if _, _, err := repository.GetSessionUser(ctx, tokenHash); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("revoked session error = %v, want ErrUserNotFound", err)
	}

	if err := repository.DeleteUser(ctx, operatorID); err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	if err := repository.SetUserRole(ctx, operatorID, domain.RoleViewer); !errors.Is(err, ports.ErrUserNotFound) {
		t.Fatalf("SetUserRole(missing) error = %v, want ErrUserNotFound", err)
	}
}
