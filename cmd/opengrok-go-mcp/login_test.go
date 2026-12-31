// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/zalando/go-keyring"
)

func TestMain(m *testing.M) {
	keyring.MockInit() // never the credential store of the computer
	os.Exit(m.Run())
}

// lockedOpenGrok requires a login. Its password can be changed, and it counts
// the requests with a wrong one.
type lockedOpenGrok struct {
	*httptest.Server
	password atomic.Value
	rejected atomic.Int32
	hold     atomic.Value // func(*http.Request), called before each answer
}

func newLockedOpenGrok(t *testing.T) *lockedOpenGrok {
	t.Helper()
	keyring.MockInit()
	t.Setenv("OPENGROK_MCP_API_TOKEN", "")
	t.Setenv("HOME", t.TempDir()) // no settings file
	grok := &lockedOpenGrok{}
	grok.password.Store("s3cret")
	grok.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold, ok := grok.hold.Load().(func(*http.Request)); ok {
			hold(r)
		}
		user, password, sent := r.BasicAuth()
		if user != "jane" || password != grok.password.Load() {
			if sent {
				grok.rejected.Add(1)
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="grok"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		workingOpenGrok(w, r)
	}))
	t.Cleanup(grok.Close)
	return grok
}

func (g *lockedOpenGrok) config() config.Config { return startupConfig(g.URL + "/source") }

func postLogin(t *testing.T, link, password string, remember bool) string {
	t.Helper()
	form := url.Values{"username": {"jane"}, "password": {password}}
	if remember {
		form.Set("remember", "yes")
	}
	resp, err := http.PostForm(link, form)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

func wantLoginLink(t *testing.T, session *mcp.ClientSession, code string) string {
	t.Helper()
	body, raw := searchCompact(t, session)
	link, _ := body.Details["login_url"].(string)
	if body.ErrorCode != code || !strings.HasPrefix(link, "http://127.0.0.1:") || !strings.Contains(body.Suggestion, link) {
		t.Fatalf("want %s with a link, got: %s", code, raw)
	}
	return link
}

func wantResult(t *testing.T, session *mcp.ClientSession) {
	t.Helper()
	if body, raw := searchCompact(t, session); body.ErrorCode != "" || strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, `"results"`) {
		t.Fatalf("search failed: %s", raw)
	}
}

func TestLoginWithoutRestart(t *testing.T) {
	logs := captureLog(t)
	grok := newLockedOpenGrok(t)
	session := connectClient(t, grok.config())
	link := wantLoginLink(t, session, "AUTH_REQUIRED")

	if page := postLogin(t, link, "wr0ng", true); !strings.Contains(page, "did not accept this login") {
		t.Fatalf("page after a wrong login:\n%s", page)
	}
	if got := grok.rejected.Load(); got != 1 {
		t.Errorf("a wrong login was sent %d times, want 1", got)
	}
	if again := wantLoginLink(t, session, "AUTH_REQUIRED"); again != link {
		t.Error("the link changed after a wrong login")
	}

	if page := postLogin(t, link, "s3cret", false); !strings.Contains(page, "Logged in") {
		t.Fatalf("page after the login:\n%s", page)
	}
	wantResult(t, session)

	wantLoginLink(t, connectClient(t, grok.config()), "AUTH_REQUIRED") // it was not remembered
	for _, secret := range []string{"s3cret", "wr0ng", "amFuZTpzM2NyZXQ", link[strings.LastIndex(link, "/")+1:]} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
}

func TestRememberedLogin(t *testing.T) {
	grok := newLockedOpenGrok(t)
	postLogin(t, wantLoginLink(t, connectClient(t, grok.config()), "AUTH_REQUIRED"), "s3cret", true)
	session := connectClient(t, grok.config())
	wantResult(t, session)

	// HTTP mode shares its login, so it must not take this one.
	shared := grok.config()
	shared.Transport = config.TransportHTTP
	wantLoginLink(t, connectClient(t, shared), "AUTH_REQUIRED")

	// The running server sends the old password once, then offers the page.
	grok.password.Store("changed")
	link := wantLoginLink(t, session, "AUTH_REJECTED")
	wantLoginLink(t, session, "AUTH_REJECTED")
	if got := grok.rejected.Load(); got != 1 {
		t.Errorf("the old login was sent %d times, want 1", got)
	}
	postLogin(t, link, "changed", false)
	wantResult(t, session)
	wantLoginLink(t, connectClient(t, grok.config()), "AUTH_REQUIRED") // the old one is deleted
}

