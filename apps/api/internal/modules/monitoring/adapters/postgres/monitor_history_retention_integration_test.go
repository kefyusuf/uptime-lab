//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

func insertRetentionRows(
	t *testing.T,
	pool *pgxpool.Pool,
	monitorID domain.MonitorID,
	count int,
	base time.Time,
) []domain.CheckID {
	t.Helper()
	ids := make([]domain.CheckID, 0, count)
	for index := 0; index < count; index++ {
		checkID := historyCheckID(t, index)
		ids = append(ids, checkID)
		completedAt := base.Add(time.Duration(index) * time.Second)
		insertTerminalRun(t, pool, checkID, monitorID, completedAt.Add(-20*time.Second), completedAt, "timeout", nil, int64Ptr(1))
	}
	return ids
}

func countTerminalRows(t *testing.T, pool *pgxpool.Pool, monitorID domain.MonitorID) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(
		context.Background(),
		"SELECT count(*) FROM monitoring.check_runs WHERE monitor_id = $1::uuid AND completed_at IS NOT NULL",
		monitorID.String(),
	).Scan(&count); err != nil {
		t.Fatalf("count terminal rows: %v", err)
	}
	return count
}

func claimForRetention(t *testing.T, repository *Repository, now time.Time, base time.Time) error {
	t.Helper()
	_, err := repository.ClaimDueCheck(context.Background(), ports.ClaimDueCheckInput{
		CheckID:   mustExecutionCheckID(t, "7d9b2eb0-52bb-4dd7-8934-c5ce30d5c801"),
		Now:       now,
		DueBefore: base,
		Deadline:  now.Add(20 * time.Second),
	})
	return err
}

// completeForRetention drives retention through the completion write path:
// completing one pending run for the Monitor prunes that Monitor's terminal
// window inside the completion transaction.
func completeForRetention(
	t *testing.T,
	pool *pgxpool.Pool,
	repository *Repository,
	monitorID domain.MonitorID,
	checkID domain.CheckID,
	at time.Time,
	result domain.CheckResult,
) {
	t.Helper()
	completePendingOutcome(t, pool, repository, monitorID, checkID, incidentFixtureCandidateID(t, 900), at, result)
}

func TestRetentionConvergesToFiftyNewest(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd501")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	ids := insertRetentionRows(t, pool, monitorID, 55, base)

	// Retention runs inside CompleteCheck for this Monitor. Completing an
	// older-than-window run prunes the five oldest rows and itself.
	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 300), base.Add(-time.Minute), incidentFailureResult(t))

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}
	for _, removed := range ids[:5] {
		var exists bool
		if err := pool.QueryRow(
			context.Background(),
			"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
			removed.String(),
		).Scan(&exists); err != nil {
			t.Fatalf("query removed row: %v", err)
		}
		if exists {
			t.Fatalf("oldest row %s survived retention", removed)
		}
	}
	for _, kept := range ids[5:] {
		var exists bool
		if err := pool.QueryRow(
			context.Background(),
			"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
			kept.String(),
		).Scan(&exists); err != nil {
			t.Fatalf("query kept row: %v", err)
		}
		if !exists {
			t.Fatalf("kept row %s was removed", kept)
		}
	}
}

func TestRetentionPrunesAfterCompletionKeepingNewest(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 10, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd502")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention-pending", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, monitorID, 55, base)
	pending := historyCheckID(t, 90)
	insertPendingRun(t, pool, pending, monitorID, now.Add(-5*time.Second), now.Add(15*time.Second))

	// Completing the pending run terminalizes it as the newest row; the
	// retention prune inside the same transaction keeps it (rank 1) while
	// removing the six oldest terminal rows. Pending rows are structurally
	// immune: the prune only ranks completed_at IS NOT NULL rows.
	if err := repository.CompleteCheck(context.Background(), ports.CompleteCheckInput{
		CheckID:     pending,
		CompletedAt: now,
		Result:      incidentFailureResult(t),
		IncidentID:  incidentFixtureCandidateID(t, 900),
	}); err != nil {
		t.Fatalf("CompleteCheck() error = %v", err)
	}

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}
	var completedExists bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid AND completed_at IS NOT NULL)",
		pending.String(),
	).Scan(&completedExists); err != nil {
		t.Fatalf("query completed row: %v", err)
	}
	if !completedExists {
		t.Fatal("newest terminal row did not survive retention")
	}
}

