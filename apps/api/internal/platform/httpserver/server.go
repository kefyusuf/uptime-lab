package httpserver

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	identitydomain "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
)

const (
	defaultReadinessTimeout = 2 * time.Second
	defaultShutdownTimeout  = 10 * time.Second
	readHeaderTimeout       = 5 * time.Second
	readTimeout             = 10 * time.Second
	writeTimeout            = 10 * time.Second
	idleTimeout             = 60 * time.Second
	maxHeaderBytes          = 1 << 20
)

// ReadinessChecker is the generic capability required by /readyz.
type ReadinessChecker interface {
	Check(context.Context) error
}

// Authenticator resolves a request to an authenticated identity. Returning
// ok=false rejects the request with a generic 401. Resolved identities with
// the viewer role are read-only: mutating methods are rejected with 403 by
// the platform middleware before dispatch.
type Authenticator func(*http.Request) (identitydomain.Identity, bool)

// Options carries optional platform middlewareconfiguration. A nil Logger
// disables access logging and panic-cause logging; a nil Metrics disables
// /metrics and RED recording; a nil RateLimit disables rate limiting.
// A non-nil Authenticator requires an authenticated identity on every route
// except the liveness/readiness probes; a non-nil TLSConfig makes Serve
// wrap its listener in TLS.
type Options struct {
	Logger        *slog.Logger
	Metrics       *Metrics
	RateLimit     *RateLimiter
	Authenticator Authenticator
	TLSConfig     *tls.Config
}

// RateLimiter is a per-client token bucket for mutating requests.
type RateLimiter struct {
	mu              sync.Mutex
	burst           float64
	refillPerSecond float64
	buckets         map[string]*tokenBucket
}

// tokenBucket tracks one client's allowance.
type tokenBucket struct {
	tokens  float64
	updated time.Time
}

// NewRateLimiter constructs a token bucket limiter.
func NewRateLimiter(burst, refillPerSecond float64) *RateLimiter {
	return &RateLimiter{
		burst:           burst,
		refillPerSecond: refillPerSecond,
		buckets:         make(map[string]*tokenBucket),
	}
}

func (limiter *RateLimiter) allow(client string) bool {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	if len(limiter.buckets) > 8192 {
		if _, exists := limiter.buckets[client]; !exists {
			limiter.buckets = make(map[string]*tokenBucket)
		}
	}
	now := time.Now()
	bucket := limiter.buckets[client]
	if bucket == nil {
		bucket = &tokenBucket{tokens: limiter.burst, updated: now}
		limiter.buckets[client] = bucket
	}
	bucket.tokens += now.Sub(bucket.updated).Seconds() * limiter.refillPerSecond
	if bucket.tokens > limiter.burst {
		bucket.tokens = limiter.burst
	}
	bucket.updated = now
	if bucket.tokens < 1 {
		return false
	}
	bucket.tokens--
	return true
}

// Server exposes platform-owned operational health and delegates product traffic.
type Server struct {
	httpServer       *http.Server
	readiness        ReadinessChecker
	readinessTimeout time.Duration
	shutdownTimeout  time.Duration
	logger           *slog.Logger
	metrics          *Metrics
	rateLimit        *RateLimiter
	authenticator    Authenticator
}

// New constructs the HTTP server with platform operational routes taking precedence over product traffic.
func New(addr string, readiness ReadinessChecker, product http.Handler) *Server {
	return NewWithOptions(addr, readiness, product, Options{})
}

// NewWithOptions constructs the HTTP server with platform middleware applied:
// request correlation, nosniff, optional rate limiting, panic recovery,
// structured access logging, and RED metrics.
func NewWithOptions(addr string, readiness ReadinessChecker, product http.Handler, options Options) *Server {
	server := &Server{
		readiness:        readiness,
		readinessTimeout: defaultReadinessTimeout,
		shutdownTimeout:  defaultShutdownTimeout,
		logger:           options.Logger,
		metrics:          options.Metrics,
		rateLimit:        options.RateLimit,
		authenticator:    options.Authenticator,
	}

	if product == nil {
		product = http.NotFoundHandler()
	}

	// Delegate original product paths without ServeMux's canonical redirects.
	dispatch := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/livez":
			server.handleLivez(writer, request)
		case "/readyz":
			server.handleReadyz(writer, request)
		case "/metrics":
			if server.metrics != nil {
				server.handleMetrics(writer, request)
				return
			}
			product.ServeHTTP(writer, request)
		default:
			product.ServeHTTP(writer, request)
		}
	})

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           server.wrap(dispatch),
		TLSConfig:         options.TLSConfig,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	if options.Logger != nil {
		httpServer.ErrorLog = slog.NewLogLogger(options.Logger.Handler(), slog.LevelError)
	}
	server.httpServer = httpServer

	return server
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.wroteHeader = true
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *statusRecorder) Write(payload []byte) (int, error) {
	if !recorder.wroteHeader {
		recorder.WriteHeader(http.StatusOK)
	}
	return recorder.ResponseWriter.Write(payload)
}

func (server *Server) handleMetrics(writer http.ResponseWriter, request *http.Request) {
	if !allowGET(writer, request) {
		return
	}
	writer.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	writer.WriteHeader(http.StatusOK)
	server.metrics.Render(writer)
}

