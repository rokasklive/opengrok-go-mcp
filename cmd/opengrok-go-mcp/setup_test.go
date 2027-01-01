// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/zalando/go-keyring"
)

// setupHome isolates the settings file and returns its path.
func setupHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENGROK_MCP_BASE_URL", "")
	t.Setenv("OPENGROK_MCP_API_TOKEN", "")
	return filepath.Join(home, ".config", "opengrok-go-mcp", "config.json")
}

func openGrokWith(projects string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/projects/indexed") {
			_, _ = fmt.Fprint(w, projects)
			return
		}
		workingOpenGrok(w, r)
	}
}

func TestSetupThenServerWorksWithoutVariables(t *testing.T) {
	path := setupHome(t)
	server := httptest.NewServer(openGrokWith(`["platform","tools"]`))
	defer server.Close()

	var out bytes.Buffer
	// Flags work on both sides of the address, which is copied from a browser.
	if err := setup([]string{"--allow-legacy-tls", server.URL + "/source/?q=x#top", "--default-project", "tools"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Projects (2): platform, tools", path, "address: " + server.URL + "/source\n", "default project: tools", "outdated TLS: allowed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}

	wantResult(t, savedSession(t, nil))
}

func TestSetupAsksForTheLogin(t *testing.T) {
	grok := newLockedOpenGrok(t)
	path := setupHome(t)
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Basic amFuZTpzM2NyZXQ=") // it would work, but clients do not use it for a saved server
	asked := 0
	useBrowser(t, func(link string) {
		asked++
		if grok.rejected.Load() != 0 {
			t.Error("setup sent a login before it asked for one")
		}
		postLogin(t, link, "s3cret", false)
	})
	var out bytes.Buffer
	if err := setup([]string{grok.URL + "/source", "--name", "work"}, &out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"s3cret", "jane", "Basic", "amFuZTpzM2NyZXQ"} {
		if strings.Contains(string(data)+out.String(), secret) {
			t.Errorf("%q in the file or output:\n%s\n%s", secret, data, out.String())
		}
	}
	for _, want := range []string{"requires a login", "name: work", "login: in the credential store", "OPENGROK_MCP_API_TOKEN is set here, but"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	wantResult(t, savedSession(t, nil))

	// The login stays with the address, and another address does not get it.
	if err := setup([]string{grok.URL + "/source/", "--default-project", "platform"}, &out); err != nil || asked != 1 {
		t.Errorf("error %v, asked %d times, want 1", err, asked)
	}
	other := newRecordingOpenGrok(t, "other")
	if err := setup([]string{other.URL + "/source"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := other.logins(); got != "" {
		t.Errorf("the other address received %q", got)
	}
	if err := setup([]string{grok.URL + "/source"}, &out); err != nil || asked != 2 {
		t.Errorf("the old login came back with the address: %v, asked %d times", err, asked)
	}
}

func TestSetupReplacesARejectedLogin(t *testing.T) {
	grok := newLockedOpenGrok(t)
	password := "s3cret"
	useBrowser(t, func(link string) { postLogin(t, link, password, false) })
	if err := setup([]string{grok.URL + "/source"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	password = "changed"
	grok.password.Store(password)
	var out bytes.Buffer
	if err := setup([]string{grok.URL + "/source"}, &out); err != nil || !strings.Contains(out.String(), "rejected the saved login") {
		t.Errorf("error %v, output:\n%s", err, out.String())
	}
	if got := grok.rejected.Load(); got != 1 {
		t.Errorf("the old login was sent %d times, want 1", got)
	}
	wantResult(t, savedSession(t, nil))
}

func TestSetupNeedsANameForASecondServer(t *testing.T) {
	setupHome(t)
	server := httptest.NewServer(http.HandlerFunc(workingOpenGrok))
	defer server.Close()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := setup(append([]string{server.URL + "/source"}, args...), &out)
		return out.String(), err
	}
	for _, args := range [][]string{nil, {"--name", "work"}} {
		if _, err := run(args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "default, work") || !strings.Contains(err.Error(), "--name") {
		t.Errorf("error = %v", err)
	}
	if _, err := run("--name", "My Server"); err == nil || !strings.Contains(err.Error(), "a-z") {
		t.Errorf("error = %v", err)
	}
	if out, err := run("--name", "work"); err != nil || !strings.Contains(out, "Saved servers: default, work.") {
		t.Errorf("error %v, output:\n%s", err, out)
	}
}

func TestSetupRefusesALoginInAnArgument(t *testing.T) {
	path := setupHome(t)
	for _, args := range [][]string{
		{"https://jane:s3cret@host.example/source"},
		{"https://jane:s3c?s3cret@host.example/source"},
		{"https://host.example/api/v1", "--web-base-url", "https://jane:s3cret@host.example"},
		{"https://host.example/source", "Basic jane:s3cret"},
		{"https://jane:s3cret%zz"},
	} {
		err := setup(args, &bytes.Buffer{})
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%d args: error = %v, want one without the login", len(args), err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file was written: %v", err)
	}
}

func TestFailedSetupSaysWhatToChangeAndSavesNothing(t *testing.T) {
	var requests atomic.Int32
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(code)
		}
	}
	for name, test := range map[string]struct {
		handler  http.HandlerFunc
		tls      bool
		args     []string
		want     []string
		requests int32
	}{
		"wrong path":       {handler: status(404), want: []string{"no OpenGrok API", "start page"}},
		"untrusted":        {handler: workingOpenGrok, tls: true, want: []string{"cannot be reached", "--ca-file", "--insecure-skip-tls-verify"}},
		"no connection":    {args: []string{"--allow-legacy-tls"}, want: []string{"cannot be reached", "check the network or VPN, and the address."}},
		"missing CA file":  {handler: workingOpenGrok, args: []string{"--ca-file", "nope.pem"}, want: []string{"--ca-file cannot be read"}},
		"unknown project":  {handler: workingOpenGrok, args: []string{"--default-project", "typo"}, want: []string{`no project "typo"`, "platform"}},
		"unknown projects": {handler: openGrokWith(`["a","b"]`), args: []string{"--default-project", "typo"}, want: []string{`no project "typo"`, "a, b"}},
	} {
		t.Run(name, func(t *testing.T) {
			path := setupHome(t)
			start := httptest.NewServer
			if test.tls {
				start = httptest.NewTLSServer
			}
			server := start(test.handler)
			defer server.Close()
			if test.handler == nil {
				server.Close()
			}
			requests.Store(0)

			err := setup(append([]string{server.URL + "/source"}, test.args...), &bytes.Buffer{})
			if err == nil {
				t.Fatal("want an error")
			}
			for _, want := range append(test.want, "nothing was saved") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, err)
				}
			}
			for _, unwanted := range []string{"OPENGROK_MCP_CA_FILE", "OPENGROK_MCP_BASE_URL", "restart", "call the tool"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error is worded for a server (%q): %v", unwanted, err)
				}
			}
			if test.requests > 0 && requests.Load() != test.requests {
				t.Errorf("requests = %d, want %d", requests.Load(), test.requests)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a file was written: %v", err)
			}
		})
	}
}

