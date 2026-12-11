package monitoringhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

type registerMonitorStub struct {
	calls   int
	raw     string
	monitor domain.Monitor
	err     error
}

func (stub *registerMonitorStub) Execute(_ context.Context, rawTarget string) (domain.Monitor, error) {
	stub.calls++
	stub.raw = rawTarget
	return stub.monitor, stub.err
}

type getMonitorStub struct {
	calls   int
	id      domain.MonitorID
	monitor domain.Monitor
	err     error
}

func (stub *getMonitorStub) Execute(_ context.Context, id domain.MonitorID) (domain.Monitor, error) {
	stub.calls++
	stub.id = id
	return stub.monitor, stub.err
}

type getLatestCheckResultStub struct {
	calls int
	id    domain.MonitorID
	err   error
}

func (stub *getLatestCheckResultStub) Execute(
	_ context.Context,
	id domain.MonitorID,
) (application.LatestCheckResult, error) {
	stub.calls++
	stub.id = id
	return application.LatestCheckResult{}, stub.err
}

type latestCheckResultRepositoryStub struct {
	calls  int
	id     domain.MonitorID
	record ports.LatestCheckResultRecord
	err    error
}

func (stub *latestCheckResultRepositoryStub) LatestTerminalByMonitorID(
	_ context.Context,
	id domain.MonitorID,
) (ports.LatestCheckResultRecord, error) {
	stub.calls++
	stub.id = id
	return stub.record, stub.err
}

func (stub *latestCheckResultRepositoryStub) RecentTerminalByMonitorID(context.Context, domain.MonitorID, int) ([]ports.LatestCheckResultRecord, error) {
	return nil, nil
}

func (stub *latestCheckResultRepositoryStub) HasOpenIncidentByMonitorID(context.Context, domain.MonitorID) (bool, error) {
	return false, nil
}

func TestHandlerPostMonitorSuccess(t *testing.T) {
	const rawTarget = "HTTP://Example.COM/health%20check?region=eu"
	createdAt := time.Date(2026, time.September, 23, 12, 34, 56, 123456000, time.UTC)
	monitor := mustMonitor(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", rawTarget, createdAt)
	register := &registerMonitorStub{monitor: monitor}
	get := &getMonitorStub{}
	handler := NewHandler(register, get)

	body, err := json.Marshal(map[string]string{"targetUrl": rawTarget})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	response := serve(handler, http.MethodPost, "/monitors", "application/json", string(body))

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if got := response.Header().Get("Location"); got != "/monitors/"+monitor.ID().String() {
		t.Fatalf("Location = %q", got)
	}
	if register.calls != 1 || register.raw != rawTarget {
		t.Fatalf("RegisterMonitor calls/raw = %d/%q, want 1/%q", register.calls, register.raw, rawTarget)
	}
	if get.calls != 0 {
		t.Fatalf("GetMonitor calls = %d, want 0", get.calls)
	}

	got := decodeObject(t, response.Body.String())
	assertExactKeys(t, got, "id", "targetUrl", "createdAt")
	if got["id"] != monitor.ID().String() {
		t.Fatalf("id = %#v, want %q", got["id"], monitor.ID().String())
	}
	if got["targetUrl"] != rawTarget {
		t.Fatalf("targetUrl = %#v, want exact %q", got["targetUrl"], rawTarget)
	}
	if got["createdAt"] != "2026-09-23T12:34:56.123456Z" {
		t.Fatalf("createdAt = %#v, want canonical microsecond UTC instant", got["createdAt"])
	}
}

func TestHandlerPostAcceptsApplicationJSONParameters(t *testing.T) {
	monitor := mustMonitor(
		t,
		"018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2",
		"https://example.com",
		time.Date(2026, time.September, 23, 12, 34, 56, 0, time.UTC),
	)
	register := &registerMonitorStub{monitor: monitor}
	handler := NewHandler(register, &getMonitorStub{})

	response := serve(
		handler,
		http.MethodPost,
		"/monitors",
		"application/json; charset=utf-8",
		`{"targetUrl":"https://example.com"}`,
	)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
	}
	if register.calls != 1 {
		t.Fatalf("RegisterMonitor calls = %d, want 1", register.calls)
	}
}

