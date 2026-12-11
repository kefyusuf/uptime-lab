package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

// Repository is the PostgreSQL identity adapter over the shared pool.
type Repository struct {
	pool interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
		QueryRow(context.Context, string, ...any) pgx.Row
		Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	}
}

// NewRepository constructs the identity repository. The pool is the same
// *pgxpool.Pool the monitoring adapter uses; the narrow interface keeps the
// adapter testable without coupling to pool internals.
func NewRepository(pool interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) *Repository {
	return &Repository{pool: pool}
}

var _ ports.UserRepository = (*Repository)(nil)
var _ ports.SessionRepository = (*Repository)(nil)

const userColumns = "id::text, username, password_hash, role, disabled, created_at"

func scanUser(row interface{ Scan(...any) error }) (ports.UserRecord, error) {
	var rawID, username, passwordHash, role string
	var disabled bool
	var createdAt time.Time
	if err := row.Scan(&rawID, &username, &passwordHash, &role, &disabled, &createdAt); err != nil {
		return ports.UserRecord{}, err
	}
	id, err := domain.ParseUserID(rawID)
	if err != nil {
		return ports.UserRecord{}, fmt.Errorf("map user id: %w", err)
	}
	return ports.UserRecord{
		ID:           id,
		Username:     username,
		PasswordHash: passwordHash,
		Role:         domain.Role(role),
		Disabled:     disabled,
		CreatedAt:    createdAt.UTC(),
	}, nil
}

func (repository *Repository) CreateUser(ctx context.Context, user ports.UserRecord) error {
	_, err := repository.pool.Exec(ctx,
		"INSERT INTO monitoring.users (id, username, password_hash, role, disabled, created_at) VALUES ($1::uuid, $2, $3, $4, $5, $6)",
		user.ID.String(), user.Username, user.PasswordHash, string(user.Role), user.Disabled, user.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ports.ErrUsernameTaken
		}
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

func (repository *Repository) GetUserByUsername(ctx context.Context, username string) (ports.UserRecord, error) {
	row := repository.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM monitoring.users WHERE username = $1", username)
	record, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.UserRecord{}, ports.ErrUserNotFound
	}
	if err != nil {
		return ports.UserRecord{}, fmt.Errorf("query user by username: %w", err)
	}
	return record, nil
}

func (repository *Repository) GetUserByID(ctx context.Context, id domain.UserID) (ports.UserRecord, error) {
	row := repository.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM monitoring.users WHERE id = $1::uuid", id.String())
	record, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.UserRecord{}, ports.ErrUserNotFound
	}
	if err != nil {
		return ports.UserRecord{}, fmt.Errorf("query user by id: %w", err)
	}
	return record, nil
}

func (repository *Repository) ListUsers(ctx context.Context) ([]ports.UserRecord, error) {
	rows, err := repository.pool.Query(ctx, "SELECT "+userColumns+" FROM monitoring.users ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	users := make([]ports.UserRecord, 0)
	for rows.Next() {
		record, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user row: %w", err)
		}
		users = append(users, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user rows: %w", err)
	}
	return users, nil
}

func (repository *Repository) CountUsers(ctx context.Context) (int, error) {
	var count int
	if err := repository.pool.QueryRow(ctx, "SELECT count(*) FROM monitoring.users").Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}

func (repository *Repository) CountEnabledAdmins(ctx context.Context) (int, error) {
	var count int
	err := repository.pool.QueryRow(ctx, "SELECT count(*) FROM monitoring.users WHERE role = 'admin' AND disabled = false").Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count enabled admins: %w", err)
	}
	return count, nil
}

func (repository *Repository) SetUserRole(ctx context.Context, id domain.UserID, role domain.Role) error {
	tag, err := repository.pool.Exec(ctx, "UPDATE monitoring.users SET role = $2 WHERE id = $1::uuid", id.String(), string(role))
	if err != nil {
		return fmt.Errorf("set user role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrUserNotFound
	}
	return nil
}

func (repository *Repository) SetUserDisabled(ctx context.Context, id domain.UserID, disabled bool) error {
	tag, err := repository.pool.Exec(ctx, "UPDATE monitoring.users SET disabled = $2 WHERE id = $1::uuid", id.String(), disabled)
	if err != nil {
		return fmt.Errorf("set user disabled: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrUserNotFound
	}
	return nil
}

func (repository *Repository) DeleteUser(ctx context.Context, id domain.UserID) error {
	tag, err := repository.pool.Exec(ctx, "DELETE FROM monitoring.users WHERE id = $1::uuid", id.String())
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrUserNotFound
	}
	return nil
}

func (repository *Repository) CreateSession(ctx context.Context, tokenHash string, userID domain.UserID, expiresAt time.Time) error {
	_, err := repository.pool.Exec(ctx,
		"INSERT INTO monitoring.sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2::uuid, now(), $3)",
		tokenHash, userID.String(), expiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (repository *Repository) GetSessionUser(ctx context.Context, tokenHash string) (ports.UserRecord, time.Time, error) {
	row := repository.pool.QueryRow(ctx,
		"SELECT u.id::text, u.username, u.password_hash, u.role, u.disabled, u.created_at, s.expires_at FROM monitoring.users u JOIN monitoring.sessions s ON s.user_id = u.id WHERE s.token_hash = $1",
		tokenHash)
	var rawID, username, passwordHash, role string
	var disabled bool
	var createdAt, expiresAt time.Time
	err := row.Scan(&rawID, &username, &passwordHash, &role, &disabled, &createdAt, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.UserRecord{}, time.Time{}, ports.ErrUserNotFound
	}
	if err != nil {
		return ports.UserRecord{}, time.Time{}, fmt.Errorf("query session user: %w", err)
	}
	id, err := domain.ParseUserID(rawID)
	if err != nil {
		return ports.UserRecord{}, time.Time{}, fmt.Errorf("map session user id: %w", err)
	}
	return ports.UserRecord{
		ID:           id,
		Username:     username,
		PasswordHash: passwordHash,
		Role:         domain.Role(role),
		Disabled:     disabled,
		CreatedAt:    createdAt.UTC(),
	}, expiresAt.UTC(), nil
}

func (repository *Repository) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := repository.pool.Exec(ctx, "DELETE FROM monitoring.sessions WHERE token_hash = $1", tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