func TestRetentionTerminalizesExpiredPendingThenRetains(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 20, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd503")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention-expired", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, monitorID, 54, base)
	expired := historyCheckID(t, 91)
	insertPendingRun(t, pool, expired, monitorID, now.Add(-40*time.Second), now.Add(-10*time.Second))

	// Claim reconciliation terminalizes the expired pending run first; the
	// following completion then prunes the window (its own older row is
	// pruned first, leaving the reconciled row as the newest-kept row).
	if err := claimForRetention(t, repository, now, base); !errors.Is(err, ports.ErrNoDueCheck) {
		t.Fatalf("ClaimDueCheck() error = %v, want ErrNoDueCheck", err)
	}
	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 301), base.Add(-time.Minute), incidentFailureResult(t))

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after reconciliation and retention = %d, want 50", got)
	}
	var expiredExists bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
		expired.String(),
	).Scan(&expiredExists); err != nil {
		t.Fatalf("query expired row: %v", err)
	}
	if !expiredExists {
		t.Fatal("terminalized expired row should survive as the newest terminal row (rank 1)")
	}
	var oldestBaseGone bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT NOT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
		mustExecutionCheckID(t, "7d9b2eb0-52bb-4dd7-8934-c5ce30d5c000").String(),
	).Scan(&oldestBaseGone); err != nil {
		t.Fatalf("query oldest base row: %v", err)
	}
	if !oldestBaseGone {
		t.Fatal("oldest base row should have been removed by retention")
	}
}

func TestRetentionPartitionedByMonitor(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 30, 0, 0, time.UTC)
	overCap := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd504")
	underCap := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd505")
	insertExecutionMonitor(t, pool, overCap, "https://example.com/retention-over", now.Add(-2*time.Hour))
	insertExecutionMonitor(t, pool, underCap, "https://example.com/retention-under", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, overCap, 55, base)
	underCapIDs := make([]domain.CheckID, 0, 2)
	for index := 0; index < 2; index++ {
		checkID := historyCheckID(t, 200+index)
		underCapIDs = append(underCapIDs, checkID)
		insertTerminalRun(t, pool, checkID, underCap, base.Add(-20*time.Second), base.Add(time.Duration(index)*time.Second), "timeout", nil, int64Ptr(1))
	}

	completeForRetention(t, pool, repository, overCap, historyCheckID(t, 302), base.Add(-time.Minute), incidentFailureResult(t))

	if got := countTerminalRows(t, pool, overCap); got != 50 {
		t.Fatalf("over-cap Monitor rows = %d, want 50", got)
	}
	entries, err := repository.Page(context.Background(), underCap, nil, 50)
	if err != nil {
		t.Fatalf("under-cap Page() error = %v", err)
	}
	assertHistoryOrder(t, entries, []domain.CheckID{underCapIDs[1], underCapIDs[0]})
}

func TestRetentionNeverRemovesLatestTerminalRow(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 40, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd506")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention-latest", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, monitorID, 50, base)

	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 303), base.Add(-time.Minute), incidentFailureResult(t))

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows = %d, want 50", got)
	}
	latest := historyCheckID(t, 49)
	var exists bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
		latest.String(),
	).Scan(&exists); err != nil {
		t.Fatalf("query latest row: %v", err)
	}
	if !exists {
		t.Fatal("latest terminal row was removed")
	}
}

