package httpserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	identitydomain "github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
)

const testBearerToken = "0123456789abcdef0123456789abcdef0123"

func testAuthenticator(request *http.Request) (identitydomain.Identity, bool) {
	if request.Header.Get("Authorization") == "Bearer "+testBearerToken {
		return identitydomain.Identity{UserID: "machine:test", Username: "shared-token", Role: identitydomain.RoleAdmin}, true
	}
	if cookie, err := request.Cookie("uptime_lab_session"); err == nil && cookie.Value == "viewer-session" {
		return identitydomain.Identity{UserID: "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2", Username: "viewer1", Role: identitydomain.RoleViewer}, true
	}
	return identitydomain.Identity{}, false
}

func TestAuthenticatorGuardsProductAndMetricsButNotProbes(t *testing.T) {
	calls := 0
	product := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		identity, ok := identitydomain.IdentityFromContext(request.Context())
		if !ok {
			t.Error("identity missing from request context")
		} else if identity.Role != identitydomain.RoleAdmin {
			t.Errorf("identity role = %q, want admin", identity.Role)
		}
		writer.WriteHeader(http.StatusOK)
	})
	server := NewWithOptions(":8080", nil, product, Options{
		Authenticator: testAuthenticator,
		Metrics:       NewMetrics(),
	})

	cases := []struct {
		name       string
		path       string
		header     string
		wantStatus int
		wantCalls  int
	}{
		{name: "missing token on product", path: "/monitors", wantStatus: http.StatusUnauthorized},
		{name: "wrong token on product", path: "/monitors", header: "Bearer wrong-token-value-0123456789", wantStatus: http.StatusUnauthorized},
		{name: "wrong scheme on product", path: "/monitors", header: "Basic " + testBearerToken, wantStatus: http.StatusUnauthorized},
		{name: "matching token on product", path: "/monitors", header: "Bearer " + testBearerToken, wantStatus: http.StatusOK, wantCalls: 1},
		{name: "livez exempt", path: "/livez", wantStatus: http.StatusOK},
		{name: "readyz exempt", path: "/readyz", wantStatus: http.StatusServiceUnavailable},
		{name: "metrics requires token", path: "/metrics", wantStatus: http.StatusUnauthorized},
		{name: "metrics accepts token", path: "/metrics", header: "Bearer " + testBearerToken, wantStatus: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls = 0
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.header != "" {
				request.Header.Set("Authorization", tc.header)
			}
			server.httpServer.Handler.ServeHTTP(recorder, request)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if calls != tc.wantCalls {
				t.Fatalf("product calls = %d, want %d", calls, tc.wantCalls)
			}
			if tc.wantStatus == http.StatusUnauthorized {
				if got := recorder.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Fatalf("WWW-Authenticate = %q, want Bearer", got)
				}
				if got := recorder.Header().Get("Content-Type"); got != "application/problem+json" {
					t.Fatalf("Content-Type = %q, want application/problem+json", got)
				}
			}
		})
	}
}

func TestAuthenticatorUnsetPassesThrough(t *testing.T) {
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusAccepted)
	})
	server := NewWithOptions(":8080", nil, product, Options{})
	recorder := servePlatform(server, http.MethodPost, "/internal/checks/claim")
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusAccepted)
	}
}

func TestViewerRoleIsReadOnlyAndLoginIsExempt(t *testing.T) {
	calls := 0
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		writer.WriteHeader(http.StatusOK)
	})
	server := NewWithOptions(":8080", nil, product, Options{Authenticator: testAuthenticator})

	viewerCookie := func(request *http.Request) {
		request.AddCookie(&http.Cookie{Name: "uptime_lab_session", Value: "viewer-session"})
	}

	// Viewer mutations are rejected before dispatch.
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/monitors", nil)
	viewerCookie(request)
	server.httpServer.Handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("viewer POST = %d calls=%d, want 403/0", recorder.Code, calls)
	}

	// Viewer reads pass through.
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/monitors", nil)
	viewerCookie(request)
	server.httpServer.Handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || calls != 1 {
		t.Fatalf("viewer GET = %d calls=%d, want 200/1", recorder.Code, calls)
	}

	// The login endpoint stays reachable without any identity.
	recorder = httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", nil))
	if recorder.Code != http.StatusOK || calls != 2 {
		t.Fatalf("anonymous login = %d calls=%d, want 200/2 (exempt)", recorder.Code, calls)
	}
}

func TestServeWrapsListenerInTLSWhenConfigured(t *testing.T) {
	tlsConfig, roots := testServerTLSConfig(t)
	product := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	server := NewWithOptions("127.0.0.1:0", nil, product, Options{TLSConfig: tlsConfig})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-serveErr; err != nil {
			t.Errorf("Serve() = %v, want nil after cancel", err)
		}
	})

	addr := listener.Addr().String()
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
	}
	response, err := client.Get("https://" + addr + "/livez")
	if err != nil {
		t.Fatalf("TLS GET /livez: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Fatalf("TLS GET /livez = %d %q, want 200 ok", response.StatusCode, body)
	}

	plain := &http.Client{Timeout: 5 * time.Second}
	plainResponse, err := plain.Get("http://" + addr + "/livez")
	if err == nil {
		_ = plainResponse.Body.Close()
		if plainResponse.StatusCode == http.StatusOK {
			t.Fatal("plaintext GET unexpectedly succeeded against TLS listener")
		}
	}
}

func testServerTLSConfig(t *testing.T) (*tls.Config, *x509.CertPool) {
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
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("load key pair: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("append test certificate to pool")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{pair},
		MinVersion:   tls.VersionTLS12,
	}, pool
}
