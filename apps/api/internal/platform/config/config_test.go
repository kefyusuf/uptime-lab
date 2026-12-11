package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testInternalToken = "0123456789abcdef0123456789abcdef"
const testPublicToken = "fedcba9876543210fedcba9876543210fedcba98"

func setValidInternalToken(t *testing.T) {
	t.Helper()
	t.Setenv(internalTokenEnv, testInternalToken)
}

func setValidPublicToken(t *testing.T) {
	t.Helper()
	t.Setenv(publicTokenEnv, testPublicToken)
}

func TestLoadUsesApplicationDefaults(t *testing.T) {
	unsetEnv(t, "UPTIME_LAB_HTTP_ADDR", "UPTIME_LAB_LOG_LEVEL", internalAddrEnv, publicTokenEnv, internalTLSCertEnv, internalTLSKeyEnv, internalTLSClientCAEnv, sessionCookieSecureEnv, bootstrapAdminUsernameEnv, bootstrapAdminPasswordEnv)
	setValidInternalToken(t)
	setValidPublicToken(t)

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got.HTTPAddr != ":8080" {
		t.Fatalf("HTTPAddr = %q, want :8080", got.HTTPAddr)
	}
	if got.InternalHTTPAddr != ":8081" {
		t.Fatalf("InternalHTTPAddr = %q, want :8081", got.InternalHTTPAddr)
	}
	if got.InternalAuthToken != testInternalToken {
		t.Fatal("InternalAuthToken was not loaded from the environment")
	}
	if got.PublicAuthToken != testPublicToken {
		t.Fatal("PublicAuthToken was not loaded from the environment")
	}
	tlsConfig, err := got.InternalTLSConfig()
	if err != nil || tlsConfig != nil {
		t.Fatalf("InternalTLSConfig() = %v, %v; want nil, nil when TLS is unconfigured", tlsConfig, err)
	}
	if got.LogLevel != slog.LevelInfo {
		t.Fatalf("LogLevel = %v, want %v", got.LogLevel, slog.LevelInfo)
	}
}

func TestLoadInternalAuthGuardrails(t *testing.T) {
	t.Run("wildcard internal listener requires a token", func(t *testing.T) {
		unsetEnv(t, internalTokenEnv)
		t.Setenv(internalAddrEnv, ":8081")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want missing internal token error")
		}
	})

	t.Run("loopback internal listener may omit the token", func(t *testing.T) {
		unsetEnv(t, internalTokenEnv)
		setValidPublicToken(t)
		t.Setenv(internalAddrEnv, "127.0.0.1:18081")
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if got.InternalAuthToken != "" {
			t.Fatalf("InternalAuthToken = %q, want empty", got.InternalAuthToken)
		}
	})

	t.Run("short token is rejected", func(t *testing.T) {
		t.Setenv(internalAddrEnv, "127.0.0.1:18081")
		t.Setenv(internalTokenEnv, "short")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want short internal token error")
		}
	})

	t.Run("invalid internal address is rejected", func(t *testing.T) {
		setValidInternalToken(t)
		t.Setenv(internalAddrEnv, "localhost")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want invalid internal address error")
		}
	})

	t.Run("token is never rendered", func(t *testing.T) {
		setValidInternalToken(t)
		setValidPublicToken(t)
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		for _, rendered := range []string{got.String(), fmt.Sprintf("%+v", got)} {
			if strings.Contains(rendered, testInternalToken) {
				t.Fatalf("rendered config leaked the internal token: %q", rendered)
			}
		}
	})
}

func TestLoadAcceptsSupportedLogLevels(t *testing.T) {
	unsetEnv(t, "UPTIME_LAB_HTTP_ADDR")
	setValidInternalToken(t)
	setValidPublicToken(t)
	t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")

	tests := []struct {
		raw  string
		want slog.Level
	}{
		{raw: "debug", want: slog.LevelDebug},
		{raw: "info", want: slog.LevelInfo},
		{raw: "warn", want: slog.LevelWarn},
		{raw: "error", want: slog.LevelError},
	}

	for _, test := range tests {
		t.Run(test.raw, func(t *testing.T) {
			t.Setenv("UPTIME_LAB_LOG_LEVEL", test.raw)
			got, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.LogLevel != test.want {
				t.Fatalf("LogLevel = %v, want %v", got.LogLevel, test.want)
			}
		})
	}
}

