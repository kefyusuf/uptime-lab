package application

import (
	"context"
	"errors"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

// OpenIncidentCandidates includes one lookahead entry for HTTP byte budgeting.
type OpenIncidentCandidates struct {
	Items []OpenIncident
	Limit int
}

// OpenIncident is the application-owned public-safe view of one currently
// open durable incident window, across monitors.
type OpenIncident struct {
	incidentID    domain.IncidentID
	monitorID     domain.MonitorID
	openedAt      time.Time
	openingReason domain.IncidentReason
}

// IncidentID returns the durable incident window identity.
func (incident OpenIncident) IncidentID() domain.IncidentID {
	return incident.incidentID
}

// MonitorID returns the monitor that owns the open incident window.
func (incident OpenIncident) MonitorID() domain.MonitorID {
	return incident.monitorID
}

// OpenedAt returns the opening instant normalized to UTC.
func (incident OpenIncident) OpenedAt() time.Time {
	return incident.openedAt
}

// OpeningReason returns the closed vocabulary reason the window opened for.
func (incident OpenIncident) OpeningReason() domain.IncidentReason {
	return incident.openingReason
}

// ListOpenIncidents retrieves and validates one bounded window of currently
// open incidents across all monitors, newest first.
type ListOpenIncidents struct {
	repository ports.OpenIncidentRepository
}

// NewListOpenIncidents constructs the bounded cross-monitor open-incident read.
func NewListOpenIncidents(repository ports.OpenIncidentRepository) ListOpenIncidents {
	return ListOpenIncidents{repository: repository}
}

// Execute validates input before storage and maps open windows through the
// closed incident shape, sanitizing invalid storage rows.
func (useCase ListOpenIncidents) Execute(
	ctx context.Context,
	input IncidentInput,
) (OpenIncidentCandidates, error) {
	if input.Limit < 1 || input.Limit > 50 {
		return OpenIncidentCandidates{}, ErrInvalidIncidentQuery
	}
	var anchor *ports.IncidentAnchor
	if input.Cursor != "" {
		decoded, err := DecodeIncidentCursor(input.Cursor)
		if err != nil {
			return OpenIncidentCandidates{}, ErrInvalidIncidentQuery
		}
		anchor = &decoded
	}
	if err := ctx.Err(); err != nil {
		return OpenIncidentCandidates{}, err
	}

	entries, err := useCase.repository.PageOpenIncidents(ctx, anchor, input.Limit+1)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return OpenIncidentCandidates{}, context.Canceled
		case errors.Is(err, context.DeadlineExceeded):
			return OpenIncidentCandidates{}, context.DeadlineExceeded
		default:
			return OpenIncidentCandidates{}, ErrPersistence
		}
	}

	items := make([]OpenIncident, 0, len(entries))
	for _, entry := range entries {
		incident, err := openIncidentFromRecord(entry)
		if err != nil {
			return OpenIncidentCandidates{}, ErrPersistence
		}
		items = append(items, incident)
	}
	return OpenIncidentCandidates{Items: items, Limit: input.Limit}, nil
}

func openIncidentFromRecord(record ports.OpenIncidentRecord) (OpenIncident, error) {
	if _, err := domain.NewIncidentID(record.IncidentID.UUID()); err != nil {
		return OpenIncident{}, err
	}
	if _, err := domain.NewMonitorID(record.MonitorID.UUID()); err != nil {
		return OpenIncident{}, err
	}
	if record.OpenedAt.IsZero() {
		return OpenIncident{}, errInvalidIncidentRecord
	}
	switch record.OpeningReason {
	case domain.IncidentUnexpectedHTTPStatus, domain.IncidentProbeFailure:
	default:
		return OpenIncident{}, errInvalidIncidentRecord
	}
	return OpenIncident{
		incidentID:    record.IncidentID,
		monitorID:     record.MonitorID,
		openedAt:      record.OpenedAt.UTC(),
		openingReason: record.OpeningReason,
	}, nil
}
