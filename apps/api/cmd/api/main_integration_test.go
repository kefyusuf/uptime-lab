//go:build integration

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/database"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/httpserver"
	"github.com/kefyusuf/uptime-lab/apps/api/migrations"
)

type monitorPayload struct {
	ID        string `json:"id"`
	TargetURL string `json:"targetUrl"`
	CreatedAt string `json:"createdAt"`
}

type checkWorkPayload struct {
	CheckID      string `json:"checkId"`
	MonitorID    string `json:"monitorId"`
	TargetURL    string `json:"targetUrl"`
	TimeoutMS    int64  `json:"timeoutMs"`
	MaxRedirects int    `json:"maxRedirects"`
}

type latestCheckResultPayload struct {
	CheckID     string `json:"checkId"`
	ResultKind  string `json:"resultKind"`
	HTTPStatus  *int   `json:"httpStatus,omitempty"`
	DurationMS  *int64 `json:"durationMs,omitempty"`
	CompletedAt string `json:"completedAt"`
}

func TestProductionMonitoringCompositionAgainstPostgreSQL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("database.NewPool() error = %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping() error = %v", err)
	}

	publicHandler, internalHandler, readiness, sqlDB, err := composeMonitoring(pool, nil)
	if err != nil {
		t.Fatalf("composeMonitoring() error = %v", err)
	}
	product := testProductRouter(publicHandler, internalHandler)
	sqlClosed := false
	defer func() {
		if !sqlClosed {
			_ = sqlDB.Close()
		}
	}()

	provider, err := migrations.NewProvider(sqlDB)
	if err != nil {
		t.Fatalf("migrations.NewProvider() error = %v", err)
	}
	if _, err := provider.DownTo(ctx, 1); err != nil {
		t.Fatalf("provider.DownTo(1) error = %v", err)
	}

	var checkRunsExists bool
	if err := pool.QueryRow(
		ctx,
		"SELECT to_regclass('monitoring.check_runs') IS NOT NULL",
	).Scan(&checkRunsExists); err != nil {
		t.Fatalf("query check_runs existence before server start: %v", err)
	}
	if checkRunsExists {
		t.Fatal("monitoring.check_runs exists before explicit migration")
	}

	server := httpserver.New("127.0.0.1:0", readiness, product)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}

	serveCtx, stopServer := context.WithCancel(context.Background())
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- server.Serve(serveCtx, listener)
	}()
	defer func() {
		stopServer()
		select {
		case err := <-serveResult:
			if err != nil {
				t.Errorf("server.Serve() shutdown error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("server.Serve() did not stop")
		}
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	baseURL := "http://" + listener.Addr().String()

	assertStatus(t, client, http.MethodGet, baseURL+"/livez", "", http.StatusOK)
	assertStatus(t, client, http.MethodGet, baseURL+"/readyz", "", http.StatusServiceUnavailable)

	if err := pool.QueryRow(
		ctx,
		"SELECT to_regclass('monitoring.check_runs') IS NOT NULL",
	).Scan(&checkRunsExists); err != nil {
		t.Fatalf("query check_runs existence after readiness check: %v", err)
	}
	if checkRunsExists {
		t.Fatal("/readyz applied migration unexpectedly")
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("provider.Up() error = %v", err)
	}
	assertStatus(t, client, http.MethodGet, baseURL+"/readyz", "", http.StatusOK)

	missingMonitorID := uuid.NewV7().String()
	assertStatus(
		t,
		client,
		http.MethodGet,
		baseURL+"/monitors/"+missingMonitorID+"/latest-result",
		"",
		http.StatusNotFound,
	)

	postBody := `{"targetUrl":"https://example.com/production-composition"}`
	postResponse, err := client.Post(baseURL+"/monitors", "application/json", strings.NewReader(postBody))
	if err != nil {
		t.Fatalf("POST /monitors error = %v", err)
	}
	postPayload := decodeMonitorPayload(t, postResponse)
	if postResponse.StatusCode != http.StatusCreated {
		t.Fatalf("POST /monitors status = %d, want %d", postResponse.StatusCode, http.StatusCreated)
	}
	if got := postResponse.Header.Get("Location"); got != "/monitors/"+postPayload.ID {
		t.Fatalf("POST Location = %q, want /monitors/%s", got, postPayload.ID)
	}
	if postPayload.TargetURL != "https://example.com/production-composition" {
		t.Fatalf("POST targetUrl = %q", postPayload.TargetURL)
	}

	createdAt, err := time.Parse(time.RFC3339Nano, postPayload.CreatedAt)
	if err != nil {
		t.Fatalf("parse POST createdAt %q: %v", postPayload.CreatedAt, err)
	}
	if createdAt.Location() != time.UTC {
		t.Fatalf("POST createdAt location = %v, want UTC", createdAt.Location())
	}
	if createdAt.Nanosecond()%int(time.Microsecond) != 0 {
		t.Fatalf("POST createdAt nanoseconds = %d, want microsecond precision", createdAt.Nanosecond())
	}

	getResponse, err := client.Get(baseURL + "/monitors/" + postPayload.ID)
	if err != nil {
		t.Fatalf("GET /monitors/{id} error = %v", err)
	}
	getPayload := decodeMonitorPayload(t, getResponse)
	if getResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET /monitors/{id} status = %d, want %d", getResponse.StatusCode, http.StatusOK)
	}
	if getPayload.ID != postPayload.ID {
		t.Fatalf("GET id = %q, want %q", getPayload.ID, postPayload.ID)
	}
	if getPayload.TargetURL != postPayload.TargetURL {
		t.Fatalf("GET targetUrl = %q, want %q", getPayload.TargetURL, postPayload.TargetURL)
	}
	if getPayload.CreatedAt != postPayload.CreatedAt {
		t.Fatalf("GET createdAt = %q, want exact POST instant %q", getPayload.CreatedAt, postPayload.CreatedAt)
	}

	inventoryResponse, err := client.Get(baseURL + "/monitors?limit=20")
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Items      []monitorPayload `json:"items"`
		NextCursor *string          `json:"nextCursor"`
	}
	if err := json.NewDecoder(inventoryResponse.Body).Decode(&inventory); err != nil {
		t.Fatal(err)
	}
	inventoryResponse.Body.Close()
	if inventoryResponse.StatusCode != 200 || inventoryResponse.Header.Get("Cache-Control") != "no-store" || len(inventory.Items) != 1 || inventory.Items[0] != getPayload || inventory.NextCursor != nil {
		t.Fatalf("inventory readback: status=%d page=%+v", inventoryResponse.StatusCode, inventory)
	}

	assertStatus(
		t,
		client,
		http.MethodGet,
		baseURL+"/monitors/"+postPayload.ID+"/latest-result",
		"",
		http.StatusNoContent,
	)

	assertProductionAvailability(t, client, baseURL, postPayload.ID, "unknown", "no_result", "", time.Time{})
	missingAvailability := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+missingMonitorID+"/availability", "", "")
	if missingAvailability.StatusCode != 404 || missingAvailability.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("missing availability: %d %v", missingAvailability.StatusCode, missingAvailability.Header)
	}
	missingAvailability.Body.Close()

	// Deletion composition: a second Monitor is registered, permanently
	// removed, and reads 404 afterwards, including a repeated delete.
	secondResponse, err := client.Post(baseURL+"/monitors", "application/json", strings.NewReader(`{"targetUrl":"https://example.com/delete-composition"}`))
	if err != nil {
		t.Fatalf("POST /monitors for deletion error = %v", err)
	}
	second := decodeMonitorPayload(t, secondResponse)
	if secondResponse.StatusCode != http.StatusCreated {
		t.Fatalf("POST /monitors for deletion status = %d, want %d", secondResponse.StatusCode, http.StatusCreated)
	}

	deleteResponse := doRequest(t, client, http.MethodDelete, baseURL+"/monitors/"+second.ID, "", "")
	deleteBody, _ := io.ReadAll(deleteResponse.Body)
	deleteResponse.Body.Close()
	if deleteResponse.StatusCode != http.StatusNoContent ||
		len(deleteBody) != 0 ||
		deleteResponse.Header.Get("Cache-Control") != "no-store" ||
		deleteResponse.Header.Get("Location") != "" {
		t.Fatalf("deletion response = %d %q %v", deleteResponse.StatusCode, deleteBody, deleteResponse.Header)
	}

	deletedGet := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+second.ID, "", "")
	if deletedGet.StatusCode != http.StatusNotFound || deletedGet.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("deleted monitor read = %d %v", deletedGet.StatusCode, deletedGet.Header)
	}
	deletedGet.Body.Close()

	repeatedDelete := doRequest(t, client, http.MethodDelete, baseURL+"/monitors/"+second.ID, "", "")
	if repeatedDelete.StatusCode != http.StatusNotFound {
		t.Fatalf("repeated delete = %d, want 404", repeatedDelete.StatusCode)
	}
	repeatedDelete.Body.Close()

	claimResponse := doRequest(t, client, http.MethodPost, baseURL+"/internal/checks/claim", "", "")
	if claimResponse.StatusCode != http.StatusOK {
		defer claimResponse.Body.Close()
		body, _ := io.ReadAll(claimResponse.Body)
		t.Fatalf("POST /internal/checks/claim status = %d, want %d; body=%s", claimResponse.StatusCode, http.StatusOK, body)
	}
	claimPayload := decodeCheckWorkPayload(t, claimResponse)
	if _, err := uuid.Parse(claimPayload.CheckID); err != nil {
		t.Fatalf("claim checkId %q is not UUID: %v", claimPayload.CheckID, err)
	}
	if claimPayload.MonitorID != postPayload.ID {
		t.Fatalf("claim monitorId = %q, want %q", claimPayload.MonitorID, postPayload.ID)
	}
	if claimPayload.TargetURL != postPayload.TargetURL {
		t.Fatalf("claim targetUrl = %q, want %q", claimPayload.TargetURL, postPayload.TargetURL)
	}
	if claimPayload.TimeoutMS != 10000 || claimPayload.MaxRedirects != 3 {
		t.Fatalf("claim policy = timeoutMs %d / maxRedirects %d, want 10000 / 3", claimPayload.TimeoutMS, claimPayload.MaxRedirects)
	}

	assertStatus(t, client, http.MethodPost, baseURL+"/internal/checks/claim", "", http.StatusNoContent)

	resultBody := `{"kind":"http_response","durationMs":123,"httpStatus":204}`
	assertStatusWithContentType(
		t,
		client,
		http.MethodPut,
		baseURL+"/internal/checks/"+claimPayload.CheckID+"/result",
		"application/json",
		resultBody,
		http.StatusNoContent,
	)

	var (
		persistedCompletedAt time.Time
		persistedKind        string
		persistedStatus      int
		persistedDurationMS  int64
	)
	if err := pool.QueryRow(
		ctx,
		`
			SELECT completed_at, result_kind, http_status, duration_ms
			FROM monitoring.check_runs
			WHERE id = $1::uuid
		`,
		claimPayload.CheckID,
	).Scan(
		&persistedCompletedAt,
		&persistedKind,
		&persistedStatus,
		&persistedDurationMS,
	); err != nil {
		t.Fatalf("query persisted CheckRun result: %v", err)
	}
	if persistedKind != "http_response" || persistedStatus != 204 || persistedDurationMS != 123 {
		t.Fatalf(
			"persisted CheckRun result = kind=%q status=%d duration=%d, want http_response/204/123",
			persistedKind,
			persistedStatus,
			persistedDurationMS,
		)
	}

	historyResponse := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+postPayload.ID+"/history?limit=20", "", "")
	historyBody, _ := io.ReadAll(historyResponse.Body)
	historyResponse.Body.Close()
	if historyResponse.StatusCode != http.StatusOK ||
		historyResponse.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("history read = %d %v", historyResponse.StatusCode, historyResponse.Header)
	}
	var historyPage struct {
		Items []struct {
			CheckID    string `json:"checkId"`
			ResultKind string `json:"resultKind"`
		} `json:"items"`
		NextCursor *string `json:"nextCursor"`
	}
	if err := json.Unmarshal(historyBody, &historyPage); err != nil {
		t.Fatalf("decode history page: %v", err)
	}
	if len(historyPage.Items) != 1 ||
		historyPage.Items[0].CheckID != claimPayload.CheckID ||
		historyPage.Items[0].ResultKind != "http_response" ||
		historyPage.NextCursor != nil {
		t.Fatalf("history page = %s", historyBody)
	}

	latestHTTPResponse := doRequest(
		t,
		client,
		http.MethodGet,
		baseURL+"/monitors/"+postPayload.ID+"/latest-result",
		"",
		"",
	)
	if latestHTTPResponse.StatusCode != http.StatusOK {
		defer latestHTTPResponse.Body.Close()
		body, _ := io.ReadAll(latestHTTPResponse.Body)
		t.Fatalf(
			"GET latest HTTP result status = %d, want %d; body=%s",
			latestHTTPResponse.StatusCode,
			http.StatusOK,
			body,
		)
	}
	latestHTTP := decodeLatestCheckResultPayload(
		t,
		latestHTTPResponse,
		"checkId",
		"resultKind",
		"httpStatus",
		"durationMs",
		"completedAt",
	)
	if latestHTTP.CheckID != claimPayload.CheckID {
		t.Fatalf("latest HTTP checkId = %q, want %q", latestHTTP.CheckID, claimPayload.CheckID)
	}
	if latestHTTP.ResultKind != "http_response" {
		t.Fatalf("latest HTTP resultKind = %q, want http_response", latestHTTP.ResultKind)
	}
	if latestHTTP.HTTPStatus == nil || *latestHTTP.HTTPStatus != persistedStatus {
		t.Fatalf("latest HTTP httpStatus = %v, want %d", latestHTTP.HTTPStatus, persistedStatus)
	}
	if latestHTTP.DurationMS == nil || *latestHTTP.DurationMS != persistedDurationMS {
		t.Fatalf("latest HTTP durationMs = %v, want %d", latestHTTP.DurationMS, persistedDurationMS)
	}
	if latestHTTP.CompletedAt != persistedCompletedAt.UTC().Format(time.RFC3339Nano) {
		t.Fatalf(
			"latest HTTP completedAt = %q, want %q",
			latestHTTP.CompletedAt,
			persistedCompletedAt.UTC().Format(time.RFC3339Nano),
		)
	}

	assertStatusWithContentType(
		t,
		client,
		http.MethodPut,
		baseURL+"/internal/checks/"+claimPayload.CheckID+"/result",
		"application/json",
		resultBody,
		http.StatusNoContent,
	)

	assertProductionAvailability(t, client, baseURL, postPayload.ID, "available", "successful_response", claimPayload.CheckID, persistedCompletedAt)
	var duplicateCompletedAt time.Time
	if err := pool.QueryRow(
		ctx,
		"SELECT completed_at FROM monitoring.check_runs WHERE id = $1::uuid",
		claimPayload.CheckID,
	).Scan(&duplicateCompletedAt); err != nil {
		t.Fatalf("query duplicate CheckRun completed_at: %v", err)
	}
	if !duplicateCompletedAt.Equal(persistedCompletedAt) {
		t.Fatalf(
			"duplicate result changed completed_at from %v to %v",
			persistedCompletedAt,
			duplicateCompletedAt,
		)
	}
	assertStatusWithContentType(
		t,
		client,
		http.MethodPut,
		baseURL+"/internal/checks/"+claimPayload.CheckID+"/result",
		"application/json",
		`{"kind":"http_response","durationMs":124,"httpStatus":204}`,
		http.StatusConflict,
	)
	assertStatusWithContentType(
		t,
		client,
		http.MethodPut,
		baseURL+"/internal/checks/"+uuid.NewV7().String()+"/result",
		"application/json",
		`{"kind":"timeout","durationMs":10}`,
		http.StatusNotFound,
	)

	latePostResponse, err := client.Post(
		baseURL+"/monitors",
		"application/json",
		strings.NewReader(`{"targetUrl":"https://example.com/late-result"}`),
	)
	if err != nil {
		t.Fatalf("POST late Monitor error = %v", err)
	}
	lateMonitor := decodeMonitorPayload(t, latePostResponse)
	if latePostResponse.StatusCode != http.StatusCreated {
		t.Fatalf("POST late Monitor status = %d, want %d", latePostResponse.StatusCode, http.StatusCreated)
	}

	lateClaimResponse := doRequest(t, client, http.MethodPost, baseURL+"/internal/checks/claim", "", "")
	if lateClaimResponse.StatusCode != http.StatusOK {
		defer lateClaimResponse.Body.Close()
		body, _ := io.ReadAll(lateClaimResponse.Body)
		t.Fatalf("late claim status = %d, want %d; body=%s", lateClaimResponse.StatusCode, http.StatusOK, body)
	}
	lateClaim := decodeCheckWorkPayload(t, lateClaimResponse)
	if lateClaim.MonitorID != lateMonitor.ID {
		t.Fatalf("late claim monitorId = %q, want %q", lateClaim.MonitorID, lateMonitor.ID)
	}

	if _, err := pool.Exec(
		ctx,
		`
			UPDATE monitoring.check_runs
			SET deadline_at = issued_at + interval '1 microsecond'
			WHERE id = $1::uuid
		`,
		lateClaim.CheckID,
	); err != nil {
		t.Fatalf("force late CheckRun deadline: %v", err)
	}
	time.Sleep(2 * time.Millisecond)

	assertStatusWithContentType(
		t,
		client,
		http.MethodPut,
		baseURL+"/internal/checks/"+lateClaim.CheckID+"/result",
		"application/json",
		`{"kind":"timeout","durationMs":1}`,
		http.StatusConflict,
	)

	var (
		lateKind       string
		lateCompleted  time.Time
		lateDeadline   time.Time
		lateDurationMS *int64
	)
	if err := pool.QueryRow(
		ctx,
		`
			SELECT result_kind, completed_at, deadline_at, duration_ms
			FROM monitoring.check_runs
			WHERE id = $1::uuid
		`,
		lateClaim.CheckID,
	).Scan(&lateKind, &lateCompleted, &lateDeadline, &lateDurationMS); err != nil {
		t.Fatalf("query late CheckRun: %v", err)
	}
	if lateKind != "worker_timeout" {
		t.Fatalf("late result_kind = %q, want worker_timeout", lateKind)
	}
	if !lateCompleted.Equal(lateDeadline) {
		t.Fatalf("late completed_at = %v, want deadline_at %v", lateCompleted, lateDeadline)
	}
	if lateDurationMS != nil {
		t.Fatalf("late duration_ms = %v, want NULL", *lateDurationMS)
	}

	latestWorkerTimeoutResponse := doRequest(
		t,
		client,
		http.MethodGet,
		baseURL+"/monitors/"+lateMonitor.ID+"/latest-result",
		"",
		"",
	)
	if latestWorkerTimeoutResponse.StatusCode != http.StatusOK {
		defer latestWorkerTimeoutResponse.Body.Close()
		body, _ := io.ReadAll(latestWorkerTimeoutResponse.Body)
		t.Fatalf(
			"GET latest worker_timeout status = %d, want %d; body=%s",
			latestWorkerTimeoutResponse.StatusCode,
			http.StatusOK,
			body,
		)
	}
	latestWorkerTimeout := decodeLatestCheckResultPayload(
		t,
		latestWorkerTimeoutResponse,
		"checkId",
		"resultKind",
		"completedAt",
	)
	if latestWorkerTimeout.CheckID != lateClaim.CheckID {
		t.Fatalf(
			"latest worker_timeout checkId = %q, want %q",
			latestWorkerTimeout.CheckID,
			lateClaim.CheckID,
		)
	}
	if latestWorkerTimeout.ResultKind != "worker_timeout" {
		t.Fatalf(
			"latest worker_timeout resultKind = %q, want worker_timeout",
			latestWorkerTimeout.ResultKind,
		)
	}
	if latestWorkerTimeout.HTTPStatus != nil || latestWorkerTimeout.DurationMS != nil {
		t.Fatalf(
			"latest worker_timeout optional fields = status=%v duration=%v, want absent",
			latestWorkerTimeout.HTTPStatus,
			latestWorkerTimeout.DurationMS,
		)
	}
	if latestWorkerTimeout.CompletedAt != lateCompleted.UTC().Format(time.RFC3339Nano) {
		t.Fatalf(
			"latest worker_timeout completedAt = %q, want %q",
			latestWorkerTimeout.CompletedAt,
			lateCompleted.UTC().Format(time.RFC3339Nano),
		)
	}

	assertProductionAvailability(t, client, baseURL, lateMonitor.ID, "unknown", "execution_failure", lateClaim.CheckID, lateCompleted)

	// The target edit replaces one monitor's target on the same identity: the
	// response and the subsequent read expose the new target with the original
	// createdAt, recorded evidence is untouched, and invalid edits are rejected
	// with the creation-mirrored status codes.
	editResponse := doRequest(t, client, http.MethodPatch, baseURL+"/monitors/"+lateMonitor.ID, "application/json", `{"targetUrl":"https://example.com/edited-target"}`)
	editBody, _ := io.ReadAll(editResponse.Body)
	editResponse.Body.Close()
	if editResponse.StatusCode != http.StatusOK ||
		editResponse.Header.Get("Cache-Control") != "no-store" ||
		editResponse.Header.Get("Allow") != "" {
		t.Fatalf("target edit response = %d %v %s", editResponse.StatusCode, editResponse.Header, editBody)
	}
	var editedMonitor monitorPayload
	if err := json.Unmarshal(editBody, &editedMonitor); err != nil {
		t.Fatalf("decode edited monitor: %v", err)
	}
	if editedMonitor.ID != lateMonitor.ID ||
		editedMonitor.TargetURL != "https://example.com/edited-target" ||
		editedMonitor.CreatedAt != lateMonitor.CreatedAt {
		t.Fatalf("edited monitor = %s, want same identity and createdAt", editBody)
	}

	editedGet := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+lateMonitor.ID, "", "")
	editedGetBody, _ := io.ReadAll(editedGet.Body)
	editedGet.Body.Close()
	if editedGet.StatusCode != http.StatusOK {
		t.Fatalf("edited monitor read = %d %s", editedGet.StatusCode, editedGetBody)
	}
	var rereadMonitor monitorPayload
	if err := json.Unmarshal(editedGetBody, &rereadMonitor); err != nil {
		t.Fatalf("decode reread monitor: %v", err)
	}
	if rereadMonitor.TargetURL != "https://example.com/edited-target" || rereadMonitor.CreatedAt != lateMonitor.CreatedAt {
		t.Fatalf("reread monitor = %s, want edited target with unchanged createdAt", editedGetBody)
	}

	// The recorded evidence survives the edit unchanged.
	assertProductionAvailability(t, client, baseURL, lateMonitor.ID, "unknown", "execution_failure", lateClaim.CheckID, lateCompleted)

	assertStatusWithContentType(
		t,
		client,
		http.MethodPatch,
		baseURL+"/monitors/"+lateMonitor.ID,
		"application/json",
		`{"targetUrl":"not-a-url"}`,
		http.StatusUnprocessableEntity,
	)
	assertStatusWithContentType(
		t,
		client,
		http.MethodPatch,
		baseURL+"/monitors/"+lateMonitor.ID,
		"application/json",
		`{"targetUrl":"https://example.com/edited-target","extra":1}`,
		http.StatusUnprocessableEntity,
	)
	assertStatusWithContentType(
		t,
		client,
		http.MethodPatch,
		baseURL+"/monitors/"+lateMonitor.ID,
		"application/json",
		`{"targetUrl":"https://example.com/edited-target"`,
		http.StatusBadRequest,
	)
	assertStatusWithContentType(
		t,
		client,
		http.MethodPatch,
		baseURL+"/monitors/"+uuid.NewV7().String(),
		"application/json",
		`{"targetUrl":"https://example.com/edited-target"}`,
		http.StatusNotFound,
	)

	now := productionClock()
	for _, tc := range []struct {
		name, status, reason string
		completed            time.Time
		httpStatus           int
		rows                 int
	}{
		{"stale", "unknown", "stale_result", now.Add(-121 * time.Second), 200, 1},
		{"future", "unknown", "future_result", now.Add(time.Hour), 200, 1},
		{"http failure", "unavailable", "unexpected_http_status", now.Add(-5 * time.Second), 500, 3},
	} {
		monitor := decodeMonitorPayload(t, doRequest(t, client, http.MethodPost, baseURL+"/monitors", "application/json", `{"targetUrl":"https://availability.example/"}`))
		checkID := uuid.NewV7().String()
		for row := 0; row < tc.rows; row++ {
			rowID := checkID
			if row > 0 {
				rowID = uuid.NewV7().String()
			}
			completed := tc.completed.Add(-time.Duration(row) * time.Second)
			if _, err := pool.Exec(ctx, `INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES ($1::uuid,$2::uuid,$3,$4,$5,'http_response',$6,1)`, rowID, monitor.ID, completed.Add(-time.Second), completed.Add(time.Second), completed, tc.httpStatus); err != nil {
				t.Fatal(err)
			}
		}
		assertProductionAvailability(t, client, baseURL, monitor.ID, tc.status, tc.reason, checkID, tc.completed)
		if tc.name != "http failure" {
			continue
		}
		pendingID := uuid.NewV7().String()
		if _, err := pool.Exec(ctx, `INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at) VALUES ($1::uuid,$2::uuid,$3,$4)`, pendingID, monitor.ID, now.Add(-time.Second), now.Add(-time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		var before, after string
		snapshot := `SELECT json_agg(row_to_json(r) ORDER BY id)::text FROM monitoring.check_runs r WHERE monitor_id=$1::uuid`
		if err := pool.QueryRow(ctx, snapshot, monitor.ID).Scan(&before); err != nil {
			t.Fatal(err)
		}
		assertProductionAvailability(t, client, baseURL, monitor.ID, tc.status, tc.reason, checkID, tc.completed)
		if err := pool.QueryRow(ctx, snapshot, monitor.ID).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if before != after {
			t.Fatalf("availability GET mutated durable rows: %s -> %s", before, after)
		}
		raw := decodeLatestCheckResultPayload(t, doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+monitor.ID+"/latest-result", "", ""), "checkId", "resultKind", "httpStatus", "durationMs", "completedAt")
		newerID := uuid.NewV7().String()
		completed := now.Add(-2 * time.Second)
		if _, err := pool.Exec(ctx, `INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,duration_ms) VALUES ($1::uuid,$2::uuid,$3,$4,$5,'policy_rejected',0)`, newerID, monitor.ID, completed.Add(-time.Second), completed.Add(time.Second), completed); err != nil {
			t.Fatal(err)
		}
		assertProductionAvailability(t, client, baseURL, monitor.ID, "unknown", "policy_rejected", newerID, completed)
		if raw.CheckID != checkID || raw.CheckID == newerID {
			t.Fatal("separate reads must each identify their own evidence")
		}
	}
	if _, err := pool.Exec(
		ctx,
		"INSERT INTO public.goose_db_version (version_id, is_applied) VALUES (999, true)",
	); err != nil {
		t.Fatalf("insert incompatible migration metadata: %v", err)
	}
	assertStatus(t, client, http.MethodGet, baseURL+"/livez", "", http.StatusOK)
	// Successful readiness verdicts are cached briefly (see
	// migrations.CompatibilityChecker); poll until the incompatible verdict
	// is observed instead of asserting a single stale response.
	pollDeadline := time.Now().Add(8 * time.Second)
	for {
		response, err := client.Get(baseURL + "/readyz")
		if err != nil {
			t.Fatalf("GET /readyz while polling: %v", err)
		}
		status := response.StatusCode
		response.Body.Close()
		if status == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(pollDeadline) {
			t.Fatalf("GET /readyz status = %d, want 503 within polling deadline", status)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := pool.Exec(
		ctx,
		"DELETE FROM public.goose_db_version WHERE version_id = 999",
	); err != nil {
		t.Fatalf("remove incompatible migration metadata: %v", err)
	}
	assertStatus(t, client, http.MethodGet, baseURL+"/readyz", "", http.StatusOK)

	if err := sqlDB.Close(); err != nil {
		t.Fatalf("sqlDB.Close() error = %v", err)
	}
	sqlClosed = true
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping() after sqlDB.Close() error = %v; shared pool must remain open", err)
	}
}

func TestCompositionServesConfirmedAvailability(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("database.NewPool() error = %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping() error = %v", err)
	}

	publicHandler, internalHandler, readiness, sqlDB, err := composeMonitoring(pool, nil)
	if err != nil {
		t.Fatalf("composeMonitoring() error = %v", err)
	}
	product := testProductRouter(publicHandler, internalHandler)
	defer sqlDB.Close()

	provider, err := migrations.NewProvider(sqlDB)
	if err != nil {
		t.Fatalf("migrations.NewProvider() error = %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("provider.Up() error = %v", err)
	}

	server := httpserver.New("127.0.0.1:0", readiness, product)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	serveCtx, stopServer := context.WithCancel(context.Background())
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(serveCtx, listener) }()
	defer func() {
		stopServer()
		select {
		case err := <-serveResult:
			if err != nil {
				t.Errorf("server.Serve() shutdown error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("server.Serve() did not stop")
		}
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	baseURL := "http://" + listener.Addr().String()
	assertStatus(t, client, http.MethodGet, baseURL+"/readyz", "", http.StatusOK)

	type terminalSpec struct {
		kind string
		code int
	}
	insertSequence := func(monitorID string, latest time.Time, specs ...terminalSpec) string {
		latestID := ""
		for index, spec := range specs {
			checkID := uuid.NewV7().String()
			if index == 0 {
				latestID = checkID
			}
			completed := latest.Add(-time.Duration(index) * time.Second)
			var httpStatus *int
			var durationMS *int64
			switch spec.kind {
			case "http_response":
				code := spec.code
				httpStatus = &code
				duration := int64(1)
				durationMS = &duration
			case "worker_timeout":
			default:
				duration := int64(1)
				durationMS = &duration
			}
			if _, err := pool.Exec(ctx, `INSERT INTO monitoring.check_runs (id,monitor_id,issued_at,deadline_at,completed_at,result_kind,http_status,duration_ms) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8)`, checkID, monitorID, completed.Add(-time.Second), completed.Add(time.Second), completed, spec.kind, httpStatus, durationMS); err != nil {
				t.Fatal(err)
			}
		}
		return latestID
	}

	now := productionClock()
	for _, tc := range []struct {
		name, status, reason string
		specs                []terminalSpec
	}{
		{"awaiting confirmation", "unknown", "awaiting_confirmation", []terminalSpec{{"dns_error", 0}}},
		{"confirmed probe failure", "unavailable", "probe_failure", []terminalSpec{{"dns_error", 0}, {"dns_error", 0}, {"dns_error", 0}}},
		{"confirmed http failure", "unavailable", "unexpected_http_status", []terminalSpec{{"http_response", 500}, {"http_response", 500}, {"http_response", 500}}},
		{"recovering", "unavailable", "recovering", []terminalSpec{{"http_response", 204}, {"dns_error", 0}, {"dns_error", 0}, {"dns_error", 0}}},
		{"recovered", "available", "successful_response", []terminalSpec{{"http_response", 204}, {"http_response", 204}, {"dns_error", 0}, {"dns_error", 0}, {"dns_error", 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			monitor := decodeMonitorPayload(t, doRequest(t, client, http.MethodPost, baseURL+"/monitors", "application/json", `{"targetUrl":"https://confirmation.example/"}`))
			latest := now.Add(-time.Second)
			checkID := insertSequence(monitor.ID, latest, tc.specs...)
			assertProductionAvailability(t, client, baseURL, monitor.ID, tc.status, tc.reason, checkID, latest)
		})
	}
}

func assertProductionAvailability(t *testing.T, client *http.Client, baseURL, monitorID, status, reason, checkID string, completedAt time.Time) {
	t.Helper()
	response := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+monitorID+"/availability", "", "")
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("availability response: %d %v %s", response.StatusCode, response.Header, body)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Status, Reason string
		EvaluatedAt    time.Time
		Evidence       *struct {
			CheckID     string
			CompletedAt time.Time
		}
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	keys := 3
	if checkID != "" {
		keys = 4
	}
	if len(payload) != keys || payload["status"] == nil || payload["reason"] == nil || payload["evaluatedAt"] == nil || got.Status != status || got.Reason != reason || got.EvaluatedAt.IsZero() || got.EvaluatedAt.Location() != time.UTC {
		t.Fatalf("availability payload: %s", body)
	}
	if checkID == "" {
		if got.Evidence != nil || payload["evidence"] != nil {
			t.Fatal("no-result includes evidence")
		}
		return
	}
	var evidence map[string]json.RawMessage
	if err := json.Unmarshal(payload["evidence"], &evidence); err != nil {
		t.Fatal(err)
	}
	if len(evidence) != 2 || got.Evidence == nil || got.Evidence.CheckID != checkID || !got.Evidence.CompletedAt.Equal(completedAt) {
		t.Fatalf("availability evidence: %s", body)
	}
}

func doRequest(
	t *testing.T,
	client *http.Client,
	method string,
	url string,
	contentType string,
	body string,
) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s error = %v", method, url, err)
	}
	return response
}

func assertStatusWithContentType(
	t *testing.T,
	client *http.Client,
	method string,
	url string,
	contentType string,
	body string,
	want int,
) {
	t.Helper()
	response := doRequest(t, client, method, url, contentType, body)
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode != want {
		t.Fatalf("%s %s status = %d, want %d", method, url, response.StatusCode, want)
	}
}

func decodeCheckWorkPayload(t *testing.T, response *http.Response) checkWorkPayload {
	t.Helper()
	defer response.Body.Close()

	var payload checkWorkPayload
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode check work response: %v", err)
	}
	return payload
}

