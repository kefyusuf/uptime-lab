package ports

import (
	"context"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
)

// OpenIncidentRecord is the persistence-neutral shape of one currently-open
// durable incident window read across all monitors.
type OpenIncidentRecord struct {
	IncidentID    domain.IncidentID
	MonitorID     domain.MonitorID
	OpenedAt      time.Time
	OpeningReason domain.IncidentReason
}

// OpenIncidentRepository defines the bounded cross-monitor open-incident read.
type OpenIncidentRepository interface {
	PageOpenIncidents(context.Context, *IncidentAnchor, int) ([]OpenIncidentRecord, error)
}
