package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
)

const (
	defaultHTTPAddr         = ":8080"
	defaultInternalHTTPAddr = ":8081"
	defaultLogLevel         = "info"

	internalAddrEnv  = "UPTIME_LAB_INTERNAL_HTTP_ADDR"
	internalTokenEnv = "UPTIME_LAB_INTERNAL_AUTH_TOKEN"
	// minInternalTokenLength keeps accidentally short placeholder secrets from
	// silently becoming the only credential on a network-reachable listener.
	minInternalTokenLength = 16
)

// Config contains application runtime settings only.
type Config struct {
	HTTPAddr string
	// InternalHTTPAddr is the dedicated internal execution listener,
	// separated from the public listener.
	InternalHTTPAddr string
	// InternalAuthToken authenticates the internal Checker listener. It may
	// be empty only when the internal listener is loopback-bound.
	InternalAuthToken string
	LogLevel          slog.Level
}

// Load reads and validates application runtime settings.
func Load() (Config, error) {
	httpAddr := envOrDefault("UPTIME_LAB_HTTP_ADDR", defaultHTTPAddr)
	if err := validateHTTPAddr("UPTIME_LAB_HTTP_ADDR", httpAddr); err != nil {
		return Config{}, err
	}

	internalHTTPAddr := envOrDefault(internalAddrEnv, defaultInternalHTTPAddr)
	if err := validateHTTPAddr(internalAddrEnv, internalHTTPAddr); err != nil {
		return Config{}, err
	}

	internalAuthToken := envOrDefault(internalTokenEnv, "")
	if err := validateInternalAuthToken(internalHTTPAddr, internalAuthToken); err != nil {
		return Config{}, err
	}

	rawLogLevel := envOrDefault("UPTIME_LAB_LOG_LEVEL", defaultLogLevel)
	logLevel, err := parseLogLevel(rawLogLevel)
	if err != nil {
		return Config{}, err
	}

	return Config{
		HTTPAddr:          httpAddr,
		InternalHTTPAddr:  internalHTTPAddr,
		InternalAuthToken: internalAuthToken,
		LogLevel:          logLevel,
	}, nil
}

// String renders only non-secret application settings.
func (config Config) String() string {
	return fmt.Sprintf("http_addr=%s internal_http_addr=%s log_level=%s", config.HTTPAddr, config.InternalHTTPAddr, config.LogLevel)
}

func validateInternalAuthToken(addr, token string) error {
	if token == "" {
		if isLoopbackAddr(addr) {
			return nil
		}
		return fmt.Errorf("%s is required when the internal listener is not loopback-bound", internalTokenEnv)
	}
	if len(token) < minInternalTokenLength {
		return fmt.Errorf("%s must be at least %d characters", internalTokenEnv, minInternalTokenLength)
	}
	return nil
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	switch host {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}

func envOrDefault(name, fallback string) string {
	value, ok := os.LookupEnv(name)
	if !ok {
		return fallback
	}
	return value
}

func validateHTTPAddr(name, value string) error {
	if value == "" || strings.TrimSpace(value) != value {
		return fmt.Errorf("invalid %s", name)
	}

	_, rawPort, err := net.SplitHostPort(value)
	if err != nil {
		return fmt.Errorf("invalid %s", name)
	}

	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid %s", name)
	}

	return nil
}

func parseLogLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid UPTIME_LAB_LOG_LEVEL")
	}
}