func decodeLatestCheckResultPayload(
	t *testing.T,
	response *http.Response,
	wantKeys ...string,
) latestCheckResultPayload {
	t.Helper()
	defer response.Body.Close()

	if got := response.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("latest-result Content-Type = %q, want application/json", got)
	}

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read latest-result response: %v", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode latest-result JSON object: %v; body=%q", err, body)
	}
	if len(raw) != len(wantKeys) {
		t.Fatalf("latest-result keys = %v, want exactly %v", raw, wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := raw[key]; !ok {
			t.Fatalf("latest-result missing key %q: %v", key, raw)
		}
	}

	var payload latestCheckResultPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode latest-result payload: %v", err)
	}
	return payload
}

func assertStatus(t *testing.T, client *http.Client, method, url, body string, want int) {
	t.Helper()
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s error = %v", method, url, err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode != want {
		t.Fatalf("%s %s status = %d, want %d", method, url, response.StatusCode, want)
	}
}

func decodeMonitorPayload(t *testing.T, response *http.Response) monitorPayload {
	t.Helper()
	defer response.Body.Close()

	var payload monitorPayload
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode monitor response: %v", err)
	}
	return payload
}

func TestCompositionServesIncidents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("database.NewPool() error = %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping() error = %v", err)
	}

	publicHandler, internalHandler, readiness, sqlDB, err := composeMonitoring(pool, nil)
	if err != nil {
		t.Fatalf("composeMonitoring() error = %v", err)
	}
	product := testProductRouter(publicHandler, internalHandler)
	defer sqlDB.Close()

	provider, err := migrations.NewProvider(sqlDB)
	if err != nil {
		t.Fatalf("migrations.NewProvider() error = %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("provider.Up() error = %v", err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE monitoring.monitors CASCADE`); err != nil {
		t.Fatalf("reset monitors: %v", err)
	}

	server := httpserver.New("127.0.0.1:0", readiness, product)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	serveCtx, stopServer := context.WithCancel(context.Background())
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(serveCtx, listener) }()
	defer func() {
		stopServer()
		select {
		case err := <-serveResult:
			if err != nil {
				t.Errorf("server.Serve() shutdown error = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("server.Serve() did not stop")
		}
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	baseURL := "http://" + listener.Addr().String()
	assertStatus(t, client, http.MethodGet, baseURL+"/readyz", "", http.StatusOK)

	monitor := decodeMonitorPayload(t, doRequest(t, client, http.MethodPost, baseURL+"/monitors", "application/json", `{"targetUrl":"https://incidents.example/"}`))

	// Drive one claim/submit cycle, then backdate the completed run so the
	// monitor stays due for the next cycle without waiting out the cadence.
	drive := func(resultBody string) string {
		t.Helper()
		claim := doRequest(t, client, http.MethodPost, baseURL+"/internal/checks/claim", "", "")
		if claim.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(claim.Body)
			claim.Body.Close()
			t.Fatalf("claim status = %d body = %s", claim.StatusCode, body)
		}
		work := decodeCheckWorkPayload(t, claim)
		if work.MonitorID != monitor.ID {
			t.Fatalf("claim monitor = %s, want %s", work.MonitorID, monitor.ID)
		}
		assertStatusWithContentType(t, client, http.MethodPut, baseURL+"/internal/checks/"+work.CheckID+"/result", "application/json", resultBody, http.StatusNoContent)
		if _, err := pool.Exec(ctx, `UPDATE monitoring.check_runs SET issued_at = issued_at - INTERVAL '120 seconds', deadline_at = deadline_at - INTERVAL '120 seconds', completed_at = completed_at - INTERVAL '120 seconds' WHERE id = $1::uuid`, work.CheckID); err != nil {
			t.Fatalf("backdate check run: %v", err)
		}
		return work.CheckID
	}

	readIncidents := func() struct {
		Items []struct {
			IncidentID        string  `json:"incidentId"`
			OpenedAt          string  `json:"openedAt"`
			ResolvedAt        *string `json:"resolvedAt"`
			OpeningReason     string  `json:"openingReason"`
			OpenedByCheckID   *string `json:"openedByCheckId"`
			ResolvedByCheckID *string `json:"resolvedByCheckId"`
		} `json:"items"`
		NextCursor *string `json:"nextCursor"`
	} {
		t.Helper()
		response := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+monitor.ID+"/incidents?limit=20", "", "")
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("incidents read = %d %v %s", response.StatusCode, response.Header, body)
		}
		var page struct {
			Items []struct {
				IncidentID        string  `json:"incidentId"`
				OpenedAt          string  `json:"openedAt"`
				ResolvedAt        *string `json:"resolvedAt"`
				OpeningReason     string  `json:"openingReason"`
				OpenedByCheckID   *string `json:"openedByCheckId"`
				ResolvedByCheckID *string `json:"resolvedByCheckId"`
			} `json:"items"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("decode incidents page: %v; body=%s", err, body)
		}
		return page
	}

	var thirdFailure string
	for index := 0; index < 3; index++ {
		thirdFailure = drive(`{"kind":"http_response","durationMs":10,"httpStatus":500}`)
	}
	openPage := readIncidents()
	if len(openPage.Items) != 1 || openPage.NextCursor != nil {
		t.Fatalf("open page items = %d nextCursor = %v", len(openPage.Items), openPage.NextCursor)
	}
	opened := openPage.Items[0]
	if opened.ResolvedAt != nil || opened.OpeningReason != "unexpected_http_status" || opened.OpenedByCheckID == nil || *opened.OpenedByCheckID != thirdFailure || opened.ResolvedByCheckID != nil {
		t.Fatalf("open incident = %+v", opened)
	}
	var failureStreak, successStreak int
	var rawOpenIncident *string
	if err := pool.QueryRow(ctx, `SELECT failure_streak, success_streak, open_incident_id::text FROM monitoring.incident_state WHERE monitor_id = $1::uuid`, monitor.ID).Scan(&failureStreak, &successStreak, &rawOpenIncident); err != nil {
		t.Fatalf("read incident state: %v", err)
	}
	if failureStreak != 3 || successStreak != 0 || rawOpenIncident == nil || *rawOpenIncident != opened.IncidentID {
		t.Fatalf("open state = (failure %d, success %d, open %v)", failureStreak, successStreak, rawOpenIncident)
	}

	var secondSuccess string
	for index := 0; index < 2; index++ {
		secondSuccess = drive(`{"kind":"http_response","durationMs":10,"httpStatus":200}`)
	}
	resolvedPage := readIncidents()
	if len(resolvedPage.Items) != 1 || resolvedPage.NextCursor != nil {
		t.Fatalf("resolved page items = %d nextCursor = %v", len(resolvedPage.Items), resolvedPage.NextCursor)
	}
	resolved := resolvedPage.Items[0]
	if resolved.IncidentID != opened.IncidentID || resolved.ResolvedAt == nil || resolved.OpeningReason != "unexpected_http_status" || resolved.OpenedByCheckID == nil || *resolved.OpenedByCheckID != thirdFailure || resolved.ResolvedByCheckID == nil || *resolved.ResolvedByCheckID != secondSuccess {
		t.Fatalf("resolved incident = %+v", resolved)
	}
	if err := pool.QueryRow(ctx, `SELECT failure_streak, success_streak, open_incident_id::text FROM monitoring.incident_state WHERE monitor_id = $1::uuid`, monitor.ID).Scan(&failureStreak, &successStreak, &rawOpenIncident); err != nil {
		t.Fatalf("read resolved incident state: %v", err)
	}
	if failureStreak != 0 || successStreak != 0 || rawOpenIncident != nil {
		t.Fatalf("resolved state = (failure %d, success %d, open %v)", failureStreak, successStreak, rawOpenIncident)
	}

	missing := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+uuid.NewV7().String()+"/incidents", "", "")
	missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound || missing.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unknown monitor incidents = %d %v", missing.StatusCode, missing.Header)
	}
	invalidCursor := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+monitor.ID+"/incidents?cursor="+strings.Repeat("A", 88), "", "")
	invalidCursor.Body.Close()
	if invalidCursor.StatusCode != http.StatusBadRequest || invalidCursor.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid cursor incidents = %d %v", invalidCursor.StatusCode, invalidCursor.Header)
	}
	methodResponse := doRequest(t, client, http.MethodPost, baseURL+"/monitors/"+monitor.ID+"/incidents", "", "")
	methodResponse.Body.Close()
	if methodResponse.StatusCode != http.StatusMethodNotAllowed || methodResponse.Header.Get("Allow") != http.MethodGet || methodResponse.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("incidents method = %d %v", methodResponse.StatusCode, methodResponse.Header)
	}

	// The availability read remains the separate evidence-derived assessment.
	availability := doRequest(t, client, http.MethodGet, baseURL+"/monitors/"+monitor.ID+"/availability", "", "")
	availabilityBody, _ := io.ReadAll(availability.Body)
	availability.Body.Close()
	if availability.StatusCode != http.StatusOK || availability.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("availability read = %d %v", availability.StatusCode, availability.Header)
	}
	var assessment struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(availabilityBody, &assessment); err != nil || assessment.Status == "" {
		t.Fatalf("availability assessment = %s err = %v", availabilityBody, err)
	}
}
