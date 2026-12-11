package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

var _ ports.OpenIncidentRepository = (*Repository)(nil)

// PageOpenIncidents reads one bounded window of currently-open incidents
// across all monitors, newest first, in a single keyset query. The partial
// index from migration 00008 serves the predicate and ordering.
func (repository *Repository) PageOpenIncidents(ctx context.Context, anchor *ports.IncidentAnchor, maxRows int) ([]ports.OpenIncidentRecord, error) {
	if maxRows < 1 || maxRows > 51 {
		return nil, errors.New("invalid open incident repository bounds")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	const firstPage = "SELECT id::text, monitor_id::text, opened_at, opening_reason FROM monitoring.incidents WHERE resolved_at IS NULL ORDER BY opened_at DESC, id DESC LIMIT $1"
	const anchoredPage = "SELECT id::text, monitor_id::text, opened_at, opening_reason FROM monitoring.incidents WHERE resolved_at IS NULL AND (opened_at, id) < ($1, $2) ORDER BY opened_at DESC, id DESC LIMIT $3"

	var rows pgx.Rows
	if anchor != nil {
		queried, err := repository.pool.Query(ctx, anchoredPage, anchor.OpenedAt, pgtype.UUID{Bytes: anchor.IncidentID.UUID(), Valid: true}, maxRows)
		if err != nil {
			return nil, fmt.Errorf("query open incidents: %w", err)
		}
		rows = queried
	} else {
		queried, err := repository.pool.Query(ctx, firstPage, maxRows)
		if err != nil {
			return nil, fmt.Errorf("query open incidents: %w", err)
		}
		rows = queried
	}
	defer rows.Close()

	entries := make([]ports.OpenIncidentRecord, 0, maxRows)
	for rows.Next() {
		var rawIncidentID, rawMonitorID, reason string
		var openedAt time.Time
		if err := rows.Scan(&rawIncidentID, &rawMonitorID, &openedAt, &reason); err != nil {
			return nil, fmt.Errorf("scan open incident row: %w", err)
		}
		incidentID, err := domain.ParseIncidentID(rawIncidentID)
		if err != nil {
			return nil, fmt.Errorf("map incident id: %w", err)
		}
		monitorID, err := domain.ParseMonitorID(rawMonitorID)
		if err != nil {
			return nil, fmt.Errorf("map incident monitor id: %w", err)
		}
		entries = append(entries, ports.OpenIncidentRecord{
			IncidentID:    incidentID,
			MonitorID:     monitorID,
			OpenedAt:      openedAt.UTC(),
			OpeningReason: domain.IncidentReason(reason),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open incident rows: %w", err)
	}
	return entries, nil
}
