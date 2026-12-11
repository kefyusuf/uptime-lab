package migrations

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// NewProvider creates the PostgreSQL migration provider backed by embedded SQL migrations.
// A session locker serializes concurrent migrator runs (advisory lock) so two
// `uptime-lab-migrate up` invocations cannot race the same DDL.
func NewProvider(db *sql.DB) (*goose.Provider, error) {
	if db == nil {
		return nil, errors.New("migration database is required")
	}

	sessionLocker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("construct migration session locker: %w", err)
	}

	return goose.NewProvider(
		goose.DialectPostgres,
		db,
		FS,
		goose.WithDisableGlobalRegistry(true),
		goose.WithSessionLocker(sessionLocker),
	)
}
