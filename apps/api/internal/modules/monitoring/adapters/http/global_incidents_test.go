package monitoringhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

type listOpenIncidentsStub struct {
	calls    int
	gotInput application.IncidentInput
	page     application.OpenIncidentCandidates
	err      error
}

func (stub *listOpenIncidentsStub) Execute(_ context.Context, input application.IncidentInput) (application.OpenIncidentCandidates, error) {
	stub.calls++
	stub.gotInput = input
	page := stub.page
	page.Limit = input.Limit
	return page, stub.err
}

type openIncidentRecordStub struct {
	records []ports.OpenIncidentRecord
	err     error
}

func (stub *openIncidentRecordStub) PageOpenIncidents(_ context.Context, _ *ports.IncidentAnchor, _ int) ([]ports.OpenIncidentRecord, error) {
	return stub.records, stub.err
}

func openIncidentsTestHandler(stub *listOpenIncidentsStub) *Handler {
	return NewHandlerWithOpenIncidents(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub)
}

func openIncidentTestViews(t *testing.T, records ...ports.OpenIncidentRecord) []application.OpenIncident {
	t.Helper()
	page, err := application.NewListOpenIncidents(&openIncidentRecordStub{records: records}).Execute(
		context.Background(), application.IncidentInput{Limit: 50})
	if err != nil {
		t.Fatalf("build open incident views: %v", err)
	}
	return page.Items
}

func openIncidentTestRecords(t *testing.T) []ports.OpenIncidentRecord {
	t.Helper()
	monitorID := incidentsTestMonitorID(t)
	return []ports.OpenIncidentRecord{
		{
			IncidentID:    mustIncidentTestID(t, "018f22d3-1d6a-7cc0-a37b-46fc3faff001"),
			MonitorID:     monitorID,
			OpenedAt:      incidentsTestInstant(0),
			OpeningReason: domain.IncidentUnexpectedHTTPStatus,
		},
		{
			IncidentID:    mustIncidentTestID(t, "018f22d3-1d6a-7cc0-a37b-46fc3faff002"),
			MonitorID:     monitorID,
			OpenedAt:      incidentsTestInstant(-10),
			OpeningReason: domain.IncidentProbeFailure,
		},
	}
}

func TestServeOpenIncidentsEncodesPageWithNextCursor(t *testing.T) {
	stub := &listOpenIncidentsStub{page: application.OpenIncidentCandidates{Items: openIncidentTestViews(t, openIncidentTestRecords(t)...)}}
	handler := openIncidentsTestHandler(stub)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/incidents?limit=1", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var decoded struct {
		Items []struct {
			IncidentID    string `json:"incidentId"`
			MonitorID     string `json:"monitorId"`
			OpenedAt      string `json:"openedAt"`
			OpeningReason string `json:"openingReason"`
		} `json:"items"`
		NextCursor *string `json:"nextCursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(decoded.Items) != 1 {
		t.Fatalf("items = %d, want 1 (limit)", len(decoded.Items))
	}
	item := decoded.Items[0]
	if item.IncidentID != "018f22d3-1d6a-7cc0-a37b-46fc3faff001" ||
		item.MonitorID != "018f22d3-1d6a-7cc0-a37b-46fc3fafd003" ||
		item.OpeningReason != "unexpected_http_status" ||
		item.OpenedAt != "2026-11-01T12:00:00.123456Z" {
		t.Fatalf("item = %+v", item)
	}
	if decoded.NextCursor == nil || *decoded.NextCursor == "" {
		t.Fatal("nextCursor must be present when a lookahead item exists")
	}
	if stub.gotInput.Limit != 1 {
		t.Fatalf("use case limit = %d, want 1", stub.gotInput.Limit)
	}
}

func TestServeOpenIncidentsWithoutLookaheadHasNullCursor(t *testing.T) {
	stub := &listOpenIncidentsStub{page: application.OpenIncidentCandidates{Items: openIncidentTestViews(t, openIncidentTestRecords(t)[:1]...)}}
	handler := openIncidentsTestHandler(stub)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/incidents", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"nextCursor":null`) {
		t.Fatalf("body = %s, want null nextCursor", recorder.Body.String())
	}
	if stub.gotInput.Limit != 20 {
		t.Fatalf("default limit = %d, want 20", stub.gotInput.Limit)
	}
}

func TestServeOpenIncidentsRejectsInvalidRequests(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantAllow  string
	}{
		{name: "post not allowed", method: http.MethodPost, target: "/incidents", wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
		{name: "trailing slash alias", method: http.MethodGet, target: "/incidents/", wantStatus: http.StatusBadRequest},
		{name: "empty query", method: http.MethodGet, target: "/incidents?", wantStatus: http.StatusBadRequest},
		{name: "zero limit", method: http.MethodGet, target: "/incidents?limit=0", wantStatus: http.StatusBadRequest},
		{name: "over limit", method: http.MethodGet, target: "/incidents?limit=51", wantStatus: http.StatusBadRequest},
		{name: "unknown key", method: http.MethodGet, target: "/incidents?bogus=1", wantStatus: http.StatusBadRequest},
		{name: "duplicate key", method: http.MethodGet, target: "/incidents?limit=1&limit=2", wantStatus: http.StatusBadRequest},
		{name: "malformed cursor", method: http.MethodGet, target: "/incidents?cursor=not-a-cursor", wantStatus: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &listOpenIncidentsStub{}
			handler := openIncidentsTestHandler(stub)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.target, nil))
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if tc.wantAllow != "" && recorder.Header().Get("Allow") != tc.wantAllow {
				t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), tc.wantAllow)
			}
			if tc.wantStatus == http.StatusBadRequest && stub.calls != 0 {
				t.Fatalf("use case calls = %d, want 0", stub.calls)
			}
		})
	}
}

func TestServeOpenIncidentsMapsUseCaseErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "invalid query", err: application.ErrInvalidIncidentQuery, wantStatus: http.StatusBadRequest},
		{name: "persistence", err: application.ErrPersistence, wantStatus: http.StatusInternalServerError},
		{name: "unexpected", err: fmt.Errorf("secret detail"), wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &listOpenIncidentsStub{err: tc.err}
			handler := openIncidentsTestHandler(stub)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/incidents", nil))
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if tc.wantStatus == http.StatusInternalServerError && strings.Contains(recorder.Body.String(), "secret") {
				t.Fatalf("error detail leaked: %s", recorder.Body.String())
			}
		})
	}
}
