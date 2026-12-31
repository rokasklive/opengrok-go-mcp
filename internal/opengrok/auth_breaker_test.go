// SPDX-License-Identifier: Apache-2.0

package opengrok

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const emptySearchJSON = `{"resultCount":0,"startDocument":0,"endDocument":0,"results":{}}`

// countingServer counts every request that reaches it.
func countingServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func rejectWithBasicChallenge(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("WWW-Authenticate", `Basic realm="EIS opengrok"`)
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

func TestAuthBreakerStopsAfterFirstRejection(t *testing.T) {
	server, requests := countingServer(t, rejectWithBasicChallenge)
	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithWebBaseURL(server.URL+"/source"),
		WithBasicAuthToken("dXNlcjp3cm9uZw=="),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond}),
	)
	ctx := context.Background()

	_, err := client.ListProjects(ctx)
	var rejection *AuthRejectedError
	if !errors.As(err, &rejection) {
		t.Fatalf("ListProjects() error = %v, want *AuthRejectedError", err)
	}
	if rejection.Path != "/api/v1/projects/indexed" || rejection.Method != http.MethodGet {
		t.Fatalf("rejection = %+v, want GET /api/v1/projects/indexed", rejection)
	}

	// Every later request, on any endpoint, fails without reaching the server.
	if _, err := client.Search(ctx, SearchRequest{Query: "test", Mode: ModeFullText, Limit: 1}); !IsAuthRejection(err) {
		t.Fatalf("Search() error = %v, want the cached rejection", err)
	}
	if _, err := client.FileContent(ctx, "platform", "src/a.go"); !IsAuthRejection(err) {
		t.Fatalf("FileContent() error = %v, want the cached rejection", err)
	}
	if _, err := client.ScrapeProjects(ctx); !IsAuthRejection(err) {
		t.Fatalf("ScrapeProjects() error = %v, want the cached rejection", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests sent = %d, want 1: no retry and nothing after the rejection", got)
	}
	if client.AuthRejection() != rejection {
		t.Fatalf("AuthRejection() = %v, want the first rejection", client.AuthRejection())
	}
}

// OpenGrok's per-endpoint API-token check answers a bare 401 even with valid
// credentials; that must not stop the client.
func TestAuthBreakerIgnoresBare401OnRestrictedEndpoint(t *testing.T) {
	server, requests := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects/indexed":
			http.Error(w, "API token required", http.StatusUnauthorized)
		case "/api/v1/search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(emptySearchJSON))
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("dXNlcjpwYXNz"))
	ctx := context.Background()

	_, err := client.ListProjects(ctx)
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusUnauthorized || IsAuthRejection(err) {
		t.Fatalf("ListProjects() error = %v, want a plain 401 StatusError", err)
	}
	if _, err := client.Search(ctx, SearchRequest{Query: "test", Mode: ModeFullText, Limit: 1}); err != nil {
		t.Fatalf("Search() error = %v, want success", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests sent = %d, want 2", got)
	}
	if client.AuthRejection() != nil {
		t.Fatalf("AuthRejection() = %v, want nil", client.AuthRejection())
	}
}

// Search is never restricted to API tokens, so a 401 there rejects the
// credentials even without a challenge header.
func TestAuthBreakerTripsOnBare401FromSearch(t *testing.T) {
	server, requests := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	})
	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("dXNlcjp3cm9uZw=="))
	ctx := context.Background()

	if _, err := client.Search(ctx, SearchRequest{Query: "test", Mode: ModeFullText, Limit: 1}); !IsAuthRejection(err) {
		t.Fatalf("Search() error = %v, want *AuthRejectedError", err)
	}
	if _, err := client.ListProjects(ctx); !IsAuthRejection(err) {
		t.Fatalf("ListProjects() error = %v, want the cached rejection", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests sent = %d, want 1", got)
	}
}

