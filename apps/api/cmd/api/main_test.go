package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"
)

func TestProductionMonitorIDGeneratorReturnsVersion7Identity(t *testing.T) {
	id, err := newMonitorID()
	if err != nil {
		t.Fatalf("newMonitorID() error = %v", err)
	}
	if id.UUID() == uuid.Nil() {
		t.Fatal("newMonitorID() returned nil UUID")
	}
	if got := id.UUID()[6] >> 4; got != 7 {
		t.Fatalf("newMonitorID() UUID version = %d, want 7", got)
	}
}

func TestProductionCheckIDGeneratorReturnsVersion7Identity(t *testing.T) {
	id, err := newCheckID()
	if err != nil {
		t.Fatalf("newCheckID() error = %v", err)
	}
	if id.UUID() == uuid.Nil() {
		t.Fatal("newCheckID() returned nil UUID")
	}
	if got := id.UUID()[6] >> 4; got != 7 {
		t.Fatalf("newCheckID() UUID version = %d, want 7", got)
	}
}

// testProductRouter mounts both handlers on one server for integration and
// transport tests. Production composition serves them on separate listeners
// (see run), so this helper exists only to keep adapter integration coverage
// on a single test server.
func testProductRouter(publicHandler, internalHandler http.Handler) http.Handler {
	if publicHandler == nil {
		publicHandler = http.NotFoundHandler()
	}
	if internalHandler == nil {
		internalHandler = http.NotFoundHandler()
	}

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if len(request.URL.Path) >= len("/internal/checks/") && request.URL.Path[:len("/internal/checks/")] == "/internal/checks/" {
			internalHandler.ServeHTTP(writer, request)
			return
		}
		publicHandler.ServeHTTP(writer, request)
	})
}

func TestInternalAuthRequiresMatchingBearerToken(t *testing.T) {
	calls := 0
	next := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		writer.WriteHeader(http.StatusAccepted)
	})
	handler := internalAuth("0123456789abcdef0123456789abcdef", next)

	for _, test := range []struct {
		name       string
		header     string
		wantStatus int
		wantCalls  int
	}{
		{name: "missing token", header: "", wantStatus: http.StatusUnauthorized, wantCalls: 0},
		{name: "wrong token", header: "Bearer wrong-token-value-0123456789", wantStatus: http.StatusUnauthorized, wantCalls: 0},
		{name: "wrong scheme", header: "Basic 0123456789abcdef0123456789abcdef", wantStatus: http.StatusUnauthorized, wantCalls: 0},
		{name: "matching token", header: "Bearer 0123456789abcdef0123456789abcdef", wantStatus: http.StatusAccepted, wantCalls: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls = 0
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/internal/checks/claim", nil)
			if test.header != "" {
				request.Header.Set("Authorization", test.header)
			}

			handler.ServeHTTP(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
			if calls != test.wantCalls {
				t.Fatalf("next handler calls = %d, want %d", calls, test.wantCalls)
			}
			if test.wantStatus == http.StatusUnauthorized {
				if got := recorder.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Fatalf("WWW-Authenticate = %q, want Bearer", got)
				}
				if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
					t.Fatalf("Content-Type = %q, want application/problem+json", got)
				}
			}
		})
	}
}

func TestInternalAuthPassesThroughWhenNoTokenConfigured(t *testing.T) {
	calls := 0
	next := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		writer.WriteHeader(http.StatusAccepted)
	})
	handler := internalAuth("", next)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/internal/checks/claim", nil))

	if recorder.Code != http.StatusAccepted || calls != 1 {
		t.Fatalf("status = %d calls = %d, want 202/1", recorder.Code, calls)
	}
}

func TestProductionClockReturnsUTCMicrosecondPrecision(t *testing.T) {
	got := productionClock()
	if got.IsZero() {
		t.Fatal("productionClock() returned zero time")
	}
	if got.Location() != time.UTC {
		t.Fatalf("productionClock() location = %v, want UTC", got.Location())
	}
	if got.Nanosecond()%int(time.Microsecond) != 0 {
		t.Fatalf("productionClock() nanoseconds = %d, want microsecond precision", got.Nanosecond())
	}
}
