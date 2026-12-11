package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Deliberate pool bounds for the single-process API. The local evaluation
// topology runs one API instance against one PostgreSQL; these values leave
// headroom for claim/completion overlap without letting a stalled database
// accumulate unbounded sessions or lock waits.
const (
	maxConns         = 10
	minConns         = 1
	maxConnLifetime  = 30 * time.Minute
	maxConnIdleTime  = 5 * time.Minute
	statementTimeout = "30s"
	lockTimeout      = "10s"
	idleInTxTimeout  = "60s"
)

// NewPool builds a PostgreSQL pool from libpq-compatible PG environment settings.
//
// Pool construction is intentionally lazy with respect to connectivity. Operational
// readiness owns live database availability checks.
func NewPool(ctx context.Context) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL configuration: %w", err)
	}

	config.MaxConns = maxConns
	config.MinConns = minConns
	config.MaxConnLifetime = maxConnLifetime
	config.MaxConnIdleTime = maxConnIdleTime
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["statement_timeout"] = statementTimeout
	config.ConnConfig.RuntimeParams["lock_timeout"] = lockTimeout
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = idleInTxTimeout

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}

	return pool, nil
}