func TestRetentionTieBreaksEqualCompletionInstants(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 12, 50, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd507")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention-ties", now.Add(-2*time.Hour))
	instant := now.Add(-30 * time.Minute)
	ids := make([]domain.CheckID, 0, 55)
	for index := 0; index < 55; index++ {
		checkID := historyCheckID(t, index)
		ids = append(ids, checkID)
		insertTerminalRun(t, pool, checkID, monitorID, instant.Add(-time.Duration(index+1)*time.Minute), instant, "timeout", nil, int64Ptr(1))
	}

	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 304), instant.Add(-time.Minute), incidentFailureResult(t))

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}
	for _, removedID := range ids[:5] {
		var exists bool
		if err := pool.QueryRow(
			context.Background(),
			"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
			removedID.String(),
		).Scan(&exists); err != nil {
			t.Fatalf("query removed row: %v", err)
		}
		if exists {
			t.Fatalf("lexically smallest tied row %s survived", removedID)
		}
	}
	for _, keptID := range ids[5:] {
		var exists bool
		if err := pool.QueryRow(
			context.Background(),
			"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
			keptID.String(),
		).Scan(&exists); err != nil {
			t.Fatalf("query kept row: %v", err)
		}
		if !exists {
			t.Fatalf("tied kept row %s was removed", keptID)
		}
	}
}

func TestRetentionRacingCompletionResolvesWithoutDeadlock(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 13, 0, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd508")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/retention-race", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, monitorID, 55, base)
	parked := historyCheckID(t, 0)

	held, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin parking transaction: %v", err)
	}
	if _, err := held.Exec(
		context.Background(),
		"SELECT id FROM monitoring.check_runs WHERE id = $1::uuid FOR UPDATE",
		parked.String(),
	); err != nil {
		t.Fatalf("park over-cap row lock: %v", err)
	}

	// Retention now runs inside CompleteCheck: completing a new pending run
	// prunes this Monitor's window and blocks on the parked over-cap row
	// until the holder releases it. Lock ordering (new row, incident fold,
	// retention delete) must resolve without deadlock after release.
	pending := historyCheckID(t, 305)
	insertPendingRun(t, pool, pending, monitorID, base.Add(-2*time.Minute), base.Add(10*time.Minute))
	result, buildErr := domain.NewCheckFailureResult(domain.CheckResultTimeout, 1)
	if buildErr != nil {
		t.Fatalf("build result: %v", buildErr)
	}
	completions := make(chan error, 1)
	go func() {
		completions <- repository.CompleteCheck(context.Background(), ports.CompleteCheckInput{
			CheckID:     pending,
			CompletedAt: base.Add(-time.Minute),
			Result:      result,
			IncidentID:  incidentFixtureCandidateID(t, 900),
		})
	}()
	waitForTransactionLockWait(t, pool)

	if err := held.Commit(context.Background()); err != nil {
		t.Fatalf("release parked lock: %v", err)
	}

	select {
	case err := <-completions:
		if err != nil {
			t.Fatalf("racing CompleteCheck() error = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("racing CompleteCheck() did not finish after release")
	}

	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}
	var parkedGone bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT NOT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
		parked.String(),
	).Scan(&parkedGone); err != nil {
		t.Fatalf("query parked row: %v", err)
	}
	if !parkedGone {
		t.Fatal("parked over-cap row survived retention")
	}
}