func TestVariableTurnsThePageOff(t *testing.T) {
	grok := newLockedOpenGrok(t)
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Basic jane:wr0ng")
	body, raw := searchCompact(t, connectClient(t, grok.config()))
	if body.ErrorCode != "AUTH_REJECTED" || strings.Contains(raw, "/login/") || !strings.Contains(raw, "OPENGROK_MCP_API_TOKEN") {
		t.Errorf("got %s", raw)
	}
}

// A client that can show links gets the result of the same call.
func TestClientShowsTheLink(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		for _, action := range []string{"accept", "decline"} {
			t.Run(version+" "+action, func(t *testing.T) {
				grok := newLockedOpenGrok(t)
				server, _ := newServer(validated(t, grok.config()), http.DefaultClient)
				clientTransport, serverTransport := mcp.NewInMemoryTransports()
				if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
					t.Fatal(err)
				}
				asked := 0
				client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
					Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
					ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
						asked++
						if req.Params.Mode != "url" || !strings.Contains(req.Params.Message, grok.URL) {
							t.Errorf("request = %+v", req.Params)
						}
						if action == "accept" {
							go postLogin(t, req.Params.URL, "s3cret", false) // the client answers when the page is open
						}
						return &mcp.ElicitResult{Action: action}, nil
					},
				})
				session, err := client.Connect(t.Context(), clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: version})
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()

				body, raw := searchCompact(t, session)
				if asked != 1 {
					t.Errorf("asked %d times, want 1", asked)
				}
				if action == "accept" && body.ErrorCode != "" || action == "decline" && (body.ErrorCode != "AUTH_REQUIRED" || !strings.Contains(raw, "declined")) {
					t.Errorf("got %s", raw)
				}
			})
		}
	}
}

func validated(t *testing.T, cfg config.Config) config.Config {
	t.Helper()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLoginPageOfHTTPMode(t *testing.T) {
	grok := newLockedOpenGrok(t)
	serve := func(change func(cfg *config.Config, address string)) *mcp.ClientSession {
		var handler http.Handler
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
		t.Cleanup(server.Close)
		cfg := grok.config()
		cfg.Transport = config.TransportHTTP
		change(&cfg, server.URL)
		cfg = validated(t, cfg)
		mcpServer, login := newServer(cfg, http.DefaultClient)
		handler = newHTTPHandler(cfg, mcpServer, login)
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	page := func(link string) string {
		resp, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	t.Run("this computer", func(t *testing.T) {
		var address string
		session := serve(func(_ *config.Config, a string) { address = a })
		link := wantLoginLink(t, session, "AUTH_REQUIRED")
		if strings.HasPrefix(link, address) {
			t.Error("the page is on the address of the MCP endpoint, which a proxy can publish")
		}
		if body := page(link); !strings.Contains(body, "Everyone who can reach the MCP server") {
			t.Errorf("page lacks the warning:\n%s", body)
		}
		if _, raw := searchCompact(t, session); !strings.Contains(raw, "Everyone who can reach the MCP server") {
			t.Errorf("error lacks the warning: %s", raw)
		}
		postLogin(t, link, "s3cret", false)
		wantResult(t, session)
	})
	t.Run("other computers", func(t *testing.T) {
		session := serve(func(cfg *config.Config, _ string) { cfg.Listen = "0.0.0.0:8765" })
		body, raw := searchCompact(t, session)
		if body.ErrorCode != "AUTH_REQUIRED" || body.Details["login_url"] != nil || !strings.Contains(body.Suggestion, "opengrok-go-mcp login --http "+grok.URL+"/source") {
			t.Fatalf("got %s", raw)
		}
		// The running server finds a login that the command saved.
		if err := loginStore(validated(t, grok.config()), true).Save("Basic amFuZTpzM2NyZXQ="); err != nil {
			t.Fatal(err)
		}
		wantResult(t, session)
		_, _ = loginStore(validated(t, grok.config()), true).Delete()
	})
	t.Run("other computers with a page", func(t *testing.T) {
		var address string
		session := serve(func(cfg *config.Config, a string) { cfg.Listen, cfg.LoginPageURL, address = "0.0.0.0:8765", a, a })
		link := wantLoginLink(t, session, "AUTH_REQUIRED")
		if !strings.HasPrefix(link, address+"/login/") {
			t.Fatalf("link = %q", link)
		}
		postLogin(t, link, "s3cret", false)
		wantResult(t, session)
	})
}

func TestHTTPClientShowsTheLink(t *testing.T) {
	grok := newLockedOpenGrok(t)
	cfg := grok.config()
	cfg.Transport = config.TransportHTTP
	cfg = validated(t, cfg)
	mcpServer, login := newServer(cfg, http.DefaultClient)
	web := httptest.NewServer(newHTTPHandler(cfg, mcpServer, login))
	defer web.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			for _, want := range []string{"Everyone who can reach", "only on the computer where the MCP server runs"} {
				if !strings.Contains(req.Params.Message, want) {
					t.Errorf("message lacks %q: %s", want, req.Params.Message)
				}
			}
			go postLogin(t, req.Params.URL, "s3cret", false)
			return &mcp.ElicitResult{Action: "accept"}, nil
		},
	})
	connect := func(version string) *mcp.ClientSession {
		session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp"}, &mcp.ClientSessionOptions{ProtocolVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	// Older protocols have no way to ask in a server without sessions.
	wantLoginLink(t, connect("2025-11-25"), "AUTH_REQUIRED")
	wantResult(t, connect("2026-07-28"))
}

func TestLoginWarnings(t *testing.T) {
	cfg := config.Default()
	cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL = "https://a/api/v1", "https://a"
	if got := loginWarnings(cfg, false); len(got) != 0 {
		t.Errorf("warnings = %q, want none", got)
	}
	cfg.OpenGrokWebBaseURL, cfg.LoginPageURL, cfg.InsecureSkipTLSVerify = "HTTP://a", "http://mcp.example.com", true
	got := strings.Join(loginWarnings(cfg, true), "\n")
	for _, want := range []string{"will be shared", "This page is not encrypted", "without encryption", "certificate"} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings lack %q:\n%s", want, got)
		}
	}
	for address, want := range map[string]bool{"127.0.0.1:80": true, "[::1]:80": true, "localhost:80": true, "::1": true, ":80": false, "0.0.0.0:80": false, "10.0.0.1:80": false, "localhost.example.com:80": false} {
		if isLoopback(address) != want {
			t.Errorf("isLoopback(%q) = %t", address, !want)
		}
	}
}