func TestLoadRejectsInvalidLogLevel(t *testing.T) {
	setValidInternalToken(t)
	setValidPublicToken(t)
	t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
	t.Setenv("UPTIME_LAB_LOG_LEVEL", "verbose")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid log level error")
	}
}

func TestLoadRejectsEmptyHTTPAddress(t *testing.T) {
	t.Setenv("UPTIME_LAB_HTTP_ADDR", "")
	t.Setenv("UPTIME_LAB_LOG_LEVEL", "info")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want empty HTTP address error")
	}
}

func TestLoadRejectsInvalidHTTPAddresses(t *testing.T) {
	t.Setenv("UPTIME_LAB_LOG_LEVEL", "info")

	for _, value := range []string{
		"localhost",
		"localhost:not-a-port",
		":0",
		":70000",
	} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("UPTIME_LAB_HTTP_ADDR", value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() error = nil for %q, want invalid HTTP address error", value)
			}
		})
	}
}

func TestConfigRenderingDoesNotExposePostgresSecrets(t *testing.T) {
	const secret = "task6-super-secret-password"

	setValidInternalToken(t)
	setValidPublicToken(t)
	t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
	t.Setenv("UPTIME_LAB_LOG_LEVEL", "info")
	t.Setenv("PGPASSWORD", secret)
	t.Setenv("PGHOST", "db.internal.example")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	rendered := fmt.Sprintf("%+v", got)
	if strings.Contains(rendered, secret) {
		t.Fatalf("rendered config leaked PGPASSWORD: %q", rendered)
	}
}

func TestLoadPublicAuthGuardrails(t *testing.T) {
	t.Run("wildcard public listener requires a token", func(t *testing.T) {
		unsetEnv(t, publicTokenEnv)
		setValidInternalToken(t)
		t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want missing public token error")
		}
	})

	t.Run("loopback public listener may omit the token", func(t *testing.T) {
		unsetEnv(t, publicTokenEnv)
		setValidInternalToken(t)
		t.Setenv("UPTIME_LAB_HTTP_ADDR", "127.0.0.1:18080")
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if got.PublicAuthToken != "" {
			t.Fatalf("PublicAuthToken = %q, want empty", got.PublicAuthToken)
		}
	})

	t.Run("token shorter than 32 characters is rejected", func(t *testing.T) {
		setValidInternalToken(t)
		t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
		t.Setenv(publicTokenEnv, "0123456789abcdef0123456789abcde")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want short public token error")
		}
	})

	t.Run("token is never rendered", func(t *testing.T) {
		setValidInternalToken(t)
		setValidPublicToken(t)
		t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		for _, rendered := range []string{got.String(), fmt.Sprintf("%+v", got)} {
			if strings.Contains(rendered, testPublicToken) {
				t.Fatalf("rendered config leaked the public token: %q", rendered)
			}
		}
	})
}

