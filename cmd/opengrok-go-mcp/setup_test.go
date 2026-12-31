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

	cfg := config.FromEnv()
	if err := cfg.ApplySettingsFile(); err != nil {
		t.Fatal(err)
	}
	if body, text := searchCompact(t, connectClient(t, cfg)); body.ErrorCode != "" {
		t.Errorf("search failed: %s", text)
	}
}

func TestSetupNeverSavesTheLogin(t *testing.T) {
	path := setupHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, password, _ := r.BasicAuth(); password != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		workingOpenGrok(w, r)
	}))
	defer server.Close()
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Basic jane:s3cret")

	var out bytes.Buffer
	if err := setup([]string{server.URL + "/source"}, &out); err != nil {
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
	if !strings.Contains(out.String(), "The login was not saved: set OPENGROK_MCP_API_TOKEN") {
		t.Errorf("output does not say where the login goes:\n%s", out.String())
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
		token    string
		args     []string
		want     []string
		requests int32
	}{
		"login required":   {handler: status(401), want: []string{"requires a login", "opengrok-go-mcp login http", "set OPENGROK_MCP_API_TOKEN"}},
		"login rejected":   {handler: status(401), token: "Bearer nope", want: []string{"rejected the login", "lock the account"}, requests: 1},
		"wrong path":       {handler: status(404), want: []string{"no OpenGrok API", "start page"}},
		"untrusted":        {handler: workingOpenGrok, tls: true, want: []string{"cannot be reached", "--ca-file", "--insecure-skip-tls-verify"}},
		"no connection":    {args: []string{"--allow-legacy-tls"}, want: []string{"cannot be reached", "check the network or VPN, and the address."}},
		"missing CA file":  {handler: workingOpenGrok, args: []string{"--ca-file", "nope.pem"}, want: []string{"--ca-file cannot be read"}},
		"unknown project":  {handler: workingOpenGrok, args: []string{"--default-project", "typo"}, want: []string{`no project "typo"`, "platform"}},
		"unknown projects": {handler: openGrokWith(`["a","b"]`), args: []string{"--default-project", "typo"}, want: []string{`no project "typo"`, "a, b"}},
	} {
		t.Run(name, func(t *testing.T) {
			path := setupHome(t)
			t.Setenv("OPENGROK_MCP_API_TOKEN", test.token)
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

func TestErrorNamesTheSettingsFile(t *testing.T) {
	setupHome(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	path, err := config.SaveServer(config.SavedServer{Address: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.FromEnv()
	if err := cfg.ApplySettingsFile(); err != nil {
		t.Fatal(err)
	}
	if body, text := searchCompact(t, connectClient(t, cfg)); body.ErrorCode != "OPENGROK_API_NOT_FOUND" || !strings.Contains(text, path) {
		t.Errorf("want an error that names %s, got %s", path, text)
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
	for token, want := range map[string]string{
		"Basic jane:s3cret": "refused this login, so these are missing or limited: file lists and project overviews, file outlines, file history.", // the last was skipped
		"":                  "these are missing or limited without a login: file lists and project overviews, file outlines.",
	} {
		path := setupHome(t)
		t.Setenv("OPENGROK_MCP_API_TOKEN", token)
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
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Basic jane:s3cret")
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
		if err := setup([]string{server.URL + "/source"}, &out); err != nil || !strings.Contains(out.String(), "missing or limited: the project list.") {
			t.Errorf("%s refused: error = %v, output:\n%s", refused, err, out.String())
		}
	}
}