// Calls run while the login is replaced and the tools are registered again.
func TestLoginDuringCalls(t *testing.T) {
	grok := newLockedOpenGrok(t)
	cfg := grok.config()
	cfg.CacheEnabled = true
	session := connectClient(t, cfg)
	postLogin(t, wantLoginLink(t, session, "AUTH_REQUIRED"), "s3cret", false)
	wantResult(t, session)
	for _, password := range []string{"second", "third"} {
		grok.password.Store(password)
		link := wantLoginLink(t, session, "AUTH_REJECTED")
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				for range 5 {
					if body, raw := searchCompact(t, session); body.ErrorCode != "AUTH_REJECTED" && !strings.Contains(raw, `"results"`) {
						t.Errorf("got %s", raw)
					}
				}
			})
		}
		postLogin(t, link, password, false)
		group.Wait()
		wantResult(t, session)
	}
}

// A call that was sent with the old login ends after the user logged in again.
func TestLateRejectionOfTheOldLogin(t *testing.T) {
	grok := newLockedOpenGrok(t)
	session := connectClient(t, grok.config())
	postLogin(t, wantLoginLink(t, session, "AUTH_REQUIRED"), "s3cret", false)
	wantResult(t, session)

	arrived, release := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	grok.hold.Store(func(*http.Request) {
		if held.CompareAndSwap(false, true) {
			close(arrived)
			<-release
		}
	})
	grok.password.Store("changed")
	late := make(chan string, 1)
	go func() {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_search", Arguments: map[string]any{
			"operation": "code", "query": "x", "allow_all_projects": true}})
		if err != nil || res.IsError {
			late <- "failed"
			return
		}
		late <- ""
	}()
	<-arrived
	postLogin(t, wantLoginLink(t, session, "AUTH_REJECTED"), "changed", false)
	close(release)
	if problem := <-late; problem != "" {
		t.Error("the call that ran during the login failed, want it repeated with the new login")
	}
}