func TestHandlerPostTransportClassification(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{name: "missing content type", body: `{"targetUrl":"https://example.com"}`, wantStatus: http.StatusUnsupportedMediaType},
		{name: "unsupported content type", contentType: "text/plain", body: `{"targetUrl":"https://example.com"}`, wantStatus: http.StatusUnsupportedMediaType},
		{name: "malformed content type", contentType: "application/json; charset", body: `{"targetUrl":"https://example.com"}`, wantStatus: http.StatusUnsupportedMediaType},
		{name: "empty body", contentType: "application/json", body: "", wantStatus: http.StatusBadRequest},
		{name: "malformed json", contentType: "application/json", body: "{", wantStatus: http.StatusBadRequest},
		{name: "multiple json documents", contentType: "application/json", body: `{"targetUrl":"https://example.com"} {"targetUrl":"https://example.org"}`, wantStatus: http.StatusBadRequest},
		{name: "root scalar", contentType: "application/json", body: `"https://example.com"`, wantStatus: http.StatusUnprocessableEntity},
		{name: "root array", contentType: "application/json", body: `["https://example.com"]`, wantStatus: http.StatusUnprocessableEntity},
		{name: "root null", contentType: "application/json", body: "null", wantStatus: http.StatusUnprocessableEntity},
		{name: "missing target url", contentType: "application/json", body: "{}", wantStatus: http.StatusUnprocessableEntity},
		{name: "extra property", contentType: "application/json", body: `{"targetUrl":"https://example.com","extra":true}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "non string target url", contentType: "application/json", body: `{"targetUrl":42}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "duplicate target url key", contentType: "application/json", body: `{"targetUrl":"https://example.com","targetUrl":"https://example.org"}`, wantStatus: http.StatusUnprocessableEntity},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			register := &registerMonitorStub{}
			handler := NewHandler(register, &getMonitorStub{})
			response := serve(handler, http.MethodPost, "/monitors", test.contentType, test.body)

			assertProblem(t, response, test.wantStatus)
			if register.calls != 0 {
				t.Fatalf("RegisterMonitor calls = %d, want 0", register.calls)
			}
		})
	}
}

func TestHandlerPostApplicationErrorMappingIsSanitized(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "invalid target", err: domain.ErrInvalidTargetURL, wantStatus: http.StatusUnprocessableEntity},
		{name: "wrapped invalid target", err: fmt.Errorf("wrapped: %w", domain.ErrInvalidTargetURL), wantStatus: http.StatusUnprocessableEntity},
		{name: "persistence", err: application.ErrPersistence, wantStatus: http.StatusInternalServerError},
		{name: "wrapped persistence", err: fmt.Errorf("wrapped: %w", application.ErrPersistence), wantStatus: http.StatusInternalServerError},
		{name: "unexpected internal error", err: errors.New("pgx password=secret host=db"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			register := &registerMonitorStub{err: test.err}
			handler := NewHandler(register, &getMonitorStub{})
			response := serve(
				handler,
				http.MethodPost,
				"/monitors",
				"application/json",
				`{"targetUrl":"https://example.com"}`,
			)

			assertProblem(t, response, test.wantStatus)
			if register.calls != 1 {
				t.Fatalf("RegisterMonitor calls = %d, want 1", register.calls)
			}
			body := response.Body.String()
			for _, secret := range []string{"password=secret", "host=db", "pgx"} {
				if strings.Contains(body, secret) {
					t.Fatalf("problem body leaked %q: %s", secret, body)
				}
			}
		})
	}
}

