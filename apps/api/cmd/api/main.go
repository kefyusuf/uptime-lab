package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	identitymodule "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity"
	identityhttp "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/adapters/http"
	identitypostgres "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/adapters/postgres"
	identityapp "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/application"
	identitydomain "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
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

	internalTLSConfig, err := runtimeConfig.InternalTLSConfig()
	if err != nil {
		logger.Error(
			"internal TLS configuration failed",
			"event", "startup_failed",
			"stage", "config",
			"error", err,
		)
		return 1
	}

	identityRepository := identitypostgres.NewRepository(pool)
	identityModule := identitymodule.NewModule(identityRepository, identityRepository, productionClock, newUserID, runtimeConfig.BootstrapAdminUsername, runtimeConfig.BootstrapAdminPassword)
	if runtimeConfig.BootstrapAdminUsername != "" {
		// Bootstrap is tolerant of the pre-migration startup window: the
		// canonical flow starts the API before applying migrations, so a
		// missing identity schema must not kill the process. The failure is
		// logged loudly and retried on the next startup; login stays
		// fail-closed (no users can authenticate) until it succeeds.
		created, err := identityModule.BootstrapAdmin.Execute(ctx, runtimeConfig.BootstrapAdminUsername, runtimeConfig.BootstrapAdminPassword)
		if err != nil {
			logger.Error(
				"bootstrap admin failed; identity login unavailable until a restart succeeds",
				"event", "identity_bootstrap_failed",
				"error", err,
			)
		} else if created {
			logger.Info("bootstrap admin created", "event", "identity_bootstrap_admin_created")
		}
	}
	identityHandler := identityhttp.NewHandler(
		identityModule.Login,
		identityModule.Logout,
		identityModule.CreateUser,
		identityModule.ListUsers,
		identityModule.SetUserRole,
		identityModule.SetUserDisabled,
		identityModule.DeleteUser,
		productionClock,
		runtimeConfig.SessionCookieSecure,
	)
	identityHandler.SetLogger(logger)
	publicHandler = dispatchIdentity(publicHandler, identityHandler)

	publicOptions := httpserver.Options{
		Logger:        logger,
		Metrics:       metrics,
		RateLimit:     httpserver.NewRateLimiter(120, 60),
		Authenticator: requestAuthenticator(runtimeConfig.PublicAuthToken, identityModule.ValidateSession),
	}
	internalOptions := httpserver.Options{
		Logger:        logger,
		Metrics:       metrics,
		RateLimit:     httpserver.NewRateLimiter(120, 60),
		Authenticator: machineAuthenticator(runtimeConfig.InternalAuthToken),
		TLSConfig:     internalTLSConfig,
	}
	publicServer := httpserver.NewWithOptions(runtimeConfig.HTTPAddr, readiness, publicHandler, publicOptions)
	internalServer := httpserver.NewWithOptions(
		runtimeConfig.InternalHTTPAddr,
		nil,
		internalHandler,
		internalOptions,
	)

	logger.Info(
		"HTTP servers starting",
		"event", "startup",
		"http_addr", runtimeConfig.HTTPAddr,
		"internal_http_addr", runtimeConfig.InternalHTTPAddr,
		"public_auth", runtimeConfig.PublicAuthToken != "",
		"internal_tls", internalTLSConfig != nil,
		"internal_mtls", runtimeConfig.InternalTLSClientCAFile != "",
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

func composeMonitoring(pool *pgxpool.Pool, logger *slog.Logger) (http.Handler, http.Handler, *migrations.CompatibilityChecker, *sql.DB, error) {
	migrationDB := stdlib.OpenDBFromPool(pool)
	readiness, err := migrations.NewCompatibilityChecker(migrationDB)
	if err != nil {
		_ = migrationDB.Close()
		return nil, nil, nil, nil, fmt.Errorf("construct schema compatibility checker: %w", err)
	}

	repository := monitoringpostgres.NewRepository(pool)
	publicModule := monitoring.NewModuleWithSystemStatus(repository, repository, repository, newMonitorID, productionClock, repository, repository, repository, repository, repository, repository, readiness)
	executionModule := monitoring.NewExecutionModule(repository, newCheckID, newIncidentID, productionClock)

	publicHandler := monitoringhttp.NewHandlerWithSystemStatus(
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
		publicModule.ListOpenIncidents,
		publicModule.GetSystemStatus,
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

func newUserID() (identitydomain.UserID, error) {
	id := uuid.NewV7()
	return identitydomain.ParseUserID(id.String())
}

// dispatchIdentity routes identity surfaces (/auth/*, /admin/users*) to the
// identity adapter and everything else to the monitoring adapter. Both sit
// behind the same platform authenticator on the public listener.
func dispatchIdentity(monitoringHandler, identityHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasPrefix(request.URL.Path, "/auth/") || request.URL.Path == "/admin/users" || strings.HasPrefix(request.URL.Path, "/admin/users/") {
			identityHandler.ServeHTTP(writer, request)
			return
		}
		monitoringHandler.ServeHTTP(writer, request)
	})
}

// machineAuthenticator resolves the shared bearer credential to an
// admin-equivalent machine identity. An empty token disables authentication
// (loopback-only guardrail, enforced by configuration).
func machineAuthenticator(token string) httpserver.Authenticator {
	if token == "" {
		return nil
	}
	expected := []byte("Bearer " + token)
	return func(request *http.Request) (identitydomain.Identity, bool) {
		if subtle.ConstantTimeCompare([]byte(request.Header.Get("Authorization")), expected) != 1 {
			return identitydomain.Identity{}, false
		}
		return identitydomain.Identity{UserID: "machine:shared-token", Username: "shared-token", Role: identitydomain.RoleAdmin}, true
	}
}

// requestAuthenticator resolves browser sessions first (a presented cookie
// must validate — no bearer fallback), then the shared machine bearer token.
func requestAuthenticator(publicToken string, validate identityapp.ValidateSession) httpserver.Authenticator {
	machine := machineAuthenticator(publicToken)
	return func(request *http.Request) (identitydomain.Identity, bool) {
		if cookie, err := request.Cookie(identitydomain.SessionCookieName); err == nil && cookie.Value != "" {
			identity, err := validate.Execute(request.Context(), cookie.Value)
			if err != nil {
				return identitydomain.Identity{}, false
			}
			return identitydomain.Identity{
				UserID:   identity.UserID().String(),
				Username: identity.Username(),
				Role:     identity.Role(),
			}, true
		}
		if machine == nil {
			return identitydomain.Identity{}, false
		}
		return machine(request)
	}
}