func TestLoginCommand(t *testing.T) {
	grok := newLockedOpenGrok(t)
	openBrowserBefore := openBrowser
	defer func() { openBrowser = openBrowserBefore }()
	var out bytes.Buffer
	closed := make(chan struct{})
	defer close(closed)
	openBrowser = func(link string) error {
		if page := postLogin(t, link, "wr0ng", false); !strings.Contains(page, "did not accept") {
			t.Errorf("page after a wrong login:\n%s", page)
		}
		if page := postLogin(t, link, "s3cret", false); !strings.Contains(page, "Logged in") {
			t.Errorf("page after the login:\n%s", page)
		}
		<-closed // like a browser that keeps the command running
		return nil
	}
	if err := runLogin([]string{grok.URL + "/source"}, &out); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`http://127\.0\.0\.1:\d+/login/`).MatchString(out.String()) || strings.Contains(out.String(), "s3cret") {
		t.Errorf("output:\n%s", out.String())
	}
	wantResult(t, connectClient(t, grok.config()))

	out.Reset()
	if err := setup([]string{grok.URL + "/source"}, &out); err != nil { // it uses the saved login
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "OPENGROK_MCP_API_TOKEN") {
		t.Errorf("setup output:\n%s", out.String())
	}

	out.Reset()
	if err := runLogin([]string{"--remove"}, &out); err != nil || !strings.Contains(out.String(), "is deleted") { // the address is saved now
		t.Errorf("error %v, output:\n%s", err, out.String())
	}
	wantLoginLink(t, connectClient(t, grok.config()), "AUTH_REQUIRED")
}

func TestLoginCommandProblems(t *testing.T) {
	newLockedOpenGrok(t)
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"no address":       {nil, "needs the address"},
		"login in address": {[]string{"https://jane:s3cret@host/source"}, "contains an @"},
		"two addresses":    {[]string{"https://host", "s3cret"}, "login takes one address"},
	} {
		t.Run(name, func(t *testing.T) {
			err := runLogin(test.args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
	keyring.MockInitWithError(io.ErrUnexpectedEOF)
	defer keyring.MockInit()
	if err := runLogin([]string{"https://host/source"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no credential store") {
		t.Errorf("error = %v", err)
	}
}

// An account can be locked for a while, so the same login can work again.
func TestSameLoginWorksAgain(t *testing.T) {
	grok := newLockedOpenGrok(t)
	session := connectClient(t, grok.config())
	postLogin(t, wantLoginLink(t, session, "AUTH_REQUIRED"), "s3cret", false)
	wantResult(t, session)
	grok.password.Store("locked")
	link := wantLoginLink(t, session, "AUTH_REJECTED")
	grok.password.Store("s3cret")
	if page := postLogin(t, link, "s3cret", false); !strings.Contains(page, "Logged in") {
		t.Fatalf("page after the login:\n%s", page)
	}
	wantResult(t, session)
}

// A link stays open while the server finds a login that the command saved. If
// the user then logs in on it as somebody else, the server checks again.
func TestLoginThatReplacesAWorkingOne(t *testing.T) {
	grok := newLockedOpenGrok(t)
	session := connectClient(t, grok.config())
	link := wantLoginLink(t, session, "AUTH_REQUIRED")
	if err := loginStore(validated(t, grok.config()), false).Save("Basic amFuZTpzM2NyZXQ="); err != nil {
		t.Fatal(err)
	}
	wantResult(t, session)

	grok.password.Store("other")
	postLogin(t, link, "other", false)
	var checks atomic.Int32
	grok.hold.Store(func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/projects/indexed") {
			checks.Add(1)
		}
	})
	wantResult(t, session)
	if checks.Load() == 0 {
		t.Error("the projects of the new login were not read")
	}
}

func TestLoginAddress(t *testing.T) {
	cfg := config.Default()
	cfg.OpenGrokWebBaseURL, cfg.OpenGrokAPIBaseURL = "https://a/source", "https://a/source/api/v1"
	if got := loginAddress(cfg); got != "https://a/source" {
		t.Errorf("got %q", got)
	}
	cfg.OpenGrokWebBaseURL, cfg.OpenGrokAPIBaseURL = "https://a/source?key=s3cret", "https://api.b/api/v1?key=s3cret"
	if got := loginAddress(cfg); got != "https://a/source and https://api.b/api/v1" {
		t.Errorf("got %q", got)
	}
	if got := loginCommand(cfg, false); strings.Contains(got, "s3cret") {
		t.Errorf("command = %q", got)
	}
}
