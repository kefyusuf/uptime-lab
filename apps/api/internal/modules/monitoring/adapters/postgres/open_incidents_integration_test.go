//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

func TestPageOpenIncidentsAcrossMonitorsNewestFirst(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	monitorA := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd801")
	monitorB := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd802")
	monitorC := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd803")
	insertExecutionMonitor(t, pool, monitorA, "https://example.com/open-a", now.Add(-time.Hour))
	insertExecutionMonitor(t, pool, monitorB, "https://example.com/open-b", now.Add(-time.Hour))
	insertExecutionMonitor(t, pool, monitorC, "https://example.com/open-c", now.Add(-time.Hour))

	// At most one open incident per monitor (unique partial index), so the
	// three open rows live on three distinct monitors; a resolved incident
	// with a newer opened_at must be excluded.
	openNewest := incidentFixtureCandidateID(t, 11)
	openMiddle := incidentFixtureCandidateID(t, 12)
	resolvedNewer := incidentFixtureCandidateID(t, 13)
	openOldest := incidentFixtureCandidateID(t, 14)

	insertIncidentRow(t, pool, openNewest, monitorA, now.Add(-time.Minute), nil, "unexpected_http_status", nil, nil)
	resolvedAt := now
	insertIncidentRow(t, pool, resolvedNewer, monitorB, now.Add(-30*time.Second), &resolvedAt, "probe_failure", nil, nil)
	insertIncidentRow(t, pool, openMiddle, monitorB, now.Add(-2*time.Minute), nil, "probe_failure", nil, nil)
	insertIncidentRow(t, pool, openOldest, monitorC, now.Add(-3*time.Minute), nil, "unexpected_http_status", nil, nil)

	ctx := context.Background()
	entries, err := repository.PageOpenIncidents(ctx, nil, 51)
	if err != nil {
		t.Fatalf("PageOpenIncidents() error = %v", err)
	}
	wantIDs := []domain.IncidentID{openNewest, openMiddle, openOldest}
	wantMonitors := []domain.MonitorID{monitorA, monitorB, monitorC}
	if len(entries) != len(wantIDs) {
		t.Fatalf("open incident rows = %d, want %d (resolved excluded): %+v", len(entries), len(wantIDs), entries)
	}
	for index, entry := range entries {
		if entry.IncidentID != wantIDs[index] || entry.MonitorID != wantMonitors[index] {
			t.Fatalf("row %d = (%s, %s), want (%s, %s)", index, entry.IncidentID, entry.MonitorID, wantIDs[index], wantMonitors[index])
		}
	}

	anchor := &ports.IncidentAnchor{OpenedAt: entries[0].OpenedAt, IncidentID: entries[0].IncidentID}
	rest, err := repository.PageOpenIncidents(ctx, anchor, 51)
	if err != nil {
		t.Fatalf("PageOpenIncidents(anchor) error = %v", err)
	}
	if len(rest) != 2 || rest[0].IncidentID != openMiddle || rest[1].IncidentID != openOldest {
		t.Fatalf("anchored rows = %+v, want middle+oldest", rest)
	}

	if _, err := repository.PageOpenIncidents(ctx, nil, 0); err == nil {
		t.Fatal("PageOpenIncidents(maxRows=0) error = nil, want bounds error")
	}
	if _, err := repository.PageOpenIncidents(ctx, nil, 52); err == nil {
		t.Fatal("PageOpenIncidents(maxRows=52) error = nil, want bounds error")
	}
}