func TestLoadInternalTLSGuardrails(t *testing.T) {
	unsetTLSEnv := func(t *testing.T) {
		t.Helper()
		unsetEnv(t, internalTLSCertEnv, internalTLSKeyEnv, internalTLSClientCAEnv)
		setValidInternalToken(t)
		setValidPublicToken(t)
		t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")
	}

	t.Run("certificate without key is rejected", func(t *testing.T) {
		unsetTLSEnv(t)
		t.Setenv(internalTLSCertEnv, filepath.Join(t.TempDir(), "cert.pem"))
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want unpaired TLS files error")
		}
	})

	t.Run("key without certificate is rejected", func(t *testing.T) {
		unsetTLSEnv(t)
		t.Setenv(internalTLSKeyEnv, filepath.Join(t.TempDir(), "key.pem"))
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want unpaired TLS files error")
		}
	})

	t.Run("client CA without a server pair is rejected", func(t *testing.T) {
		unsetTLSEnv(t)
		t.Setenv(internalTLSClientCAEnv, filepath.Join(t.TempDir(), "ca.pem"))
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want client CA without server pair error")
		}
	})

	t.Run("malformed TLS material is rejected", func(t *testing.T) {
		unsetTLSEnv(t)
		dir := t.TempDir()
		certFile := filepath.Join(dir, "cert.pem")
		keyFile := filepath.Join(dir, "key.pem")
		if err := os.WriteFile(certFile, []byte("not a certificate"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyFile, []byte("not a key"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(internalTLSCertEnv, certFile)
		t.Setenv(internalTLSKeyEnv, keyFile)
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want malformed TLS material error")
		}
	})

	t.Run("valid pair enables server-auth TLS", func(t *testing.T) {
		unsetTLSEnv(t)
		certFile, keyFile := writeSelfSignedPair(t)
		t.Setenv(internalTLSCertEnv, certFile)
		t.Setenv(internalTLSKeyEnv, keyFile)
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		tlsConfig, err := got.InternalTLSConfig()
		if err != nil {
			t.Fatalf("InternalTLSConfig() error = %v", err)
		}
		if tlsConfig == nil {
			t.Fatal("InternalTLSConfig() = nil, want TLS config")
		}
		if tlsConfig.MinVersion != tls.VersionTLS12 {
			t.Fatalf("MinVersion = %v, want TLS 1.2", tlsConfig.MinVersion)
		}
		if tlsConfig.ClientAuth != tls.NoClientCert {
			t.Fatalf("ClientAuth = %v, want NoClientCert", tlsConfig.ClientAuth)
		}
	})

	t.Run("client CA switches to mTLS", func(t *testing.T) {
		unsetTLSEnv(t)
		certFile, keyFile := writeSelfSignedPair(t)
		t.Setenv(internalTLSCertEnv, certFile)
		t.Setenv(internalTLSKeyEnv, keyFile)
		t.Setenv(internalTLSClientCAEnv, certFile)
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		tlsConfig, err := got.InternalTLSConfig()
		if err != nil {
			t.Fatalf("InternalTLSConfig() error = %v", err)
		}
		if tlsConfig == nil || tlsConfig.ClientAuth != tls.RequireAndVerifyClientCert {
			t.Fatalf("ClientAuth = %v, want RequireAndVerifyClientCert", tlsConfig)
		}
	})
}

func writeSelfSignedPair(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     []string{"localhost"},
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func TestLoadSessionCookieSecureParsing(t *testing.T) {
	setValidInternalToken(t)
	setValidPublicToken(t)
	t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")

	for value, want := range map[string]bool{"": false, "false": false, "0": false, "true": true, "1": true, " TRUE ": true} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv(sessionCookieSecureEnv, value)
			got, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.SessionCookieSecure != want {
				t.Fatalf("SessionCookieSecure = %v, want %v", got.SessionCookieSecure, want)
			}
		})
	}

	t.Run("invalid value is rejected", func(t *testing.T) {
		t.Setenv(sessionCookieSecureEnv, "yes")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want invalid session cookie secure error")
		}
	})
}

func TestLoadBootstrapAdminGuardrails(t *testing.T) {
	setValidInternalToken(t)
	setValidPublicToken(t)
	t.Setenv("UPTIME_LAB_HTTP_ADDR", ":8080")

	t.Run("username without password is rejected", func(t *testing.T) {
		t.Setenv(bootstrapAdminUsernameEnv, "rootadmin")
		unsetEnv(t, bootstrapAdminPasswordEnv)
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want unpaired bootstrap error")
		}
	})

	t.Run("short password is rejected", func(t *testing.T) {
		unsetEnv(t, bootstrapAdminUsernameEnv)
		t.Setenv(bootstrapAdminPasswordEnv, "short")
		if _, err := Load(); err == nil {
			t.Fatal("Load() error = nil, want short bootstrap password error")
		}
	})

	t.Run("paired values load and never render", func(t *testing.T) {
		t.Setenv(bootstrapAdminUsernameEnv, "rootadmin")
		t.Setenv(bootstrapAdminPasswordEnv, "bootstrap-password-1")
		got, err := Load()
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if got.BootstrapAdminUsername != "rootadmin" || got.BootstrapAdminPassword != "bootstrap-password-1" {
			t.Fatal("bootstrap values were not loaded")
		}
		for _, rendered := range []string{got.String(), fmt.Sprintf("%+v", got)} {
			if strings.Contains(rendered, "bootstrap-password-1") {
				t.Fatalf("rendered config leaked the bootstrap password: %q", rendered)
			}
		}
	})
}

func unsetEnv(t *testing.T, names ...string) {
	t.Helper()

	for _, name := range names {
		name := name
		value, ok := os.LookupEnv(name)
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("os.Unsetenv(%q) error = %v", name, err)
		}
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(name, value)
				return
			}
			_ = os.Unsetenv(name)
		})
	}
}
