package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring"
	checkerhttp "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/adapters/checkerhttp"
	monitoringhttp "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/adapters/http"
	monitoringpostgres "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/adapters/postgres"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/config"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/database"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/httpserver"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/platform/observability"
	"github.com/kefyusuf/uptime-lab/apps/api/migrations"
)

func main() {
	os.Exit(run())
}

func run() int {
	bootstrapLogger := observability.NewLogger(os.Stderr, slog.LevelInfo, "runtime")

	runtimeConfig, err := config.Load()
	if err != nil {
		bootstrapLogger.Error(
			"invalid runtime configuration",
			"event", "startup_failed",
			"stage", "config",
			"error", err,
		)
		return 1
	}

	logger := observability.NewLogger(os.Stderr, runtimeConfig.LogLevel, "runtime")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx)
	if err != nil {
		logger.Error(
			"database pool configuration failed",
			"event", "startup_failed",
			"stage", "database",
			"error_label", startupErrorLabel(err),
		)
		return 1
	}
	defer pool.Close()

	publicHandler, internalHandler, readiness, migrationDB, err := composeMonitoring(pool, logger)
	if err != nil {
		logger.Error(
			"monitoring runtime composition failed",
			"event", "startup_failed",
			"stage", "monitoring",
			"error_label", startupErrorLabel(err),
		)
		return 1
	}
	defer migrationDB.Close()

	metrics := httpserver.NewMetrics()
	metrics.SetPoolStatsFunc(func() httpserver.PoolStats {
		stats := pool.Stat()
		return httpserver.PoolStats{
			MaxConns:      stats.MaxConns(),
			TotalConns:    stats.TotalConns(),
			AcquiredConns: stats.AcquiredConns(),
			IdleConns:     stats.IdleConns(),
		}
	})
	options := httpserver.Options{
		Logger:    logger,
		Metrics:   metrics,
		RateLimit: httpserver.NewRateLimiter(120, 60),
	}
	publicServer := httpserver.NewWithOptions(runtimeConfig.HTTPAddr, readiness, publicHandler, options)
	internalServer := httpserver.NewWithOptions(
		runtimeConfig.InternalHTTPAddr,
		nil,
		internalAuth(runtimeConfig.InternalAuthToken, internalHandler),
		options,
	)

	logger.Info(
		"HTTP servers starting",
		"event", "startup",
		"http_addr", runtimeConfig.HTTPAddr,
		"internal_http_addr", runtimeConfig.InternalHTTPAddr,
	)

	if err := runServers(ctx, publicServer, internalServer); err != nil {
		logger.Error(
			"HTTP server failed",
			"event", "server_failed",
			"error", err,
		)
		return 1
	}

	logger.Info(
		"HTTP server stopped",
		"event", "shutdown_complete",
	)
	return 0
}

// startupErrorLabel reduces err to concrete error types only; messages from
// drivers can embed connection details, so they stay out of startup logs.
func startupErrorLabel(err error) string {
	if err == nil {
		return "none"
	}
	current := err
	for depth := 0; depth < 3 && current != nil; depth++ {
		label := fmt.Sprintf("%T", current)
		if label != "*fmt.wrapError" {
			return label
		}
		current = errors.Unwrap(current)
	}
	return "error"
}

// runServers runs every server on the shared context and returns the first
// failure after all servers have stopped.
func runServers(ctx context.Context, servers ...*httpserver.Server) error {
	results := make(chan error, len(servers))
	for _, server := range servers {
		go func(server *httpserver.Server) {
			results <- server.Run(ctx)
		}(server)
	}
	var firstErr error
	for range servers {
		if err := <-results; err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// internalAuth requires a constant-time-matched bearer token when one is
// configured. With no token the internal listener is loopback-bound by
// configuration guardrail and requests pass through.
func internalAuth(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		presented := []byte(request.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(presented, expected) != 1 {
			writer.Header().Set("WWW-Authenticate", "Bearer")
			writeInternalProblem(writer, http.StatusUnauthorized, "The checker credentials are invalid.")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func writeInternalProblem(writer http.ResponseWriter, status int, detail string) {
	payload, err := json.Marshal(struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Status int    `json:"status"`
		Detail string `json:"detail"`
	}{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
	})
	if err != nil {
		writer.WriteHeader(http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/problem+json")
	writer.WriteHeader(status)
	_, _ = writer.Write(payload)
}

func composeMonitoring(pool *pgxpool.Pool, logger *slog.Logger) (http.Handler, http.Handler, *migrations.CompatibilityChecker, *sql.DB, error) {
	migrationDB := stdlib.OpenDBFromPool(pool)
	readiness, err := migrations.NewCompatibilityChecker(migrationDB)
	if err != nil {
		_ = migrationDB.Close()
		return nil, nil, nil, nil, fmt.Errorf("construct schema compatibility checker: %w", err)
	}

	repository := monitoringpostgres.NewRepository(pool)
	publicModule := monitoring.NewModuleWithIncidents(repository, repository, repository, newMonitorID, productionClock, repository, repository, repository, repository, repository)
	executionModule := monitoring.NewExecutionModule(repository, newCheckID, newIncidentID, productionClock)

	publicHandler := monitoringhttp.NewHandlerWithIncidents(
		publicModule.RegisterMonitor,
		publicModule.GetMonitor,
		publicModule.GetLatestCheckResult,
		publicModule.GetMonitorAvailability,
		publicModule.ListMonitors,
		publicModule.GetMonitorScheduling,
		publicModule.SetMonitorScheduling,
		publicModule.DeleteMonitor,
		publicModule.GetMonitorHistory,
		publicModule.EditMonitorTarget,
		publicModule.GetMonitorIncidents,
	)
	internalHandler := checkerhttp.NewHandler(
		executionModule.ClaimDueCheck,
		executionModule.SubmitCheckResult,
	)
	publicHandler.SetLogger(logger)
	internalHandler.SetLogger(logger)

	return publicHandler, internalHandler, readiness, migrationDB, nil
}

func newMonitorID() (domain.MonitorID, error) {
	return domain.NewMonitorID(uuid.NewV7())
}

func newCheckID() (domain.CheckID, error) {
	return domain.NewCheckID(uuid.NewV7())
}

func newIncidentID() (domain.IncidentID, error) {
	return domain.NewIncidentID(uuid.NewV7())
}

func productionClock() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
