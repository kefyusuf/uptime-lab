package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

type fakeOpenIncidentRepository struct {
	pageCalls  int
	gotAnchor  *ports.IncidentAnchor
	gotMaxRows int
	entries    []ports.OpenIncidentRecord
	err        error
}

func (repository *fakeOpenIncidentRepository) PageOpenIncidents(_ context.Context, anchor *ports.IncidentAnchor, maxRows int) ([]ports.OpenIncidentRecord, error) {
	repository.pageCalls++
	repository.gotAnchor = anchor
	repository.gotMaxRows = maxRows
	return repository.entries, repository.err
}

func validOpenIncidentRecord(t *testing.T) ports.OpenIncidentRecord {
	t.Helper()
	return ports.OpenIncidentRecord{
		IncidentID:    mustIncidentID(t, "018f22d3-1d6a-7cc0-a37b-46fc3faff001"),
		MonitorID:     mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"),
		OpenedAt:      parseIncidentInstant(t, "2026-11-01T12:00:00.123456Z"),
		OpeningReason: domain.IncidentUnexpectedHTTPStatus,
	}
}

func TestListOpenIncidentsValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limit  int
		cursor string
	}{
		{name: "zero limit", limit: 0},
		{name: "over limit", limit: 51},
		{name: "malformed cursor", limit: 20, cursor: "not-a-cursor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := &fakeOpenIncidentRepository{}
			_, err := NewListOpenIncidents(repository).Execute(context.Background(), IncidentInput{Limit: tc.limit, Cursor: tc.cursor})
			if !errors.Is(err, ErrInvalidIncidentQuery) {
				t.Fatalf("Execute() error = %v, want ErrInvalidIncidentQuery", err)
			}
			if repository.pageCalls != 0 {
				t.Fatalf("repository calls = %d, want 0", repository.pageCalls)
			}
		})
	}

	repository := &fakeOpenIncidentRepository{entries: []ports.OpenIncidentRecord{validOpenIncidentRecord(t)}}
	useCase := NewListOpenIncidents(repository)
	got, err := useCase.Execute(context.Background(), IncidentInput{Limit: 20})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if repository.gotMaxRows != 21 {
		t.Fatalf("repository maxRows = %d, want limit+1", repository.gotMaxRows)
	}
	if len(got.Items) != 1 || got.Limit != 20 {
		t.Fatalf("candidates = %+v, want one item with limit 20", got)
	}
	item := got.Items[0]
	if item.IncidentID().String() != "018f22d3-1d6a-7cc0-a37b-46fc3faff001" ||
		item.MonitorID().String() != "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2" ||
		item.OpeningReason() != domain.IncidentUnexpectedHTTPStatus ||
		!item.OpenedAt().Equal(time.Date(2026, 11, 1, 12, 0, 0, 123456000, time.UTC)) {
		t.Fatalf("mapped item = %+v", item)
	}
}

func TestListOpenIncidentsSanitizesInvalidRecords(t *testing.T) {
	valid := validOpenIncidentRecord(t)
	cases := []struct {
		name   string
		mutate func(record *ports.OpenIncidentRecord)
	}{
		{name: "zero incident id", mutate: func(r *ports.OpenIncidentRecord) { r.IncidentID = domain.IncidentID{} }},
		{name: "zero monitor id", mutate: func(r *ports.OpenIncidentRecord) { r.MonitorID = domain.MonitorID{} }},
		{name: "zero opened at", mutate: func(r *ports.OpenIncidentRecord) { r.OpenedAt = time.Time{} }},
		{name: "unknown reason", mutate: func(r *ports.OpenIncidentRecord) { r.OpeningReason = domain.IncidentReason("other") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := valid
			tc.mutate(&record)
			repository := &fakeOpenIncidentRepository{entries: []ports.OpenIncidentRecord{record}}
			_, err := NewListOpenIncidents(repository).Execute(context.Background(), IncidentInput{Limit: 20})
			if !errors.Is(err, ErrPersistence) {
				t.Fatalf("Execute() error = %v, want ErrPersistence", err)
			}
		})
	}

	t.Run("persistence failure is stable", func(t *testing.T) {
		repository := &fakeOpenIncidentRepository{err: errors.New("pgx connection password=secret")}
		_, err := NewListOpenIncidents(repository).Execute(context.Background(), IncidentInput{Limit: 20})
		if !errors.Is(err, ErrPersistence) {
			t.Fatalf("Execute() error = %v, want ErrPersistence", err)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		repository := &fakeOpenIncidentRepository{}
		_, err := NewListOpenIncidents(repository).Execute(ctx, IncidentInput{Limit: 20})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Execute() error = %v, want context.Canceled", err)
		}
		if repository.pageCalls != 0 {
			t.Fatalf("repository calls = %d, want 0", repository.pageCalls)
		}
	})
}