func TestHandlerLogsSanitizedCauseOnServerError(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	register := &registerMonitorStub{err: errors.New("pgx password=secret host=db target=https://example.com")}
	handler := NewHandler(register, &getMonitorStub{})
	handler.SetLogger(logger)

	response := serve(handler, http.MethodPost, "/monitors", "application/json", `{"targetUrl":"https://example.com"}`)

	assertProblem(t, response, http.StatusInternalServerError)
	if strings.Contains(response.Body.String(), "secret") {
		t.Fatalf("problem body leaked cause: %s", response.Body.String())
	}
	logged := logs.String()
	if !strings.Contains(logged, "http_internal_error") {
		t.Fatalf("log missing http_internal_error event: %s", logged)
	}
	for _, leak := range []string{"password=secret", "db.internal", "host=db", "example.com/?token"} {
		if strings.Contains(logged, leak) {
			t.Fatalf("log leaked %q: %s", leak, logged)
		}
	}
}

func TestHandlerGetMonitorSuccess(t *testing.T) {
	createdAt := time.Date(2026, time.September, 23, 9, 8, 7, 654321000, time.UTC)
	monitor := mustMonitor(
		t,
		"018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2",
		"https://example.com/health?x=1",
		createdAt,
	)
	get := &getMonitorStub{monitor: monitor}
	register := &registerMonitorStub{}
	handler := NewHandler(register, get)

	response := serve(handler, http.MethodGet, "/monitors/"+monitor.ID().String(), "", "")

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if get.calls != 1 || get.id != monitor.ID() {
		t.Fatalf("GetMonitor calls/id = %d/%v, want 1/%v", get.calls, get.id, monitor.ID())
	}
	if register.calls != 0 {
		t.Fatalf("RegisterMonitor calls = %d, want 0", register.calls)
	}

	got := decodeObject(t, response.Body.String())
	assertExactKeys(t, got, "id", "targetUrl", "createdAt")
	if got["id"] != monitor.ID().String() {
		t.Fatalf("id = %#v, want %q", got["id"], monitor.ID().String())
	}
	if got["targetUrl"] != monitor.TargetURL().String() {
		t.Fatalf("targetUrl = %#v, want %q", got["targetUrl"], monitor.TargetURL().String())
	}
	if got["createdAt"] != "2026-09-23T09:08:07.654321Z" {
		t.Fatalf("createdAt = %#v, want canonical microsecond UTC instant", got["createdAt"])
	}
}

func TestHandlerGetRejectsInvalidMonitorIDBeforeUseCase(t *testing.T) {
	get := &getMonitorStub{}
	handler := NewHandler(&registerMonitorStub{}, get)

	response := serve(handler, http.MethodGet, "/monitors/not-a-uuid", "", "")

	assertProblem(t, response, http.StatusBadRequest)
	if get.calls != 0 {
		t.Fatalf("GetMonitor calls = %d, want 0", get.calls)
	}
}

func TestHandlerGetApplicationErrorMappingIsSanitized(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "not found", err: application.ErrMonitorNotFound, wantStatus: http.StatusNotFound},
		{name: "wrapped not found", err: fmt.Errorf("wrapped: %w", application.ErrMonitorNotFound), wantStatus: http.StatusNotFound},
		{name: "persistence", err: application.ErrPersistence, wantStatus: http.StatusInternalServerError},
		{name: "wrapped persistence", err: fmt.Errorf("wrapped: %w", application.ErrPersistence), wantStatus: http.StatusInternalServerError},
		{name: "unexpected", err: errors.New("sql credential=secret table=monitoring.monitors"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			get := &getMonitorStub{err: test.err}
			handler := NewHandler(&registerMonitorStub{}, get)
			response := serve(handler, http.MethodGet, "/monitors/"+id, "", "")

			assertProblem(t, response, test.wantStatus)
			if get.calls != 1 {
				t.Fatalf("GetMonitor calls = %d, want 1", get.calls)
			}
			body := response.Body.String()
			for _, secret := range []string{"credential=secret", "monitoring.monitors", "sql"} {
				if strings.Contains(body, secret) {
					t.Fatalf("problem body leaked %q: %s", secret, body)
				}
			}
		})
	}
}

