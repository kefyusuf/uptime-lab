package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func servePlatform(server *Server, method, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, nil)
	server.httpServer.Handler.ServeHTTP(recorder, request)
	return recorder
}

func TestWrapSetsRequestIDAndNosniff(t *testing.T) {
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	server := New(":8080", nil, product)

	recorder := servePlatform(server, http.MethodGet, "/monitors")
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := recorder.Header().Get("X-Request-Id"); len(got) != 32 {
		t.Fatalf("X-Request-Id = %q, want generated 32-char id", got)
	}

	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/monitors", nil)
	request.Header.Set("X-Request-Id", "client-correlation-1")
	server.httpServer.Handler.ServeHTTP(recorder, request)
	if got := recorder.Header().Get("X-Request-Id"); got != "client-correlation-1" {
		t.Fatalf("X-Request-Id = %q, want echoed client id", got)
	}
}

func TestWrapRecoversHandlerPanic(t *testing.T) {
	product := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		panic("boom")
	})
	server := New(":8080", nil, product)

	recorder := servePlatform(server, http.MethodGet, "/monitors")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", got)
	}
	if strings.Contains(recorder.Body.String(), "boom") {
		t.Fatalf("panic detail leaked into body: %s", recorder.Body.String())
	}
}

func TestMetricsEndpointRendersRequestsAndPoolGauges(t *testing.T) {
	metrics := NewMetrics()
	metrics.SetPoolStatsFunc(func() PoolStats {
		return PoolStats{MaxConns: 4, TotalConns: 3, AcquiredConns: 1, IdleConns: 2}
	})
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	server := NewWithOptions(":8080", nil, product, Options{Metrics: metrics})

	recorder := servePlatform(server, http.MethodGet, "/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	recorder = servePlatform(server, http.MethodGet, "/metrics")
	if recorder.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		`uptime_lab_http_requests_total{method="GET",route="/monitors/{id}",status="2xx"} 1`,
		`uptime_lab_http_request_duration_seconds_count{method="GET",route="/monitors/{id}"} 1`,
		"uptime_lab_db_pool_max_conns 4",
		"uptime_lab_db_pool_acquired_conns 1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "018f22d3") {
		t.Fatalf("metrics body leaked a raw monitor id:\n%s", body)
	}
}

func TestRateLimitRejectsMutatingBurst(t *testing.T) {
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusCreated)
	})
	server := NewWithOptions(":8080", nil, product, Options{RateLimit: NewRateLimiter(2, 0.0001)})

	for attempt := 1; attempt <= 2; attempt++ {
		recorder := servePlatform(server, http.MethodPost, "/monitors")
		if recorder.Code != http.StatusCreated {
			t.Fatalf("attempt %d status = %d, want 201", attempt, recorder.Code)
		}
	}
	recorder := servePlatform(server, http.MethodPost, "/monitors")
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}

	// Reads are not limited by the mutating bucket.
	recorder = servePlatform(server, http.MethodGet, "/monitors")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("GET status = %d, want 201 from stub product", recorder.Code)
	}
}

func TestRouteClassBoundsCardinality(t *testing.T) {
	cases := map[string]string{
		"/monitors": "/monitors",
		"/monitors/018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2": "/monitors/{id}",
		"/monitors/abc/latest-result":                    "/monitors/{id}/latest-result",
		"/monitors/abc/unknown":                          "other",
		"/internal/checks/claim":                         "/internal/checks/claim",
		"/internal/checks/abc/result":                    "/internal/checks/{id}/result",
		"/livez":                                         "/livez",
		"/something/else/entirely":                       "other",
	}
	for path, want := range cases {
		if got := routeClass(path); got != want {
			t.Fatalf("routeClass(%q) = %q, want %q", path, got, want)
		}
	}
}