func TestAuthBreakerIgnoresForbidden(t *testing.T) {
	server, requests := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="EIS opengrok"`)
		http.Error(w, "Forbidden", http.StatusForbidden)
	})
	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("dXNlcjpwYXNz"))
	ctx := context.Background()

	for range 2 {
		if _, err := client.ListProjects(ctx); err == nil || IsAuthRejection(err) {
			t.Fatalf("ListProjects() error = %v, want a plain 403 StatusError", err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests sent = %d, want 2: a 403 does not reject the credentials", got)
	}
}

func TestAuthBreakerNeedsConfiguredCredentials(t *testing.T) {
	server, requests := countingServer(t, rejectWithBasicChallenge)
	client := NewClient(server.URL+"/api/v1", server.Client())
	ctx := context.Background()

	for range 2 {
		if _, err := client.ListProjects(ctx); err == nil || IsAuthRejection(err) {
			t.Fatalf("ListProjects() error = %v, want a plain 401 StatusError", err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests sent = %d, want 2: without credentials there is no login to protect", got)
	}
	if client.AuthRejection() != nil {
		t.Fatalf("AuthRejection() = %v, want nil", client.AuthRejection())
	}
}

func TestAuthBreakerLeavesSharedHTTPClientUntouched(t *testing.T) {
	shared := &http.Client{}
	_ = NewClient("https://grok.example.com/api/v1", shared, WithBasicAuthToken("dXNlcjpwYXNz"))
	if shared.Transport != nil {
		t.Fatalf("shared client Transport = %T, want it left nil", shared.Transport)
	}
}

// A read nobody asked for must not take down the tools, but its rejections must
// not pile up as failed logins either.
func TestAuthBreakerKeepsBackgroundRejectionsSeparate(t *testing.T) {
	server, requests := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/search" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(emptySearchJSON))
			return
		}
		rejectWithBasicChallenge(w, r)
	})
	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithWebBaseURL(server.URL+"/source"),
		WithBasicAuthToken("dXNlcjpwYXNz"),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond}),
	)
	ctx := context.Background()

	for range 2 {
		if _, err := client.FileContent(BackgroundRead(ctx), "platform", "src/a.go"); !IsAuthRejection(err) {
			t.Fatalf("background FileContent() error = %v, want *AuthRejectedError", err)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests sent = %d, want 1: no retry, no fallback, no second background read", got)
	}
	if client.AuthRejection() != nil {
		t.Fatalf("AuthRejection() = %v, want nil after a background read", client.AuthRejection())
	}
	if _, err := client.Search(ctx, SearchRequest{Query: "test", Mode: ModeFullText, Limit: 1}); err != nil {
		t.Fatalf("Search() error = %v, want success", err)
	}

	// A read the caller asked for still stops everything.
	if _, err := client.FileContent(ctx, "platform", "src/a.go"); !IsAuthRejection(err) {
		t.Fatalf("FileContent() error = %v, want *AuthRejectedError", err)
	}
	if client.AuthRejection() == nil {
		t.Fatal("AuthRejection() = nil, want the rejection")
	}
}

// A request that was built before the login was replaced must not send the old
// one again, because it may have been rejected.
func TestAuthBreakerDoesNotSendAReplacedLogin(t *testing.T) {
	server, requests := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(emptySearchJSON))
	})
	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("old"))
	late, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/search", nil)
	if err != nil {
		t.Fatal(err)
	}
	client.addAuth(late)
	client.SetAuthorizationHeader("Basic new")
	if _, err := client.httpClient.Do(late); !IsAuthRejection(err) || requests.Load() != 0 {
		t.Errorf("error = %v after %d requests, want a rejection without a request", err, requests.Load())
	}
	if client.AuthRejection() != nil {
		t.Error("the new login counts as rejected")
	}
}

func TestLoginIsNotSentAfterARedirectWithoutEncryption(t *testing.T) {
	var got atomic.Value
	plain := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got.Store(r.URL.Path + " " + r.Header.Get("Authorization"))
	}))
	defer plain.Close()
	for _, start := range []func(http.Handler) *httptest.Server{httptest.NewTLSServer, httptest.NewServer} {
		first := start(http.RedirectHandler(plain.URL+"/", http.StatusFound))
		defer first.Close()
		client := NewClient(first.URL+"/api/v1", first.Client(), WithBasicAuthToken("secret"))
		_, _ = client.ListProjects(t.Context())
		if got.Load() != "/ " {
			t.Errorf("from %s: got %q, want no login", first.URL, got.Load())
		}
	}
}

func TestLoginStaysBelowTheAddress(t *testing.T) {
	for target, want := range map[string]bool{
		"https://grok.example/source/xref/a":      true,
		"https://grok.example/source":             true,
		"https://GROK.example:443/source/":        true,
		"https://grok.example/source/api/v1/x":    true,
		"https://grok.example/sourceful":          false,
		"https://grok.example/source/../other":    false,
		"https://grok.example/source/%2e%2e/othe": false,
		"https://grok.example/":                   false,
		"https://grok.example:8443/source/x":      false,
		"https://sub.grok.example/source/x":       false,
		"https://other.example/source/x":          false,
		"http://grok.example/source/x":            false,
	} {
		parsed, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		if got := below(parsed, "https://grok.example/source"); got != want {
			t.Errorf("%s: %t, want %t", target, got, want)
		}
	}
	encrypted, _ := url.Parse("https://grok.example/source/x")
	if !below(encrypted, "http://grok.example/source") || below(encrypted, "http://grok.example:8080/source") ||
		!below(&url.URL{Scheme: "https", Host: "grok.example:8080", Path: "/source/x"}, "http://grok.example:8080/source") {
		t.Error("only the usual ports may change with https")
	}
}

// Two servers on one host differ only in the port or the path.
func TestRedirectDoesNotCarryTheLoginToAnotherServer(t *testing.T) {
	var received atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store("other got " + r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer other.Close()
	target := ""
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/source/api/") {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		received.Store(r.URL.Path + " got " + r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer first.Close()
	for redirect, want := range map[string]string{
		other.URL + "/source/x": "other got ",
		first.URL + "/other/x":  "/other/x got ",
		first.URL + "/source/x": "/source/x got Basic mine",
	} {
		target = redirect
		client := NewClient(first.URL+"/source/api/v1", nil, WithWebBaseURL(first.URL+"/source"), WithAuthorizationHeader("Basic mine"))
		_, _ = client.Search(t.Context(), SearchRequest{Projects: []string{"p"}, Query: "q", Mode: ModeFullText})
		if got := received.Load(); got != want {
			t.Errorf("redirect to %s: %q, want %q", redirect, got, want)
		}
	}
}