func TestHandlerGetLatestResultSuccessVariants(t *testing.T) {
	const monitorID = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	completedAt := time.Date(2026, time.September, 29, 12, 0, 0, 123456000, time.UTC)

	tests := []struct {
		name         string
		record       ports.LatestCheckResultRecord
		wantKeys     []string
		wantKind     string
		wantStatus   *float64
		wantDuration *float64
	}{
		{
			name: "HTTP response",
			record: ports.LatestCheckResultRecord{
				CheckID:     mustCheckID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcc1"),
				ResultKind:  domain.CheckResultHTTPResponse,
				HTTPStatus:  intPointer(204),
				DurationMS:  int64Pointer(123),
				CompletedAt: completedAt,
			},
			wantKeys:     []string{"checkId", "resultKind", "httpStatus", "durationMs", "completedAt"},
			wantKind:     "http_response",
			wantStatus:   float64Pointer(204),
			wantDuration: float64Pointer(123),
		},
		{
			name: "classified failure",
			record: ports.LatestCheckResultRecord{
				CheckID:     mustCheckID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcc2"),
				ResultKind:  domain.CheckResultPolicyRejected,
				DurationMS:  int64Pointer(0),
				CompletedAt: completedAt,
			},
			wantKeys:     []string{"checkId", "resultKind", "durationMs", "completedAt"},
			wantKind:     "policy_rejected",
			wantDuration: float64Pointer(0),
		},
		{
			name: "worker timeout",
			record: ports.LatestCheckResultRecord{
				CheckID:     mustCheckID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafdcc3"),
				ResultKind:  domain.CheckResultWorkerTimeout,
				CompletedAt: completedAt,
			},
			wantKeys: []string{"checkId", "resultKind", "completedAt"},
			wantKind: "worker_timeout",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			register := &registerMonitorStub{}
			get := &getMonitorStub{}
			repository := &latestCheckResultRepositoryStub{record: test.record}
			latest := application.NewGetLatestCheckResult(repository)
			handler := NewHandlerWithLatestResult(register, get, latest)

			response := serve(handler, http.MethodGet, "/monitors/"+monitorID+"/latest-result", "", "")

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", got)
			}
			if register.calls != 0 || get.calls != 0 {
				t.Fatalf("register/get calls = %d/%d, want 0/0", register.calls, get.calls)
			}
			if repository.calls != 1 || repository.id.String() != monitorID {
				t.Fatalf("latest repository calls/id = %d/%s, want 1/%s", repository.calls, repository.id, monitorID)
			}

			got := decodeObject(t, response.Body.String())
			assertExactKeys(t, got, test.wantKeys...)
			if got["checkId"] != test.record.CheckID.String() {
				t.Fatalf("checkId = %#v, want %q", got["checkId"], test.record.CheckID.String())
			}
			if got["resultKind"] != test.wantKind {
				t.Fatalf("resultKind = %#v, want %q", got["resultKind"], test.wantKind)
			}
			if got["completedAt"] != "2026-09-29T12:00:00.123456Z" {
				t.Fatalf("completedAt = %#v, want canonical UTC instant", got["completedAt"])
			}
			if test.wantStatus != nil && got["httpStatus"] != *test.wantStatus {
				t.Fatalf("httpStatus = %#v, want %v", got["httpStatus"], *test.wantStatus)
			}
			if test.wantDuration != nil && got["durationMs"] != *test.wantDuration {
				t.Fatalf("durationMs = %#v, want %v", got["durationMs"], *test.wantDuration)
			}
		})
	}
}