func TestSetupShowsTheLogItRefersTo(t *testing.T) {
	setupHome(t)
	logs := captureLog(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound) // as a sign-in page without cookies does
	}))
	defer server.Close()
	err := setup([]string{server.URL + "/source"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the lines above have the details") || !strings.Contains(logs.String(), "stopped after 10 redirects") {
		t.Errorf("error = %v, log:\n%s", err, logs.String())
	}
}

// Go reads the proxy variables once per process, so setup runs in a new one.
func TestSetupMentionsTheProxy(t *testing.T) {
	const address = "http://opengrok.invalid/source"
	if os.Getenv("TEST_SETUP_PROXY") != "" {
		if err := setup([]string{address}, os.Stdout); err != nil {
			t.Fatal(err)
		}
		return
	}
	setupHome(t)
	proxy := httptest.NewServer(http.HandlerFunc(workingOpenGrok))
	defer proxy.Close()
	command := exec.Command(os.Args[0], "-test.run=^TestSetupMentionsTheProxy$")
	command.Env = append(os.Environ(), "TEST_SETUP_PROXY=1", "NO_PROXY=", "no_proxy=", "http_proxy=",
		"HTTP_PROXY="+strings.Replace(proxy.URL, "://", "://jane:s3cret@", 1))
	out, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "uses the proxy in HTTP_PROXY") || strings.Contains(string(out), "s3cret") {
		t.Errorf("error = %v, output:\n%s", err, out)
	}
}

func TestSetupNeedsAnAddress(t *testing.T) {
	setupHome(t)
	for _, args := range [][]string{nil, {""}, {"host.example/source"}} {
		if err := setup(args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "address") {
			t.Errorf("setup(%q) = %v", args, err)
		}
	}
}

