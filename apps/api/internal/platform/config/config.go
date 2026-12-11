package config

import (
	"crypto/tls"
	"crypto/x509"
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
	publicTokenEnv   = "UPTIME_LAB_PUBLIC_AUTH_TOKEN"
	// minInternalTokenLength keeps accidentally short placeholder secrets from
	// silently becoming the only credential on a network-reachable listener.
	minInternalTokenLength = 16
	// minPublicTokenLength is stricter: the public token is the only
	// credential between the gateway/browser plane and the public API.
	minPublicTokenLength = 32

	internalTLSCertEnv     = "UPTIME_LAB_INTERNAL_TLS_CERT_FILE"
	internalTLSKeyEnv      = "UPTIME_LAB_INTERNAL_TLS_KEY_FILE"
	internalTLSClientCAEnv = "UPTIME_LAB_INTERNAL_TLS_CLIENT_CA_FILE"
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
	// PublicAuthToken authenticates the public API. It may be empty only
	// when the public listener is loopback-bound.
	PublicAuthToken string
	// InternalTLSCertFile/InternalTLSKeyFile optionally enable TLS on the
	// internal listener; InternalTLSClientCAFile additionally requires
	// verified client certificates (mTLS). Empty means plaintext HTTP.
	InternalTLSCertFile     string
	InternalTLSKeyFile      string
	InternalTLSClientCAFile string
	LogLevel                slog.Level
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

	publicAuthToken := envOrDefault(publicTokenEnv, "")
	if err := validatePublicAuthToken(httpAddr, publicAuthToken); err != nil {
		return Config{}, err
	}

	tlsCertFile := envPath(internalTLSCertEnv)
	tlsKeyFile := envPath(internalTLSKeyEnv)
	tlsClientCAFile := envPath(internalTLSClientCAEnv)
	if err := validateInternalTLSPaths(tlsCertFile, tlsKeyFile, tlsClientCAFile); err != nil {
		return Config{}, err
	}

	rawLogLevel := envOrDefault("UPTIME_LAB_LOG_LEVEL", defaultLogLevel)
	logLevel, err := parseLogLevel(rawLogLevel)
	if err != nil {
		return Config{}, err
	}

	loaded := Config{
		HTTPAddr:                httpAddr,
		InternalHTTPAddr:        internalHTTPAddr,
		InternalAuthToken:       internalAuthToken,
		PublicAuthToken:         publicAuthToken,
		InternalTLSCertFile:     tlsCertFile,
		InternalTLSKeyFile:      tlsKeyFile,
		InternalTLSClientCAFile: tlsClientCAFile,
		LogLevel:                logLevel,
	}
	// Fail at configuration time, not first-listen time, when TLS material
	// is unreadable or malformed.
	if _, err := loaded.InternalTLSConfig(); err != nil {
		return Config{}, err
	}
	return loaded, nil
}

// InternalTLSConfig builds the TLS configuration for the internal listener,
// or nil when TLS is not configured. A configured client CA switches the
// listener to require-and-verify client certificates (mTLS); the bearer
// token remains required as a second factor.
func (config Config) InternalTLSConfig() (*tls.Config, error) {
	if config.InternalTLSCertFile == "" && config.InternalTLSKeyFile == "" && config.InternalTLSClientCAFile == "" {
		return nil, nil
	}
	certificate, err := tls.LoadX509KeyPair(config.InternalTLSCertFile, config.InternalTLSKeyFile)
	if err != nil {
		return nil, fmt.Errorf("invalid internal TLS certificate/key pair configured by %s/%s", internalTLSCertEnv, internalTLSKeyEnv)
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
	}
	if config.InternalTLSClientCAFile != "" {
		pem, err := os.ReadFile(config.InternalTLSClientCAFile)
		if err != nil {
			return nil, fmt.Errorf("unreadable internal TLS client CA configured by %s", internalTLSClientCAEnv)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid internal TLS client CA configured by %s", internalTLSClientCAEnv)
		}
		tlsConfig.ClientCAs = pool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return tlsConfig, nil
}

// String renders only non-secret application settings.
func (config Config) String() string {
	return fmt.Sprintf(
		"http_addr=%s internal_http_addr=%s log_level=%s public_auth=%t internal_tls=%t internal_mtls=%t",
		config.HTTPAddr,
		config.InternalHTTPAddr,
		config.LogLevel,
		config.PublicAuthToken != "",
		config.InternalTLSCertFile != "",
		config.InternalTLSClientCAFile != "",
	)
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

func validatePublicAuthToken(addr, token string) error {
	if token == "" {
		if isLoopbackAddr(addr) {
			return nil
		}
		return fmt.Errorf("%s is required when the public listener is not loopback-bound", publicTokenEnv)
	}
	if len(token) < minPublicTokenLength {
		return fmt.Errorf("%s must be at least %d characters", publicTokenEnv, minPublicTokenLength)
	}
	return nil
}

func validateInternalTLSPaths(certFile, keyFile, clientCAFile string) error {
	if (certFile == "") != (keyFile == "") {
		return fmt.Errorf("%s and %s must be configured together", internalTLSCertEnv, internalTLSKeyEnv)
	}
	if clientCAFile != "" && certFile == "" {
		return fmt.Errorf("%s requires %s and %s (mTLS needs a server certificate)", internalTLSClientCAEnv, internalTLSCertEnv, internalTLSKeyEnv)
	}
	return nil
}

func envPath(name string) string {
	return strings.TrimSpace(envOrDefault(name, ""))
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
