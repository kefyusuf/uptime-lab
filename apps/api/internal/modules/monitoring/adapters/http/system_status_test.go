package monitoringhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
)

type getSystemStatusStub struct {
	calls int
	err   error
	ready bool
}

func (stub *getSystemStatusStub) Execute(context.Context) (application.SystemStatus, error) {
	stub.calls++
	if stub.err != nil {
		return application.SystemStatus{}, stub.err
	}
	readiness := &systemStatusReadinessStub{ready: stub.ready}
	return application.NewGetSystemStatus(readiness).Execute(context.Background())
}

type systemStatusReadinessStub struct{ ready bool }

func (stub *systemStatusReadinessStub) Check(context.Context) error {
	if stub.ready {
		return nil
	}
	return errors.New("incompatible")
}

func systemStatusTestHandler(stub *getSystemStatusStub) *Handler {
	return NewHandlerWithSystemStatus(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, stub)
}

func TestServeSystemStatusReady(t *testing.T) {
	stub := &getSystemStatusStub{ready: true}
	recorder := httptest.NewRecorder()
	systemStatusTestHandler(stub).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/system/status", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	want := `{"status":"ready","apiVersion":"0.1.0","schemaCompatibility":"compatible"}`
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

func TestServeSystemStatusNotReadyIsStill200(t *testing.T) {
	stub := &getSystemStatusStub{ready: false}
	recorder := httptest.NewRecorder()
	systemStatusTestHandler(stub).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/system/status", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	want := `{"status":"not_ready","apiVersion":"0.1.0","schemaCompatibility":"incompatible"}`
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestServeSystemStatusRejectsInvalidRequests(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantAllow  string
	}{
		{name: "post not allowed", method: http.MethodPost, target: "/system/status", wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
		{name: "query rejected", method: http.MethodGet, target: "/system/status?x=1", wantStatus: http.StatusBadRequest},
		{name: "empty query rejected", method: http.MethodGet, target: "/system/status?", wantStatus: http.StatusBadRequest},
		{name: "trailing slash alias", method: http.MethodGet, target: "/system/status/", wantStatus: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &getSystemStatusStub{ready: true}
			recorder := httptest.NewRecorder()
			systemStatusTestHandler(stub).ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.target, nil))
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

func TestServeSystemStatusMapsErrorsWithoutLeaking(t *testing.T) {
	stub := &getSystemStatusStub{err: errors.New("secret detail")}
	recorder := httptest.NewRecorder()
	systemStatusTestHandler(stub).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/system/status", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "secret") {
		t.Fatalf("error detail leaked: %s", recorder.Body.String())
	}
}