func TestHandlerGetLatestResultNoTerminalResultIsEmpty204(t *testing.T) {
	const monitorID = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	latest := &getLatestCheckResultStub{err: application.ErrNoTerminalCheckResult}
	handler := NewHandlerWithLatestResult(&registerMonitorStub{}, &getMonitorStub{}, latest)

	response := serve(handler, http.MethodGet, "/monitors/"+monitorID+"/latest-result", "", "")

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNoContent, response.Body.String())
	}
	if response.Body.Len() != 0 {
		t.Fatalf("204 body = %q, want empty", response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "" {
		t.Fatalf("204 Content-Type = %q, want absent", got)
	}
	if latest.calls != 1 || latest.id.String() != monitorID {
		t.Fatalf("latest calls/id = %d/%s, want 1/%s", latest.calls, latest.id, monitorID)
	}
}

func TestHandlerGetLatestResultRejectsInvalidMonitorIDBeforeUseCase(t *testing.T) {
	latest := &getLatestCheckResultStub{}
	handler := NewHandlerWithLatestResult(&registerMonitorStub{}, &getMonitorStub{}, latest)

	response := serve(handler, http.MethodGet, "/monitors/not-a-uuid/latest-result", "", "")

	assertProblem(t, response, http.StatusBadRequest)
	if latest.calls != 0 {
		t.Fatalf("GetLatestCheckResult calls = %d, want 0", latest.calls)
	}
}

func TestHandlerGetLatestResultApplicationErrorMappingIsSanitized(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "not found", err: application.ErrMonitorNotFound, wantStatus: http.StatusNotFound},
		{name: "wrapped not found", err: fmt.Errorf("wrapped: %w", application.ErrMonitorNotFound), wantStatus: http.StatusNotFound},
		{name: "persistence", err: application.ErrPersistence, wantStatus: http.StatusInternalServerError},
		{name: "wrapped persistence", err: fmt.Errorf("wrapped: %w", application.ErrPersistence), wantStatus: http.StatusInternalServerError},
		{name: "unexpected", err: errors.New("sql credential=secret table=monitoring.check_runs"), wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			latest := &getLatestCheckResultStub{err: test.err}
			handler := NewHandlerWithLatestResult(&registerMonitorStub{}, &getMonitorStub{}, latest)
			response := serve(handler, http.MethodGet, "/monitors/"+id+"/latest-result", "", "")

			assertProblem(t, response, test.wantStatus)
			if latest.calls != 1 {
				t.Fatalf("GetLatestCheckResult calls = %d, want 1", latest.calls)
			}
			body := response.Body.String()
			for _, secret := range []string{"credential=secret", "monitoring.check_runs", "sql"} {
				if strings.Contains(body, secret) {
					t.Fatalf("problem body leaked %q: %s", secret, body)
				}
			}
		})
	}
}

func TestHandlerWithoutLatestCapabilityKeepsLatestRouteNotFound(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	handler := NewHandler(&registerMonitorStub{}, &getMonitorStub{})

	response := serve(handler, http.MethodGet, "/monitors/"+id+"/latest-result", "", "")

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNotFound, response.Body.String())
	}
}

