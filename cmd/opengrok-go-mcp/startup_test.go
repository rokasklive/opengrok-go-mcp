// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
)

const testToken = "c2VjcmV0LXRva2Vu"

func startupConfig(apiURL string) config.Config {
	cfg := config.Default()
	cfg.OpenGrokAPIBaseURL = apiURL
	cfg.RetryBaseDelay = time.Millisecond
	return cfg
}

// connectClient validates cfg as run() does and connects a client.
func connectClient(t *testing.T, cfg config.Config) *mcp.ClientSession {
	t.Helper()
	var server *mcp.Server
	if err := cfg.Validate(); err != nil {
		server = newInvalidConfigServer(cfg, err)
	} else if httpClient, err := newHTTPClient(cfg); err != nil {
		server = newInvalidConfigServer(cfg, err)
	} else {
		server, _ = newServer(cfg, httpClient)
	}
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func call(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (mcpserver.ToolErrorBody, string) {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s) error = %v, want a tool result", name, err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var body mcpserver.ToolErrorBody
	if structured, err := json.Marshal(res.StructuredContent); err == nil {
		_ = json.Unmarshal(structured, &body)
	}
	return body, string(raw)
}

func searchCompact(t *testing.T, session *mcp.ClientSession) (mcpserver.ToolErrorBody, string) {
	t.Helper()
	return call(t, session, "opengrok_search", map[string]any{
		"operation": "code", "query": "x", "allow_all_projects": true,
	})
}

// logBuffer can be read while background checks of other servers still log.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	logs := &logBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return logs
}

func workingOpenGrok(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/source/api/v1/projects/indexed":
		_, _ = w.Write([]byte(`["platform"]`))
	case "/source/api/v1/search":
		_, _ = w.Write([]byte(`{"resultCount":0,"startDocument":0,"endDocument":0,"results":{}}`))
	default:
		http.NotFound(w, r)
	}
}

func TestFailedStartupIsReportedByTools(t *testing.T) {
	respond := func(handler http.HandlerFunc) string {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server.URL + "/source/api/v1"
	}
	status := func(code int) string {
		return respond(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
	}
	html := respond(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>Sign in</html>")) })
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(workingOpenGrok))
	t.Cleanup(tlsServer.Close)
	closed := httptest.NewServer(nil)
	closed.Close()

	tests := map[string]struct {
		url, token string
		code       string
		want       []string
	}{
		"no URL":               {"", "", mcpserver.CodeConfigInvalid, []string{"OPENGROK_MCP_BASE_URL"}},
		"URL without scheme":   {"host/" + testToken + "/api/v1", "", mcpserver.CodeConfigInvalid, []string{"OPENGROK_MCP_BASE_URL", "https://"}},
		"URL does not parse":   {"https://host:" + testToken + "/api/v1", "", mcpserver.CodeConfigInvalid, []string{"OPENGROK_MCP_BASE_URL"}},
		"token without scheme": {"https://host/api/v1", testToken, mcpserver.CodeConfigInvalid, []string{"OPENGROK_MCP_API_TOKEN", "Bearer"}},
		"unknown host":         {"https://opengrok.invalid/source/", "", mcpserver.CodeUnreachable, []string{"https://opengrok.invalid/source/api/v1", "VPN", "OPENGROK_MCP_BASE_URL"}},
		"refused":              {closed.URL + "/api/v1", "", mcpserver.CodeUnreachable, []string{"refused", "VPN"}},
		"untrusted TLS":        {tlsServer.URL + "/source/api/v1", "", mcpserver.CodeUnreachable, []string{"unknown authority", "OPENGROK_MCP_CA_FILE"}},
		"server error":         {status(http.StatusInternalServerError), "", mcpserver.CodeUnreachable, []string{"500"}},
		"wrong path":           {status(http.StatusNotFound), "", mcpserver.CodeAPINotFound, []string{"404", "/source/api/v1", "OPENGROK_MCP_BASE_URL"}},
		"login page":           {html, "", mcpserver.CodeAPINotFound, []string{"JSON", "OPENGROK_MCP_BASE_URL", "OPENGROK_MCP_API_TOKEN"}},
		"login required":       {status(http.StatusUnauthorized), "", mcpserver.CodeAuthRequired, []string{"401", "OPENGROK_MCP_API_TOKEN"}},
		"login not allowed":    {status(http.StatusForbidden), "Basic " + testToken, mcpserver.CodeAuthRequired, []string{"403", "does not allow"}},
	}
	surfaces := map[string]struct {
		tool string
		args map[string]any
	}{
		config.ToolSurfaceCompact: {"opengrok_search", map[string]any{"operation": "code", "query": "x"}},
		config.ToolSurfaceFull:    {"search_code", map[string]any{"query": "x"}},
		config.ToolSurfaceGateway: {"opengrok_call", map[string]any{"operation": "search.code", "input": map[string]any{"query": "x"}}},
	}
	for name, tt := range tests {
		for surface, search := range surfaces {
			t.Run(name+"/"+surface, func(t *testing.T) {
				t.Setenv("OPENGROK_MCP_API_TOKEN", tt.token)
				cfg := startupConfig(tt.url)
				cfg.ToolSurface = surface
				session := connectClient(t, cfg)

				body, raw := call(t, session, search.tool, search.args)
				if body.ErrorCode != tt.code {
					t.Fatalf("error_code = %q, want %q: %s", body.ErrorCode, tt.code, raw)
				}
				for _, want := range tt.want {
					if !strings.Contains(body.Message+body.Suggestion, want) {
						t.Errorf("error should mention %q: %s", want, raw)
					}
				}
				if strings.Contains(raw, testToken) {
					t.Errorf("error contains a credential: %s", raw)
				}

				_, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://capabilities"})
				if err == nil || !strings.Contains(err.Error(), tt.code) {
					t.Errorf("ReadResource() error = %v, want %s", err, tt.code)
				}
			})
		}
	}
}

func TestToolsWorkOnceOpenGrokIsReachable(t *testing.T) {
	var up atomic.Bool
	opengrokServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		workingOpenGrok(w, r)
	}))
	defer opengrokServer.Close()

	cfg := startupConfig(opengrokServer.URL + "/source/api/v1")
	cfg.ToolSurface = config.ToolSurfaceFull
	session := connectClient(t, cfg)
	args := map[string]any{"query": "x"}

	if body, raw := call(t, session, "search_code", args); body.ErrorCode != mcpserver.CodeUnreachable {
		t.Fatalf("before: %s", raw)
	}
	up.Store(true)
	if body, raw := call(t, session, "search_code", args); body.ErrorCode != "" {
		t.Fatalf("after: %s", raw)
	}

	// /list answers 404, so list_files must be gone, and say so if called.
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	if names["list_files"] || !names["search_code"] {
		t.Errorf("tools = %v, want search_code without list_files", names)
	}
	body, raw := call(t, session, "list_files", map[string]any{"project": "platform"})
	if body.ErrorCode != "TOOL_UNAVAILABLE" {
		t.Errorf("list_files: %s", raw)
	}
}

