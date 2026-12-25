// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
)

// issue returns a certificate signed by parent, or by itself if parent is nil.
func issue(t *testing.T, parent *tls.Certificate, change func(*x509.Certificate)) *tls.Certificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  parent == nil,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	change(template)
	signer, signerKey := template, any(key)
	if parent != nil {
		signer, signerKey = parent.Leaf, parent.PrivateKey
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func pemFile(t *testing.T, cert *tls.Certificate) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Each server fails with the defaults, names the setting, and works with it.
func TestServersWithBadCertificatesOrOldTLS(t *testing.T) {
	same := func(*x509.Certificate) {}
	authority := issue(t, nil, func(c *x509.Certificate) { c.Subject.CommonName = "Private CA" })
	trusted := issue(t, authority, same)
	selfSigned := issue(t, nil, same)
	wrongHost := issue(t, authority, func(c *x509.Certificate) { c.IPAddresses, c.DNSNames = nil, []string{"other.example.com"} })
	noSAN := issue(t, authority, func(c *x509.Certificate) { c.IPAddresses = nil })
	expired := issue(t, authority, func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) })

	sha1 := issue(t, authority, func(c *x509.Certificate) { c.SignatureAlgorithm = x509.SHA1WithRSA })
	plainSelfSigned := issue(t, nil, func(c *x509.Certificate) { c.IsCA, c.KeyUsage = false, x509.KeyUsageDigitalSignature })
	otherIP := issue(t, authority, func(c *x509.Certificate) { c.IPAddresses = []net.IP{net.IPv4(10, 9, 8, 7)} })

	useCA := func(cert *tls.Certificate) func(*config.Config) {
		path := pemFile(t, cert)
		return func(cfg *config.Config) { cfg.CAFile = path }
	}
	trustCA := useCA(authority)
	skipVerify := func(cfg *config.Config) { cfg.InsecureSkipTLSVerify = true }
	legacy := func(cfg *config.Config) { cfg.AllowLegacyTLS = true }
	none := func(*config.Config) {}

	tests := map[string]struct {
		server  *tls.Config
		cert    *tls.Certificate
		before  func(*config.Config) // settings that are not enough
		setting string               // named by the error
		fix     func(*config.Config)
	}{
		"private authority":             {&tls.Config{}, trusted, none, "OPENGROK_MCP_CA_FILE", trustCA},
		"self-signed":                   {&tls.Config{}, selfSigned, none, "OPENGROK_MCP_CA_FILE", useCA(selfSigned)},
		"self-signed, not an authority": {&tls.Config{}, plainSelfSigned, none, "OPENGROK_MCP_CA_FILE", useCA(plainSelfSigned)},
		"SHA-1 signature":               {&tls.Config{}, sha1, trustCA, "SHA-1 signatures", useCA(sha1)},
		"other IP address":              {&tls.Config{}, otherIP, trustCA, "OPENGROK_MCP_BASE_URL", skipVerify},
		"wrong host":                    {&tls.Config{}, wrongHost, trustCA, "OPENGROK_MCP_BASE_URL", skipVerify},
		"no SAN":                        {&tls.Config{}, noSAN, trustCA, "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY", skipVerify},
		"expired":                       {&tls.Config{}, expired, trustCA, "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY", skipVerify},
		"TLS 1.0":                       {&tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS10}, trusted, trustCA, "OPENGROK_MCP_ALLOW_LEGACY_TLS", legacy},
		"TLS 1.1":                       {&tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}, trusted, trustCA, "OPENGROK_MCP_ALLOW_LEGACY_TLS", legacy},
		"RSA key exchange": {&tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}},
			trusted, trustCA, "OPENGROK_MCP_ALLOW_LEGACY_TLS", legacy},
		"old TLS without verification": {&tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS10}, trusted, skipVerify, "OPENGROK_MCP_ALLOW_LEGACY_TLS", legacy},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			paths := map[string]bool{}
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths[r.URL.Path] = true
				mu.Unlock()
				if r.URL.Path == "/source/api/v1/projects/indexed" {
					w.WriteHeader(http.StatusForbidden) // so that the web page is read
					return
				}
				if r.URL.Path == "/source/raw/platform/main.c" {
					_, _ = w.Write([]byte("int main;\n"))
					return
				}
				workingOpenGrok(w, r)
			}))
			server.TLS = tt.server
			server.TLS.Certificates = []tls.Certificate{*tt.cert}
			server.Config.ErrorLog = log.New(io.Discard, "", 0)
			server.StartTLS()
			defer server.Close()

			cfg := startupConfig(server.URL + "/source/api/v1")
			tt.before(&cfg)
			body, raw := searchCompact(t, connectClient(t, cfg))
			if body.ErrorCode != mcpserver.CodeUnreachable || !strings.Contains(body.Suggestion, tt.setting) {
				t.Fatalf("before: want %s naming %s: %s", mcpserver.CodeUnreachable, tt.setting, raw)
			}
			if len(paths) != 0 {
				t.Fatalf("before: requests reached the server: %v", paths)
			}

			tt.fix(&cfg)
			session := connectClient(t, cfg)
			if body, raw := searchCompact(t, session); body.ErrorCode != "" {
				t.Fatalf("after: %s", raw)
			}
			if body, raw := call(t, session, "opengrok_read", map[string]any{
				"operation": "file", "project": "platform", "file_path": "main.c",
			}); body.ErrorCode != "" {
				t.Fatalf("read: %s", raw)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, path := range []string{"/source/api/v1/search", "/source/", "/source/raw/platform/main.c"} {
				if !paths[path] {
					t.Errorf("no request for %s: %v", path, paths)
				}
			}
		})
	}
}