func TestHandlerKnownResourcesRejectUnsupportedMethodsWithoutUseCaseExecution(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	tests := []struct {
		name      string
		method    string
		path      string
		wantAllow string
	}{
		{name: "collection get", method: http.MethodGet, path: "/monitors", wantAllow: http.MethodPost},
		{name: "collection head", method: http.MethodHead, path: "/monitors", wantAllow: http.MethodPost},
		{name: "collection put", method: http.MethodPut, path: "/monitors", wantAllow: http.MethodPost},
		{name: "collection patch", method: http.MethodPatch, path: "/monitors", wantAllow: http.MethodPost},
		{name: "collection delete", method: http.MethodDelete, path: "/monitors", wantAllow: http.MethodPost},
		{name: "collection options", method: http.MethodOptions, path: "/monitors", wantAllow: http.MethodPost},
		{name: "resource post", method: http.MethodPost, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "resource head", method: http.MethodHead, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "resource put", method: http.MethodPut, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "resource patch", method: http.MethodPatch, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "resource delete", method: http.MethodDelete, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "resource options", method: http.MethodOptions, path: "/monitors/" + id, wantAllow: http.MethodGet},
		{name: "latest result post", method: http.MethodPost, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
		{name: "latest result head", method: http.MethodHead, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
		{name: "latest result put", method: http.MethodPut, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
		{name: "latest result patch", method: http.MethodPatch, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
		{name: "latest result delete", method: http.MethodDelete, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
		{name: "latest result options", method: http.MethodOptions, path: "/monitors/" + id + "/latest-result", wantAllow: http.MethodGet},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			register := &registerMonitorStub{}
			get := &getMonitorStub{}
			latest := &getLatestCheckResultStub{}
			handler := NewHandlerWithLatestResult(register, get, latest)
			response := serve(handler, test.method, test.path, "", "")

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
			}
			if got := response.Header().Get("Allow"); got != test.wantAllow {
				t.Fatalf("Allow = %q, want %q", got, test.wantAllow)
			}
			if register.calls != 0 || get.calls != 0 || latest.calls != 0 {
				t.Fatalf(
					"use-case calls register/get/latest = %d/%d/%d, want 0/0/0",
					register.calls,
					get.calls,
					latest.calls,
				)
			}
		})
	}
}

func TestHandlerUnknownAndNonExactPathsRemainNotFound(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	paths := []string{
		"/",
		"/unknown",
		"/Monitors",
		"/monitors/",
		"/monitors//" + id,
		"/monitors/" + id + "/extra",
		"/monitors//latest-result",
		"/monitors/" + id + "/latest-result/extra",
		"/monitors/" + id + "/latest-result/",
		"/monitors/" + id + "/unknown",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			register := &registerMonitorStub{}
			get := &getMonitorStub{}
			latest := &getLatestCheckResultStub{}
			handler := NewHandlerWithLatestResult(register, get, latest)
			response := serve(handler, http.MethodGet, path, "", "")

			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNotFound, response.Body.String())
			}
			if register.calls != 0 || get.calls != 0 || latest.calls != 0 {
				t.Fatalf(
					"use-case calls register/get/latest = %d/%d/%d, want 0/0/0",
					register.calls,
					get.calls,
					latest.calls,
				)
			}
		})
	}
}

func TestHandlerPostBodyLimit(t *testing.T) {
	for _, chunked := range []bool{false, true} {
		t.Run(fmt.Sprintf("chunked=%v", chunked), func(t *testing.T) {
			register := &registerMonitorStub{}
			handler := NewHandler(register, &getMonitorStub{})
			body := `{"targetUrl":"https://example.com/` + strings.Repeat("a", 20000) + `"}`
			request := httptest.NewRequest(http.MethodPost, "/monitors", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			if chunked {
				request.ContentLength = -1
				request.TransferEncoding = []string{"chunked"}
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			assertProblem(t, response, http.StatusRequestEntityTooLarge)
			if register.calls != 0 {
				t.Fatalf("RegisterMonitor calls = %d, want 0", register.calls)
			}
		})
	}
}

func TestHandlerStandardHeaders(t *testing.T) {
	const id = "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2"
	monitor := mustMonitor(t, id, "https://example.com", time.Date(2026, time.September, 23, 12, 34, 56, 0, time.UTC))
	register := &registerMonitorStub{monitor: monitor}
	latest := &getLatestCheckResultStub{err: application.ErrNoTerminalCheckResult}
	handler := NewHandlerWithLatestResult(register, &getMonitorStub{monitor: monitor}, latest)

	cases := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		header     string
	}{
		{name: "create", method: http.MethodPost, path: "/monitors", body: `{"targetUrl":"https://example.com"}`, wantStatus: http.StatusCreated, header: "Cache-Control"},
		{name: "latest result empty", method: http.MethodGet, path: "/monitors/" + id + "/latest-result", wantStatus: http.StatusNoContent, header: "Cache-Control"},
		{name: "unknown route", method: http.MethodGet, path: "/unknown", wantStatus: http.StatusNotFound, header: ""},
		{name: "method not allowed", method: http.MethodPost, path: "/monitors/" + id + "/latest-result", wantStatus: http.StatusMethodNotAllowed, header: "Cache-Control"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			contentType := ""
			if tc.body != "" {
				contentType = "application/json"
			}
			response := serve(handler, tc.method, tc.path, contentType, tc.body)
			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, tc.wantStatus, response.Body.String())
			}
			if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if tc.header != "" {
				if got := response.Header().Get(tc.header); got != "no-store" {
					t.Fatalf("%s = %q, want no-store", tc.header, got)
				}
			}
			if tc.wantStatus == http.StatusNotFound || tc.wantStatus == http.StatusMethodNotAllowed {
				assertProblem(t, response, tc.wantStatus)
			}
		})
	}
}

