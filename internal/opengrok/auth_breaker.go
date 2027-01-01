// SPDX-License-Identifier: Apache-2.0

package opengrok

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"
)

// AuthRejectedError reports that OpenGrok rejected the configured credentials.
// Once it happens the client sends no further requests with them for the life
// of the process: behind OpenGrok is usually a directory (LDAP/AD), where every
// rejected request counts as a failed login, so startup probes, agent retries
// and reconnects would otherwise lock the account. Restarting the server is the
// deliberate way to try the credentials again.
type AuthRejectedError struct {
	Method string
	Path   string
	At     time.Time
}

func (e *AuthRejectedError) Error() string {
	return fmt.Sprintf(
		"OpenGrok rejected the configured credentials (HTTP 401 on %s %s at %s); no further requests are sent with them until the server restarts",
		e.Method, e.Path, e.At.Format(time.RFC3339),
	)
}

// IsAuthRejection reports whether err is, or wraps, an *AuthRejectedError.
func IsAuthRejection(err error) bool {
	var rejection *AuthRejectedError
	return errors.As(err, &rejection)
}

// AuthRejection returns the credential rejection that stopped this client, or
// nil while its credentials are still accepted (or none are configured).
func (c *Client) AuthRejection() *AuthRejectedError {
	return c.breaker.login.Load().rejected.Load()
}

// SetAuthorizationHeader replaces the login for all further requests, and
// forgets that the earlier one was rejected, even if it is the same.
func (c *Client) SetAuthorizationHeader(value string) {
	c.breaker.login.Store(&loginState{header: strings.TrimSpace(value)})
}

// CopyLogin takes the login of a client for the same address, and whether it
// was rejected, so that a rejected one is not sent again.
func (c *Client) CopyLogin(other *Client) { c.breaker.login.Store(other.breaker.login.Load()) }

type backgroundReadKey struct{}

// BackgroundRead marks the requests made with ctx as reads the caller did not
// ask for. If one of them is rejected, only further background reads stop: a
// server may accept the credentials for search and refuse them for files, and
// an optional read must not take down every tool.
func BackgroundRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundReadKey{}, true)
}

// installAuthBreaker routes the client's requests through an authBreaker. It
// copies the http.Client so a shared one (such
// as http.DefaultClient) is never modified.
func (c *Client) installAuthBreaker() {
	next := c.httpClient.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	c.breaker = &authBreaker{next: next}
	c.breaker.login.Store(&loginState{})
	httpClient := *c.httpClient
	httpClient.Transport = c.breaker
	checkRedirect := httpClient.CheckRedirect
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// net/http drops the login only for another domain. A subdomain, another
		// port or another path can belong to another server.
		if !below(req.URL, c.baseURL) && !below(req.URL, c.webBaseURL) {
			req.Header.Del("Authorization")
		}
		if checkRedirect != nil {
			return checkRedirect(req, via)
		}
		if len(via) >= 10 { // like net/http
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	c.httpClient = &httpClient
}

// below reports whether target is base or an address under it. It can have https
// instead of http, which is what many servers redirect to.
func below(target *url.URL, base string) bool {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Hostname(), target.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		return cmp.Or(u.Port(), map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)])
	}
	same := strings.EqualFold(parsed.Scheme, target.Scheme) && port(parsed) == port(target)
	encrypted := strings.EqualFold(parsed.Scheme, "http") && strings.EqualFold(target.Scheme, "https") &&
		(port(parsed) == port(target) || port(parsed) == "80" && port(target) == "443")
	root := strings.TrimRight(path.Clean("/"+parsed.Path), "/")
	where := path.Clean("/" + target.Path)
	return (same || encrypted) && (where == root || strings.HasPrefix(where, root+"/"))
}

// authBreaker is an http.RoundTripper that stops all traffic after the first
// response rejecting the credentials, and answers every later request with
// that same rejection without contacting the server. A rejected background read
// stops only the background reads.
type authBreaker struct {
	next  http.RoundTripper
	login atomic.Pointer[loginState]
}

// loginState is a login and what became of it. A new login gets a new one.
type loginState struct {
	header             string
	rejected           atomic.Pointer[AuthRejectedError]
	backgroundRejected atomic.Pointer[AuthRejectedError]
}

func (b *authBreaker) RoundTrip(req *http.Request) (*http.Response, error) {
	login := b.login.Load()
	if sent := req.Header.Get("Authorization"); sent != login.header {
		// The login was replaced after this request was built, or a redirect
		// dropped it. The result says nothing about the new one, and the old one
		// may have been rejected, so it is not sent again.
		login = &loginState{}
		if sent != "" {
			login.rejected.Store(&AuthRejectedError{Method: req.Method, Path: req.URL.Path, At: time.Now()})
		}
	}
	rejected, rejection := &login.rejected, login.rejected.Load()
	if rejection == nil && req.Context().Value(backgroundReadKey{}) != nil {
		rejected, rejection = &login.backgroundRejected, login.backgroundRejected.Load()
	}
	if rejection != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, rejection
	}

	resp, err := b.next.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !credentialsRejected(req, resp) {
		return resp, err
	}

	rejection = &AuthRejectedError{Method: req.Method, Path: req.URL.Path, At: time.Now()}
	if !rejected.CompareAndSwap(nil, rejection) {
		rejection = rejected.Load()
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return nil, rejection
}

// credentialsRejected reports whether a 401 rejects the credentials themselves
// rather than restricting one endpoint. An authentication layer (Apache,
// Tomcat) answers rejected credentials with a challenge for the scheme that was
// sent, e.g. `WWW-Authenticate: Basic realm="..."`. OpenGrok's own per-endpoint
// API-token check can answer a bare 401 even when the credentials are valid, so
// that does not count — except on search, which OpenGrok never restricts to API
// tokens.
func credentialsRejected(req *http.Request, resp *http.Response) bool {
	scheme, _, ok := strings.Cut(strings.TrimSpace(req.Header.Get("Authorization")), " ")
	if !ok {
		return false
	}
	for _, header := range resp.Header.Values("WWW-Authenticate") {
		for _, challenge := range strings.Split(header, ",") {
			token, _, _ := strings.Cut(strings.TrimSpace(challenge), " ")
			if !strings.Contains(token, "=") && strings.EqualFold(token, scheme) {
				return true
			}
		}
	}
	return strings.HasSuffix(req.URL.Path, "/search")
}
