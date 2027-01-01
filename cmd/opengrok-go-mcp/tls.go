// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// newHTTPClient returns the client for all requests to OpenGrok.
func newHTTPClient(cfg config.Config) (*http.Client, error) {
	client := &http.Client{Timeout: cfg.ReadTimeout}
	if cfg.OpenGrokAuthHeader != "" {
		warnUnencrypted(cfg)
	}
	if !cfg.InsecureSkipTLSVerify && !cfg.AllowLegacyTLS && cfg.CAFile == "" {
		return client, nil
	}

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		roots, err := loadRoots(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		tlsConfig.RootCAs = roots
	}
	if cfg.AllowLegacyTLS {
		log.Printf("WARNING: outdated TLS versions and ciphers are allowed (OPENGROK_MCP_ALLOW_LEGACY_TLS).")
		tlsConfig.MinVersion = tls.VersionTLS10
		for _, suite := range slices.Concat(tls.CipherSuites(), tls.InsecureCipherSuites()) {
			tlsConfig.CipherSuites = append(tlsConfig.CipherSuites, suite.ID)
		}
	}
	if cfg.InsecureSkipTLSVerify {
		log.Printf("WARNING: TLS certificate verification is disabled (OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY). Do not use in production.")
		tlsConfig.InsecureSkipVerify = true //nolint:gosec
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	client.Transport = transport
	return client, nil
}

func warnUnencrypted(cfg config.Config) {
	if slices.ContainsFunc(
		[]string{cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL},
		func(address string) bool { return strings.HasPrefix(strings.ToLower(address), "http://") },
	) {
		log.Printf("WARNING: the OpenGrok login is sent unencrypted, because the OpenGrok address starts with http://.")
	}
}

// maxCAFile is far above the size of all public authorities together.
const maxCAFile = 10 << 20

// loadRoots returns the system's trusted roots plus the certificates in path.
func loadRoots(path string) (*x509.CertPool, error) {
	info, err := os.Stat(path)
	if err == nil && (!info.Mode().IsRegular() || info.Size() > maxCAFile) {
		return nil, fmt.Errorf("OPENGROK_MCP_CA_FILE %q is not a file with certificates: it must be a regular file of at most 10 MB", path)
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("OPENGROK_MCP_CA_FILE cannot be read: %w", err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		log.Printf("WARNING: the system's trusted certificates cannot be loaded: %v", err)
		roots = x509.NewCertPool()
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("OPENGROK_MCP_CA_FILE %q contains no certificate in PEM format", path)
	}
	return roots, nil
}

// tlsRemedy names the setting for a failed TLS connection, the safest first. It
// returns "" if nothing points to TLS.
func tlsRemedy(cfg config.Config, err error) string {
	const lastResort = " Only as a last resort, OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true turns verification off."

	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	var certErr *tls.CertificateVerificationError
	switch {
	case isOldTLSError(err) && !cfg.AllowLegacyTLS:
		return "The server may support only outdated TLS. Ask the user whether to set OPENGROK_MCP_ALLOW_LEGACY_TLS=true."
	case isOldTLSError(err):
		return "Ask the user to check the TLS settings of the OpenGrok server; it may require a client certificate."
	case isDropped(err) && !cfg.AllowLegacyTLS && strings.HasPrefix(strings.ToLower(cfg.OpenGrokAPIBaseURL), "https://"):
		return "Ask the user to check the VPN or proxy, and the address in OPENGROK_MCP_BASE_URL. If the server is old, it may " +
			"support only outdated TLS, which OPENGROK_MCP_ALLOW_LEGACY_TLS=true allows."
	case errors.As(err, &hostErr) && hostErr.Certificate != nil && len(hostErr.Certificate.DNSNames)+len(hostErr.Certificate.IPAddresses) > 0:
		return "Ask the user to use a host name or IP address from the certificate in OPENGROK_MCP_BASE_URL." + lastResort
	case errors.As(err, &hostErr):
		return "Ask the user to get a server certificate that contains the host name as a subject alternative name." + lastResort
	case errors.As(err, &invalidErr):
		return "Ask the user to have the certificate of the OpenGrok server renewed or corrected." + lastResort
	case errors.As(err, &certErr) && cfg.CAFile != "":
		return "The certificates in OPENGROK_MCP_CA_FILE are not enough to trust this server. Ask the user to add those of the issuing " +
			"authority and any intermediate one to that file or, if they use outdated SHA-1 signatures, the server's own certificate." + lastResort
	case errors.As(err, &certErr):
		return "Ask the user to set OPENGROK_MCP_CA_FILE to a PEM file with the certificate of the authority that issued it, " +
			"or with the server's own certificate if it is self-signed." + lastResort
	}
	return ""
}

// isDropped reports whether the server took the connection and then closed it.
// Some servers do that instead of rejecting a TLS version.
func isDropped(err error) bool {
	var opErr *net.OpError
	return errors.Is(err, io.EOF) || errors.As(err, &opErr) && opErr.Op == "read" && !opErr.Timeout()
}

// isOldTLSError reports whether the two sides share no TLS version or cipher.
// crypto/tls has no error type for this, so it looks at the text.
func isOldTLSError(err error) bool {
	text := err.Error()
	return strings.Contains(text, "tls: server selected unsupported protocol version") ||
		strings.Contains(text, "tls: protocol version not supported") ||
		strings.Contains(text, "tls: handshake failure")
}