func serve(handler http.Handler, method, path, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func mustMonitor(t *testing.T, rawID, rawTarget string, createdAt time.Time) domain.Monitor {
	t.Helper()

	id, err := domain.ParseMonitorID(rawID)
	if err != nil {
		t.Fatalf("ParseMonitorID() error = %v", err)
	}
	target, err := domain.NewTargetURL(rawTarget)
	if err != nil {
		t.Fatalf("NewTargetURL() error = %v", err)
	}
	monitor, err := domain.NewMonitor(id, target, createdAt)
	if err != nil {
		t.Fatalf("NewMonitor() error = %v", err)
	}
	return monitor
}

func mustCheckID(t *testing.T, raw string) domain.CheckID {
	t.Helper()

	id, err := domain.ParseCheckID(raw)
	if err != nil {
		t.Fatalf("ParseCheckID() error = %v", err)
	}
	return id
}

func intPointer(value int) *int {
	return &value
}

func int64Pointer(value int64) *int64 {
	return &value
}

func float64Pointer(value float64) *float64 {
	return &value
}

func decodeObject(t *testing.T, body string) map[string]any {
	t.Helper()

	var object map[string]any
	if err := json.Unmarshal([]byte(body), &object); err != nil {
		t.Fatalf("decode JSON object: %v; body=%q", err, body)
	}
	if object == nil {
		t.Fatalf("decoded object is nil; body=%q", body)
	}
	return object
}

func assertProblem(t *testing.T, response *httptest.ResponseRecorder, wantStatus int) {
	t.Helper()

	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, wantStatus, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
	problem := decodeObject(t, response.Body.String())
	assertExactKeys(t, problem, "type", "title", "status", "detail")
	if problem["type"] != "about:blank" {
		t.Fatalf("problem.type = %#v, want about:blank", problem["type"])
	}
	if problem["status"] != float64(wantStatus) {
		t.Fatalf("problem.status = %#v, want %d", problem["status"], wantStatus)
	}
	if title, ok := problem["title"].(string); !ok || title == "" {
		t.Fatalf("problem.title = %#v, want non-empty string", problem["title"])
	}
	if detail, ok := problem["detail"].(string); !ok || detail == "" {
		t.Fatalf("problem.detail = %#v, want non-empty string", problem["detail"])
	}
	if _, exists := problem["instance"]; exists {
		t.Fatal("problem.instance must be omitted")
	}
}

func assertExactKeys(t *testing.T, object map[string]any, keys ...string) {
	t.Helper()

	if len(object) != len(keys) {
		t.Fatalf("object keys = %v, want exactly %v", object, keys)
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			t.Fatalf("object missing key %q: %v", key, object)
		}
	}
}
