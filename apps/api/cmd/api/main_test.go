package main

import (
	"net/http"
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