func TestIncidentConfirmationUnboundedByRetention(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 13, 10, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd60d")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/incident-unbounded", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	insertRetentionRows(t, pool, monitorID, 55, base)
	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 306), base.Add(-time.Minute), incidentFailureResult(t))
	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}
	// The first two confirming failures live only in the durable streak; their
	// CheckRun evidence was never retained, so confirmation cannot depend on rows.
	// (Upsert because the retention completion above already created the state row.)
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO monitoring.incident_state (monitor_id, failure_streak, success_streak, open_incident_id)
		 VALUES ($1::uuid, 2, 0, NULL)
		 ON CONFLICT (monitor_id) DO UPDATE SET failure_streak = 2, success_streak = 0, open_incident_id = NULL`,
		monitorID.String()); err != nil {
		t.Fatalf("seed incident state: %v", err)
	}
	assertIncidentState(t, pool, monitorID, 2, 0, nil)

	openCandidate := incidentFixtureCandidateID(t, 70)
	openCheckID := incidentFixtureCheckID(t, 70)
	completePendingOutcome(t, pool, repository, monitorID, openCheckID, openCandidate, now, incidentFailureResult(t))
	assertIncidentState(t, pool, monitorID, 3, 0, &openCandidate)
	if got := countOpenIncidents(t, pool, monitorID); got != 1 {
		t.Fatalf("open incidents = %d, want 1", got)
	}
	assertIncidentWindow(t, pool, openCandidate, monitorID, now, nil, "unexpected_http_status", &openCheckID, nil)

	completePendingOutcome(t, pool, repository, monitorID, incidentFixtureCheckID(t, 71), incidentFixtureCandidateID(t, 71), now.Add(time.Minute), incidentSuccessResult(t))
	assertIncidentState(t, pool, monitorID, 0, 1, &openCandidate)

	resolveCheckID := incidentFixtureCheckID(t, 72)
	resolveAt := now.Add(2 * time.Minute)
	completePendingOutcome(t, pool, repository, monitorID, resolveCheckID, incidentFixtureCandidateID(t, 72), resolveAt, incidentSuccessResult(t))
	assertIncidentState(t, pool, monitorID, 0, 0, nil)
	if got := countOpenIncidents(t, pool, monitorID); got != 0 {
		t.Fatalf("open incidents after recovery = %d, want 0", got)
	}
	assertIncidentWindow(t, pool, openCandidate, monitorID, now, &resolveAt, "unexpected_http_status", &openCheckID, &resolveCheckID)
}

func TestEvidenceLinkSetNullOnRetention(t *testing.T) {
	pool := openIntegrationPool(t)
	resetMonitors(t, pool)
	repository := NewRepository(pool)

	now := time.Date(2026, 11, 7, 13, 20, 0, 0, time.UTC)
	monitorID := mustMonitorID(t, "018f22d3-1d6a-7cc0-a37b-46fc3fafd60c")
	insertExecutionMonitor(t, pool, monitorID, "https://example.com/incident-evidence", now.Add(-2*time.Hour))
	base := now.Add(-time.Hour)
	openCandidate, openCheckID, openedAt := openIncidentViaFailures(t, pool, repository, monitorID, base.Add(-10*time.Minute), 0)
	assertIncidentState(t, pool, monitorID, 3, 0, &openCandidate)
	insertRetentionRows(t, pool, monitorID, 55, base)

	// Retention runs on completion; a success completion advances the fold
	// to (0,1,open) while pruning the window (evidence row included).
	completeForRetention(t, pool, repository, monitorID, historyCheckID(t, 307), base.Add(-time.Minute), incidentSuccessResult(t))
	if got := countTerminalRows(t, pool, monitorID); got != 50 {
		t.Fatalf("terminal rows after retention = %d, want 50", got)
	}

	var evidenceExists bool
	if err := pool.QueryRow(
		context.Background(),
		"SELECT EXISTS (SELECT 1 FROM monitoring.check_runs WHERE id = $1::uuid)",
		openCheckID.String(),
	).Scan(&evidenceExists); err != nil {
		t.Fatalf("query opening evidence row: %v", err)
	}
	if evidenceExists {
		t.Fatal("opening evidence row survived retention; it is the oldest terminal row")
	}
	assertIncidentState(t, pool, monitorID, 0, 1, &openCandidate)
	if got := countOpenIncidents(t, pool, monitorID); got != 1 {
		t.Fatalf("open incidents after evidence retention = %d, want 1", got)
	}
	assertIncidentWindow(t, pool, openCandidate, monitorID, openedAt, nil, "unexpected_http_status", nil, nil)
}