// wrap applies request correlation, nosniff, rate limiting, panic recovery,
// metrics recording, and structured access logging around dispatch.
func (server *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestID := requestID(request)
		writer.Header().Set("X-Request-Id", requestID)
		writer.Header().Set("X-Content-Type-Options", "nosniff")

		route := routeClass(request.URL.Path)
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		started := time.Now()

		if server.authenticator != nil && !authExemptPath(request.URL.Path) {
			identity, ok := server.authenticator(request)
			if !ok {
				writer.Header().Set("WWW-Authenticate", "Bearer")
				writePlatformProblem(writer, http.StatusUnauthorized, "The credentials are invalid.")
				recorder.status = http.StatusUnauthorized
				server.record(request, route, requestID, recorder.status, time.Since(started))
				return
			}
			if identity.Role == identitydomain.RoleViewer && isMutatingMethod(request.Method) {
				writePlatformProblem(writer, http.StatusForbidden, "The viewer role is read-only.")
				recorder.status = http.StatusForbidden
				server.record(request, route, requestID, recorder.status, time.Since(started))
				return
			}
			request = request.WithContext(identitydomain.WithIdentity(request.Context(), identity))
		}

		if server.rateLimit != nil && isMutatingMethod(request.Method) && !server.rateLimit.allow(clientKey(request)) {
			writer.Header().Set("Retry-After", "1")
			writePlatformProblem(writer, http.StatusTooManyRequests, "The server is receiving too many requests.")
			recorder.status = http.StatusTooManyRequests
			server.record(request, route, requestID, recorder.status, time.Since(started))
			return
		}

		defer func() {
			if recovered := recover(); recovered != nil {
				if server.logger != nil {
					server.logger.Error(
						"http handler panic",
						"event", "http_panic",
						"request_id", requestID,
						"method", request.Method,
						"route", route,
						"error", fmt.Sprint(recovered),
					)
				}
				if !recorder.wroteHeader {
					writePlatformProblem(recorder, http.StatusInternalServerError, "The server could not complete the request.")
					recorder.status = http.StatusInternalServerError
				}
			}
			server.record(request, route, requestID, recorder.status, time.Since(started))
		}()

		next.ServeHTTP(recorder, request)
	})
}

func (server *Server) record(request *http.Request, route, requestID string, status int, duration time.Duration) {
	if server.metrics != nil {
		server.metrics.observe(request.Method, route, status, duration.Seconds())
	}
	if server.logger != nil {
		server.logger.Info(
			"http request",
			"event", "http_access",
			"request_id", requestID,
			"method", request.Method,
			"route", route,
			"status", status,
			"duration_ms", duration.Milliseconds(),
		)
	}
}

// authExemptPath reports the routes that must stay reachable without
// credentials: the operational probes (container healthchecks) and the
// login endpoint itself. /metrics is deliberately not exempt: scrapers
// present the same credential as API clients.
func authExemptPath(path string) bool {
	return path == "/livez" || path == "/readyz" || path == "/auth/login"
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func clientKey(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}

func requestID(request *http.Request) string {
	if incoming := strings.TrimSpace(request.Header.Get("X-Request-Id")); validRequestID(incoming) {
		return incoming
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(raw[:])
}

func validRequestID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

func writePlatformProblem(writer http.ResponseWriter, status int, detail string) {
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

// Run listens on the configured address and serves until the context is cancelled.
func (server *Server) Run(ctx context.Context) error {
	listener, err := net.Listen("tcp", server.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen for operational HTTP: %w", err)
	}
	return server.Serve(ctx, listener)
}

// Serve runs on an existing listener and performs bounded graceful shutdown.
// When a TLSConfig was supplied, the listener is wrapped in TLS first.
func (server *Server) Serve(ctx context.Context, listener net.Listener) error {
	if server.httpServer.TLSConfig != nil {
		listener = tls.NewListener(listener, server.httpServer.TLSConfig)
	}
	result := make(chan error, 1)
	go func() {
		result <- server.httpServer.Serve(listener)
	}()

	select {
	case err := <-result:
		return normalizeServeError(err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), server.shutdownTimeout)
		shutdownErr := server.httpServer.Shutdown(shutdownCtx)
		cancel()

		if shutdownErr != nil {
			_ = server.httpServer.Close()
		}

		serveErr := <-result
		if normalized := normalizeServeError(serveErr); normalized != nil {
			return normalized
		}
		if shutdownErr != nil {
			return fmt.Errorf("shutdown operational HTTP: %w", shutdownErr)
		}
		return nil
	}
}

// Shutdown permits explicit, repeatable server shutdown by callers and tests.
func (server *Server) Shutdown(ctx context.Context) error {
	return server.httpServer.Shutdown(ctx)
}

func (server *Server) handleLivez(writer http.ResponseWriter, request *http.Request) {
	if !allowGET(writer, request) {
		return
	}
	writePlain(writer, http.StatusOK, "ok\n")
}

func (server *Server) handleReadyz(writer http.ResponseWriter, request *http.Request) {
	if !allowGET(writer, request) {
		return
	}

	if server.readiness == nil {
		writePlain(writer, http.StatusServiceUnavailable, "unavailable\n")
		return
	}

	ctx, cancel := context.WithTimeout(request.Context(), server.readinessTimeout)
	defer cancel()

	if err := server.readiness.Check(ctx); err != nil {
		writePlain(writer, http.StatusServiceUnavailable, "unavailable\n")
		return
	}

	writePlain(writer, http.StatusOK, "ok\n")
}

func allowGET(writer http.ResponseWriter, request *http.Request) bool {
	if request.Method == http.MethodGet {
		return true
	}

	writer.Header().Set("Allow", http.MethodGet)
	writePlain(writer, http.StatusMethodNotAllowed, "method not allowed\n")
	return false
}

func writePlain(writer http.ResponseWriter, status int, body string) {
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(status)
	_, _ = io.WriteString(writer, body)
}

func normalizeServeError(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("serve operational HTTP: %w", err)
}