func TestStartupDoesNotWaitForOpenGrok(t *testing.T) {
	release := make(chan struct{})
	var requests atomic.Int32
	opengrokServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-release
		workingOpenGrok(w, r)
	}))
	defer opengrokServer.Close()

	session := connectClient(t, startupConfig(opengrokServer.URL+"/source/api/v1"))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatalf("ListTools() = %v, %v; want all four compact tools at once", tools, err)
	}

	// Calls made meanwhile share the attempt that is already running.
	results := make(chan string, 3)
	for range 3 {
		go func() {
			body, _ := searchCompact(t, session)
			results <- body.ErrorCode
		}()
	}
	time.Sleep(100 * time.Millisecond)
	if got := requests.Load(); got != 1 {
		t.Errorf("requests while waiting = %d, want 1", got)
	}
	close(release)
	for range 3 {
		if code := <-results; code != "" {
			t.Errorf("error_code = %q, want a result", code)
		}
	}
}

func TestBasicLoginWorksInBothFormsAndIsNeverShown(t *testing.T) {
	const user, password = `CORP\jonė`, "s3cret: with-€"
	encoded := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))

	for form, value := range map[string]string{"plain": user + ":" + password, "encoded": encoded} {
		for result, accepted := range map[string]string{"": password, "AUTH_REJECTED": "another"} {
			t.Run(form+result, func(t *testing.T) {
				logs := captureLog(t)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if u, p, ok := r.BasicAuth(); !ok || u != user || p != accepted {
						w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					workingOpenGrok(w, r)
				}))
				defer server.Close()

				t.Setenv("OPENGROK_MCP_API_TOKEN", "Basic "+value)
				cfg := startupConfig(server.URL + "/source/api/v1")
				cfg.Debug = true
				body, raw := searchCompact(t, connectClient(t, cfg))
				if body.ErrorCode != result {
					t.Fatalf("error_code = %q, want %q: %s", body.ErrorCode, result, raw)
				}
				if !strings.Contains(logs.String(), "/search") && result == "" {
					t.Fatal("no debug log captured")
				}
				for _, secret := range []string{"s3cret", encoded} {
					if strings.Contains(raw+logs.String(), secret) {
						t.Errorf("%q appears in the result or log", secret)
					}
				}
			})
		}
	}
}

func TestSeparateWebAddressNeedsTheFullAPIAddress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(workingOpenGrok))
	defer server.Close()

	cfg := startupConfig(server.URL + "/source")
	cfg.OpenGrokWebBaseURL = server.URL + "/source"
	body, raw := searchCompact(t, connectClient(t, cfg))
	if body.ErrorCode != mcpserver.CodeAPINotFound ||
		!strings.Contains(raw, "If OPENGROK_MCP_WEB_BASE_URL is set too, add /api/v1") {
		t.Fatalf("result does not ask for the full API address: %s", raw)
	}
}

func TestInvalidSettingSaysWhereToCorrectIt(t *testing.T) {
	for _, file := range []string{"", "/home/ada/.config/opengrok-go-mcp/config.json"} {
		cfg := startupConfig("https://reader:hunter2@host/source")
		cfg.SettingsFile = file
		body, raw := searchCompact(t, connectClient(t, cfg))
		if body.ErrorCode != mcpserver.CodeConfigInvalid || strings.Contains(raw, "hunter2") {
			t.Errorf("result = %s, want CONFIG_INVALID without the login", raw)
		}
		if got := strings.Contains(raw, "opengrok-go-mcp setup"); got != (file != "") {
			t.Errorf("settings file %q: setup is suggested = %t: %s", file, got, raw)
		}
	}
}