func TestLongProjectListIsCut(t *testing.T) {
	if got := listProjects(make([]string, maxListedProjects+3)); !strings.HasSuffix(got, "and 3 more") {
		t.Errorf("got %q", got)
	}
}

func TestErrorNamesThePageForASavedServer(t *testing.T) {
	setupHome(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	saveServer(t, config.SavedServer{Name: "work", Address: server.URL})
	body, text := searchCompact(t, savedSession(t, nil))
	if body.ErrorCode != "OPENGROK_API_NOT_FOUND" || !strings.Contains(body.Suggestion, "page that the tool opengrok_servers opens") || strings.Contains(text, "OPENGROK_MCP_") || strings.Contains(text, "opengrok-go-mcp setup") {
		t.Errorf("got %s", text)
	}

	// Over HTTP there is no page, so the error names the command.
	problem := &mcpserver.Error{Code: mcpserver.CodeUnreachable, Suggestion: "Ask the user to check it." + lastResort}
	cfg := config.Config{Transport: config.TransportHTTP, Saved: config.NewSaved("", "work")}
	if got := inSavedTerms(cfg, problem).(*mcpserver.Error).Suggestion; !strings.Contains(got, "opengrok-go-mcp setup <address> --name work") || !strings.Contains(got, "--insecure-skip-tls-verify") {
		t.Errorf("over HTTP: %s", got)
	}
	cfg.Transport = config.TransportStdio
	if got := inSavedTerms(cfg, problem).(*mcpserver.Error).Suggestion; !strings.Contains(got, "opengrok_servers") || !strings.Contains(got, "\"Do not check the certificate\"") {
		t.Errorf("over stdio: %s", got)
	}
}

func TestSetupNamesTheAddressWithALogin(t *testing.T) {
	const clean, login = "https://host/api/v1", "https://reader:hunter2@host/source"
	for want, args := range map[string][]string{
		"saved: the address contains":    {login},
		"saved: --web-base-url contains": {clean, "--web-base-url", login},
	} {
		err := setup(args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("error = %v, want %q without the login", err, want)
		}
	}
}

func TestSetupSaysWhatTheLoginMayNotDo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/projects/indexed") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/list") || strings.HasSuffix(r.URL.Path, "/file/defs") {
			w.Header().Set("WWW-Authenticate", `Basic realm="files"`) // the client then stops asking
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/search") {
			_, _ = fmt.Fprint(w, `{"resultCount":1,"startDocument":0,"endDocument":0,"results":{"/platform/a.go":[{"line":"test","lineNumber":"1"}]}}`)
			return
		}
		if r.URL.Path == "/source/" || r.URL.Path == "/source" {
			_, _ = fmt.Fprint(w, `<select id="project"><option value="platform">platform</option></select>`)
			return
		}
		workingOpenGrok(w, r)
	}))
	defer server.Close()
	keyring.MockInit()
	for token, want := range map[string]string{
		"Basic jane:s3cret": "refused this login, so these are missing or limited: file lists and project overviews, file outlines, file history.", // the last was skipped
		"":                  "these are missing or limited without a login: file lists and project overviews, file outlines.",
	} {
		path := setupHome(t)
		if token != "" {
			saved := saveServer(t, config.SavedServer{Address: server.URL + "/source"})
			saveServerLogin(t, saved, token)
		}
		var out bytes.Buffer
		if err := setup([]string{server.URL + "/source", "--default-project", "platform"}, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) || token == "" && strings.Contains(out.String(), "refused this login") {
			t.Errorf("login %t: want %q in\n%s", token != "", want, out.String())
		}
		if !strings.Contains(out.String(), "opengrok://capabilities explains each") {
			t.Errorf("login %t: nothing says where the operations are named:\n%s", token != "", out.String())
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the connection was not saved: %v", err)
		}
	}
}

func TestSetupSaysThatTheProjectListWasRefused(t *testing.T) {
	setupHome(t)
	for _, refused := range []string{"/source/api/v1/projects/indexed", "/source/"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == refused:
				w.WriteHeader(http.StatusForbidden)
			case strings.HasSuffix(r.URL.Path, "/projects/indexed"):
				_, _ = fmt.Fprint(w, "[]")
			default:
				workingOpenGrok(w, r) // the web UI has no list either
			}
		}))
		defer server.Close()
		var out bytes.Buffer
		if err := setup([]string{server.URL + "/source"}, &out); err != nil || !strings.Contains(out.String(), "missing or limited without a login: the project list.") {
			t.Errorf("%s refused: error = %v, output:\n%s", refused, err, out.String())
		}
	}
}