func TestDroppedConnectionMentionsOldTLSOnlyForHTTPS(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Read(make([]byte, 4096))
			_ = conn.Close()
		}
	}()
	for scheme, want := range map[string]bool{"https": true, "http": false} {
		cfg := startupConfig(scheme + "://" + listener.Addr().String() + "/api/v1")
		body, raw := searchCompact(t, connectClient(t, cfg))
		if body.ErrorCode != mcpserver.CodeUnreachable || !strings.Contains(body.Message, "closed the connection") {
			t.Errorf("%s: %s", scheme, raw)
		}
		if got := strings.Contains(body.Suggestion, "OPENGROK_MCP_ALLOW_LEGACY_TLS"); got != want {
			t.Errorf("%s: mentions old TLS = %t, want %t: %s", scheme, got, want, raw)
		}
	}
}

func TestInvalidCAFileIsReported(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "ca.der")
	if err := os.WriteFile(notPEM, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{notPEM, notPEM + ".missing"} {
		cfg := startupConfig("https://host/api/v1")
		cfg.CAFile = path
		body, raw := searchCompact(t, connectClient(t, cfg))
		if body.ErrorCode != mcpserver.CodeConfigInvalid || !strings.Contains(body.Message, "OPENGROK_MCP_CA_FILE") {
			t.Errorf("%s: %s", path, raw)
		}
	}
}

func TestLoginOverPlainHTTPIsLogged(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	for _, tt := range []struct {
		url, auth string
		want      int
	}{
		{"http://host/api/v1", "Basic " + testToken, 1},
		{"http://host/api/v1", "", 0},
		{"https://host/api/v1", "Basic " + testToken, 0},
	} {
		logs.Reset()
		cfg := startupConfig(tt.url)
		cfg.OpenGrokWebBaseURL = strings.TrimSuffix(tt.url, "/api/v1")
		cfg.OpenGrokAuthHeader = tt.auth
		if _, err := newHTTPClient(cfg); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(logs.String(), "unencrypted"); got != tt.want {
			t.Errorf("%s with %q: %d warnings, want %d", tt.url, tt.auth, got, tt.want)
		}
		if strings.Contains(logs.String(), testToken) {
			t.Error("the log contains the token")
		}
	}
}
