// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/zalando/go-keyring"
)

// recordingOpenGrok has the project platform like every other one, but files of
// its own. It records each login it receives.
type recordingOpenGrok struct {
	*httptest.Server
	name  string
	mu    sync.Mutex
	seen  map[string]bool
	asked int           // requests so far
	login string        // required if set
	hold  chan struct{} // if set, requests wait for it
	// partly refuses the project list and history without a login.
	partly bool
}

func newRecordingOpenGrok(t *testing.T, name string) *recordingOpenGrok {
	t.Helper()
	g := &recordingOpenGrok{name: name, seen: map[string]bool{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

func (g *recordingOpenGrok) serve(w http.ResponseWriter, r *http.Request) {
	got := r.Header.Get("Authorization")
	g.mu.Lock()
	g.asked++
	if got != "" {
		g.seen[got] = true
	}
	required, hold := g.login, g.hold
	g.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if required != "" && got != required {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/source/api/v1/search":
		hits := make([]string, 0, 30)
		for line := range 30 {
			hits = append(hits, fmt.Sprintf(`{"line":"only %s","lineNumber":"%d"}`, g.name, line+1))
		}
		_, _ = fmt.Fprintf(w, `{"resultCount":1,"startDocument":0,"endDocument":0,"results":{"/platform/%s.go":[%s]}}`, g.name, strings.Join(hits, ","))
	case "/source/api/v1/history", "/source/api/v1/projects/indexed":
		if g.partly && got == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if g.partly && strings.HasSuffix(r.URL.Path, "/history") {
			_, _ = w.Write([]byte(`{"entries":[{"revision":"a1","date":1700000000000,"author":"jane","message":"x"}],"start":0,"count":1,"total":1}`))
			return
		}
		workingOpenGrok(w, r)
	case "/source/raw/platform/" + g.name + ".go", "/source/api/v1/file/content":
		_, _ = fmt.Fprintf(w, "only %s\n", g.name)
	default:
		workingOpenGrok(w, r)
	}
}

func (g *recordingOpenGrok) require(login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.login = login
}

// wantRequest waits for the first request. The credential store of the tests
// cannot be read and written at the same time.
func (g *recordingOpenGrok) wantRequest(t *testing.T) {
	t.Helper()
	for range 500 {
		g.mu.Lock()
		asked := g.asked
		g.mu.Unlock()
		if asked > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no request")
}

func (g *recordingOpenGrok) forgetLogins() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.seen)
}

func (g *recordingOpenGrok) logins() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var seen []string
	for login := range g.seen {
		seen = append(seen, login)
	}
	slices.Sort(seen)
	return strings.Join(seen, " ")
}

// useBrowser stands in for the browser of the login command.
func useBrowser(t *testing.T, open func(link string)) {
	t.Helper()
	before := openBrowser
	t.Cleanup(func() { openBrowser = before })
	openBrowser = func(link string) error { open(link); return nil }
}

func saveServer(t *testing.T, server config.SavedServer) config.SavedServer {
	t.Helper()
	saved, _, _, err := config.PutServer(server, nil)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func saveServerLogin(t *testing.T, server config.SavedServer, header string) {
	t.Helper()
	cfg, err := config.Default().ForServer(server, config.NewSaved(server.ID, server.Name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveLogin(server, cfg, false, header); err != nil {
		t.Fatal(err)
	}
}

func editServers(t *testing.T, change func([]config.SavedServer) []config.SavedServer) {
	t.Helper()
	if _, err := config.UpdateServers(func(servers []config.SavedServer) ([]config.SavedServer, error) { return change(servers), nil }); err != nil {
		t.Fatal(err)
	}
}

// savedServer returns what a process without OPENGROK_MCP_BASE_URL serves.
func savedServer(t *testing.T, change func(*config.Config)) (*mcp.Server, http.Handler, config.Config) {
	t.Helper()
	cfg := config.FromEnv()
	cfg.RetryBaseDelay = time.Millisecond
	if change != nil {
		change(&cfg)
	}
	cfg = cfg.ForSaved()
	if err := cfg.ValidateShared(); err != nil {
		t.Fatal(err)
	}
	server, pages := newSavedServers(cfg)
	return server, pages, cfg
}

func savedSession(t *testing.T, change func(*config.Config)) *mcp.ClientSession {
	t.Helper()
	server, _, _ := savedServer(t, change)
	return connectTo(t, server, nil)
}

func connectTo(t *testing.T, server *mcp.Server, options *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, options).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// surfaces has a search and a read for each tool surface.
var surfaces = map[string]struct {
	search, read     string
	wrapSearch, wrap func(map[string]any) map[string]any
}{
	config.ToolSurfaceFull: {"search_code", "read_file", plain, plain},
	config.ToolSurfaceCompact: {"opengrok_search", "opengrok_read",
		with("code"), with("file")},
	config.ToolSurfaceGateway: {"opengrok_call", "opengrok_call", payload("search.code"), payload("file.read")},
}

func plain(args map[string]any) map[string]any { return args }

func with(operation string) func(map[string]any) map[string]any {
	return func(args map[string]any) map[string]any { args["operation"] = operation; return args }
}

func payload(operation string) func(map[string]any) map[string]any {
	return func(args map[string]any) map[string]any {
		return map[string]any{"operation": operation, "payload": args}
	}
}

func onServer(args map[string]any, server string) map[string]any {
	if server != "" {
		args["server"] = server
	}
	return args
}

var cursorIn = regexp.MustCompile(`\\?"next_cursor\\?":\\?"([^"\\]+)`)

func TestTwoServersNeverMix(t *testing.T) {
	for surface, tools := range surfaces {
		for _, transport := range []string{config.TransportStdio, config.TransportHTTP} {
			t.Run(surface+" "+transport, func(t *testing.T) {
				setupHome(t)
				keyring.MockInit()
				work, oss := newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
				work.require("Bearer for-work")
				oss.require("Bearer for-oss")
				for _, grok := range []*recordingOpenGrok{work, oss} {
					saved := saveServer(t, config.SavedServer{Name: grok.name, Address: grok.URL + "/source"})
					saveServerLogin(t, saved, "Bearer for-"+grok.name)
					if transport == config.TransportHTTP {
						saved, cfg := servers(t)[len(servers(t))-1], config.Default()
						cfg, _ = cfg.ForServer(saved, config.NewSaved(saved.ID, saved.Name))
						if _, err := saveLogin(saved, cfg, true, "Bearer for-"+grok.name); err != nil {
							t.Fatal(err)
						}
					}
				}
				server, pages, cfg := savedServer(t, func(cfg *config.Config) {
					cfg.ToolSurface, cfg.Transport, cfg.CacheEnabled = surface, transport, true
				})
				session := connectTo(t, server, nil)
				if transport == config.TransportHTTP {
					web := httptest.NewServer(newHTTPHandler(cfg, server, pages))
					defer web.Close()
					var err error
					session, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp"}, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer session.Close()
				}

				search := func(server, cursor string) (string, string) {
					args := map[string]any{"query": "only", "project": "platform", "page_size": 5}
					if cursor != "" {
						args["cursor"] = cursor
					}
					body, raw := call(t, session, tools.search, onServer(tools.wrapSearch(args), server))
					return body.ErrorCode, raw
				}
				if code, raw := search("", ""); code != "SERVER_REQUIRED" || !strings.Contains(raw, "work, oss") {
					t.Fatalf("without a server: %s", raw)
				}
				if code, raw := search("prod", ""); code != "UNKNOWN_SERVER" || !strings.Contains(raw, "work, oss") {
					t.Fatalf("unknown server: %s", raw)
				}
				if work.logins()+oss.logins() != "" {
					t.Fatal("a server was called before it was chosen")
				}
				cursors := map[string]string{}
				for range 2 { // the second time from the cache
					for name, other := range map[string]string{"work": "oss", "oss": "work"} {
						code, raw := search(name, "")
						if code != "" || !strings.Contains(raw, "only "+name) || strings.Contains(raw, "only "+other) ||
							!strings.Contains(raw, `\"server\":\"`+name) || !strings.Contains(raw, `"server":"`+name) {
							t.Fatalf("search in %s: %s", name, raw)
						}
						if match := cursorIn.FindStringSubmatch(raw); match != nil {
							cursors[name] = match[1]
						} else {
							t.Fatalf("no cursor: %s", raw)
						}
						_, raw = call(t, session, tools.read, onServer(tools.wrap(map[string]any{"project": "platform", "file_path": name + ".go"}), name))
						if !strings.Contains(raw, "only "+name) {
							t.Errorf("read in %s: %s", name, raw)
						}
						if !strings.Contains(raw, "opengrok://server/"+name+"/") && strings.Contains(raw, "opengrok://") {
							t.Errorf("a link without the server: %s", raw)
						}
					}
				}
				if code, raw := search("work", cursors["work"]); code != "" {
					t.Errorf("own cursor: %s", raw)
				}
				if code, raw := search("oss", cursors["work"]); code != "INVALID_CURSOR" || !strings.Contains(raw, "start again") {
					t.Errorf("cursor of the other server: %s", raw)
				}

				// Another process renames one server. It keeps its login and cursors.
				editServers(t, func(servers []config.SavedServer) []config.SavedServer {
					servers[0].Name = "office"
					return servers
				})
				if code, raw := search("office", cursors["work"]); code != "" || !strings.Contains(raw, `"server":"office"`) {
					t.Errorf("after the new name: %s", raw)
				}
				if code, _ := search("work", ""); code != "UNKNOWN_SERVER" {
					t.Errorf("the old name still works: %s", code)
				}
				// It logs out there. The other one goes on.
				if err := runLogin(append([]string{"office", "--remove"}, map[bool][]string{true: {"--http"}}[transport == config.TransportHTTP]...), &bytes.Buffer{}); err != nil {
					t.Fatal(err)
				}
				if code, raw := search("office", ""); code != "AUTH_REQUIRED" || !strings.Contains(raw, "Server office:") {
					t.Errorf("after the logout: %s", raw)
				}
				if code, raw := search("oss", ""); code != "" {
					t.Errorf("the other server: %s", raw)
				}
				// It moves the first name to the address of the second server.
				editServers(t, func(servers []config.SavedServer) []config.SavedServer {
					servers[0].Address = oss.URL + "/source"
					return servers
				})
				if code, raw := search("office", cursors["work"]); code != "AUTH_REQUIRED" {
					t.Errorf("after the new address: %s", raw)
				}
				// It removes one. The client may still have the old list of tools.
				editServers(t, func(servers []config.SavedServer) []config.SavedServer { return servers[1:] })
				if code, raw := search("", ""); code != "SERVER_REQUIRED" {
					t.Errorf("with one server left: %s", raw)
				}
				if code, raw := search("oss", cursors["oss"]); code != "" {
					t.Errorf("the server that is left: %s", raw)
				}

				if got := work.logins(); got != "Bearer for-work" {
					t.Errorf("work received %q", got)
				}
				if got := oss.logins(); got != "Bearer for-oss" {
					t.Errorf("oss received %q", got)
				}
			})
		}
	}
}

func servers(t *testing.T) []config.SavedServer {
	t.Helper()
	servers, err := config.LoadServers()
	if err != nil {
		t.Fatal(err)
	}
	return servers
}

func listed(t *testing.T, session *mcp.ClientSession) (string, map[string]*mcp.Tool) {
	t.Helper()
	result, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]*mcp.Tool{}
	for _, tool := range result.Tools {
		tools[tool.Name] = tool
	}
	return string(data), tools
}

// One saved server looks to a client like one in a variable.
func TestOneSavedServerLooksLikeAVariable(t *testing.T) {
	for surface, tools := range surfaces {
		t.Run(surface, func(t *testing.T) {
			setupHome(t)
			grok := newRecordingOpenGrok(t, "work")
			saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
			saved := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = surface })
			cfg := startupConfig(grok.URL + "/source")
			cfg.ToolSurface = surface
			variable := connectClient(t, cfg)

			look := func(session *mcp.ClientSession) []string {
				search := func() string {
					_, raw := call(t, session, tools.search, tools.wrapSearch(map[string]any{"query": "only", "project": "platform", "page_size": 5}))
					return cursorIn.ReplaceAllString(raw, "cursor")
				}
				seen := []string{search()} // first, so that the tools are final
				_, read := call(t, session, tools.read, tools.wrap(map[string]any{"project": "platform", "file_path": "work.go"}))
				_, wrong := call(t, session, tools.search, map[string]any{"querry": "x"})
				_, tools := listed(t, session)
				delete(tools, "opengrok_servers") // only saved servers have a page
				list, _ := json.Marshal(tools)
				resources, err := session.ListResources(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				templates, err := session.ListResourceTemplates(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				content, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://projects"})
				if err != nil {
					t.Fatal(err)
				}
				rest, _ := json.Marshal([]any{session.InitializeResult(), resources, templates, content})
				return append(seen, read, wrong, string(list), string(rest))
			}
			want, got := look(variable), look(saved)
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("part %d differs.\nvariable: %s\nsaved:    %s", i, want[i], got[i])
				}
			}

			// A client can still name the server, and only the right one.
			args := func() map[string]any { return tools.wrapSearch(map[string]any{"query": "only", "project": "platform"}) }
			if body, raw := call(t, saved, tools.search, onServer(args(), "work")); body.ErrorCode != "" {
				t.Errorf("the right name: %s", raw)
			}
			if body, raw := call(t, saved, tools.search, onServer(args(), "oss")); body.ErrorCode != "UNKNOWN_SERVER" {
				t.Errorf("a wrong name: %s", raw)
			}
		})
	}
}

// The page for the servers opens in the browser of the user, and the agent does
// not get its link, which is enough to change them.
func TestAgentOpensTheServersPage(t *testing.T) {
	const tool = "opengrok_servers"
	for surface := range surfaces {
		for count := range 3 {
			t.Run(fmt.Sprint(surface, " with ", count), func(t *testing.T) {
				setupHome(t)
				for _, name := range []string{"zebra", "quokka"}[:count] {
					saveServer(t, config.SavedServer{Name: name, Address: newRecordingOpenGrok(t, name).URL + "/source"})
				}
				var links []string
				useBrowser(t, func(link string) { links = append(links, link) })
				session := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = surface })
				if _, tools := listed(t, session); tools[tool] == nil {
					t.Fatal("the tool is not listed")
				}
				for range 2 {
					result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool})
					if err != nil || result.IsError {
						t.Fatal(result, err)
					}
					raw, _ := json.Marshal(result)
					for _, link := range links {
						parts := strings.Split(strings.Trim(link, "/"), "/")
						if strings.Contains(string(raw), "127.0.0.1") || strings.Contains(string(raw), parts[len(parts)-1]) {
							t.Errorf("the agent sees the link: %s", raw)
						}
					}
				}
				if len(links) != 2 || links[0] != links[1] {
					t.Fatalf("opened %v, want the same page twice", links)
				}
				response, err := http.Get(links[0])
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				page, _ := io.ReadAll(response.Body)
				if response.StatusCode != http.StatusOK || strings.Contains(string(page), "zebra") != (count > 0) || strings.Contains(string(page), "quokka") != (count > 1) {
					t.Errorf("%d: %s", response.StatusCode, page)
				}
			})
		}
	}
}

func TestServersPageWithoutABrowser(t *testing.T) {
	setupHome(t)
	before := openBrowser
	t.Cleanup(func() { openBrowser = before })
	openBrowser = func(string) error { return errors.New("no browser") }
	body, raw := call(t, savedSession(t, nil), "opengrok_servers", nil)
	if body.ErrorCode != "CONFIG_INVALID" || !strings.Contains(raw, "opengrok-go-mcp servers") || strings.Contains(raw, "127.0.0.1") {
		t.Error(raw)
	}
}

// Over HTTP the user may be at another computer.
func TestNoServersPageOverHTTP(t *testing.T) {
	setupHome(t)
	useBrowser(t, func(string) { t.Error("a page was opened") })
	session := savedSession(t, func(cfg *config.Config) { cfg.Transport = config.TransportHTTP })
	if _, tools := listed(t, session); tools["opengrok_servers"] != nil {
		t.Error("the tool is listed")
	}
	if result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_servers"}); err == nil && !result.IsError {
		t.Error("the tool can be called")
	}
}

// The file changes from no server to one, two and one again, with one session.
func TestServersChangeWhileAClientIsConnected(t *testing.T) {
	path := setupHome(t)
	server, _, _ := savedServer(t, nil)
	changed := make(chan struct{}, 100)
	session := connectTo(t, server, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	})
	wantNotice := func() {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Error("the client was not told that the tools changed")
		}
	}

	if body, raw := searchCompact(t, session); body.ErrorCode != "CONFIG_INVALID" || !strings.Contains(raw, "opengrok-go-mcp setup") || !strings.Contains(raw, "no restart is needed") {
		t.Fatalf("no server: %s", raw)
	}
	if _, tools := listed(t, session); len(tools) != 5 {
		t.Errorf("tools without a server: %d", len(tools))
	}
	work, oss := newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
	saveServer(t, config.SavedServer{Name: "work", Address: work.URL + "/source"})
	wantResult(t, session)
	wantNotice()
	if list, _ := listed(t, session); strings.Contains(list, `"server"`) {
		t.Error("one server: the tools ask for a server")
	}
	time.Sleep(100 * time.Millisecond) // the notice after the check
	for len(changed) > 0 {
		<-changed
	}
	saveServer(t, config.SavedServer{Name: "oss", Address: oss.URL + "/source"})
	if body, raw := searchCompact(t, session); body.ErrorCode != "SERVER_REQUIRED" {
		t.Errorf("two servers: %s", raw)
	}
	wantNotice()
	list, tools := listed(t, session)
	if len(tools) != 5 || strings.Count(list, "work, oss") != 4 {
		t.Errorf("two servers: %s", list)
	}

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body, raw := searchCompact(t, session); body.ErrorCode != "CONFIG_INVALID" || !strings.Contains(raw, path) {
		t.Errorf("broken file: %s", raw)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if body, raw := searchCompact(t, session); body.ErrorCode != "CONFIG_INVALID" || strings.Contains(raw, "broken") {
		t.Errorf("no file: %s", raw)
	}
	saveServer(t, config.SavedServer{Name: "oss", Address: oss.URL + "/source"})
	if body, raw := searchCompact(t, session); body.ErrorCode != "SERVER_REQUIRED" {
		t.Errorf("one server after two: %s", raw)
	}
}

func TestOneServerDoesNotStopTheOther(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	work, oss := newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
	hold := make(chan struct{})
	work.hold = hold
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	defer release()
	saveServer(t, config.SavedServer{Name: "work", Address: work.URL + "/source"})
	saveServer(t, config.SavedServer{Name: "certificate", Address: "https://opengrok.invalid/source", CAFile: "/no/such.pem"})
	saveServer(t, config.SavedServer{Name: "oss", Address: oss.URL + "/source"})
	session := savedSession(t, nil)
	find := func(server string) string {
		body, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": server})
		if body.ErrorCode == "" && !strings.Contains(raw, "only "+server) {
			t.Errorf("%s: %s", server, raw)
		}
		return body.ErrorCode
	}
	late := make(chan string, 1)
	go func() { late <- find("work") }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if code := find("oss"); code != "" || time.Since(start) > 3*time.Second {
		t.Errorf("oss: %q after %s", code, time.Since(start))
	}
	if code := find("certificate"); code != "CONFIG_INVALID" {
		t.Errorf("certificate: %q", code)
	}
	release()
	if code := <-late; code != "" {
		t.Errorf("work, after it answered: %q", code)
	}
}

// A check that started with one server ends after a second one was added.
func TestSlowCheckDoesNotChangeTheListForTwoServers(t *testing.T) {
	setupHome(t)
	work, oss := newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
	hold := make(chan struct{})
	work.hold = hold
	saveServer(t, config.SavedServer{Name: "work", Address: work.URL + "/source"})
	session := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = config.ToolSurfaceFull })
	saveServer(t, config.SavedServer{Name: "oss", Address: oss.URL + "/source"})
	_, before := listed(t, session)
	close(hold)
	if body, raw := call(t, session, "search_code", map[string]any{"query": "x", "allow_all_projects": true, "server": "work"}); body.ErrorCode != "" {
		t.Fatalf("got %s", raw)
	}
	if _, after := listed(t, session); len(after) != len(before) || after["get_file_history"] == nil {
		t.Errorf("%d tools before the check, %d after", len(before), len(after))
	}
	body, raw := call(t, session, "get_file_history", map[string]any{"project": "platform", "file_path": "a.go", "server": "work"})
	if body.ErrorCode != "TOOL_UNAVAILABLE" || !strings.Contains(raw, "Server work:") || !strings.Contains(raw, "opengrok://server/work/capabilities") {
		t.Errorf("missing function: %s", raw)
	}
}

func TestResourcesOfTwoServers(t *testing.T) {
	setupHome(t)
	for _, name := range []string{"work", "oss"} {
		saveServer(t, config.SavedServer{Name: name, Address: newRecordingOpenGrok(t, name).URL + "/source"})
	}
	session := savedSession(t, nil)
	resources, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources.Resources) != 4 {
		t.Errorf("%d resources, want 4", len(resources.Resources))
	}
	for _, resource := range resources.Resources {
		read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: resource.URI})
		if err != nil || read.Contents[0].URI != resource.URI || !strings.HasPrefix(resource.URI, "opengrok://server/") {
			t.Errorf("%s: %v", resource.URI, err)
		}
	}
	read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://server/oss/project/platform/files/oss.go"})
	if err != nil || !strings.Contains(read.Contents[0].Text, "only oss") || !strings.Contains(read.Contents[0].Text, "opengrok://server/oss/project/platform") {
		t.Errorf("file: %+v, %v", read, err)
	}
	for uri, want := range map[string]string{
		"opengrok://projects":             "opengrok://server/<server>/projects",
		"opengrok://server/prod/projects": "UNKNOWN_SERVER",
	} {
		if _, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri}); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "work, oss") {
			t.Errorf("%s: %v", uri, err)
		}
	}
}

func TestMemoryAndDiscoverNeedNoServer(t *testing.T) {
	setupHome(t)
	for _, name := range []string{"work", "oss"} {
		saveServer(t, config.SavedServer{Name: name, Address: newRecordingOpenGrok(t, name).URL + "/source"})
	}
	full := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface, cfg.Capabilities.Memory = config.ToolSurfaceFull, true })
	if body, raw := call(t, full, "memory_set", map[string]any{"key": "a", "value": "kept"}); body.ErrorCode != "" {
		t.Fatal(raw)
	}
	editServers(t, func(servers []config.SavedServer) []config.SavedServer { return servers[:1] })
	if _, raw := call(t, full, "memory_get", map[string]any{"key": "a"}); !strings.Contains(raw, "kept") || strings.Contains(raw, `"server"`) {
		t.Errorf("memory: %s", raw)
	}
	_, tools := listed(t, full)
	if schema, _ := json.Marshal(tools["memory_get"]); strings.Contains(string(schema), `"server"`) {
		t.Errorf("a memory tool asks for a server: %s", schema)
	}
	if schema, _ := json.Marshal(tools["search_code"]); strings.Count(string(schema), `"server":`) != 2 {
		t.Errorf("want the server in the input and output of search_code: %s", schema)
	}
	saveServer(t, config.SavedServer{Name: "oss", Address: "https://opengrok.invalid"})
	gateway := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = config.ToolSurfaceGateway })
	if _, raw := call(t, gateway, "opengrok_discover", map[string]any{}); !strings.Contains(raw, "search.code") {
		t.Errorf("discover: %s", raw)
	}
}

// The link belongs to the server as it was when the link was made.
func TestOldLoginLinkSendsNothing(t *testing.T) {
	grok := newLockedOpenGrok(t)
	saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	session := savedSession(t, nil)
	link := wantLoginLink(t, session, "AUTH_REQUIRED")
	other := newRecordingOpenGrok(t, "other")
	editServers(t, func(servers []config.SavedServer) []config.SavedServer {
		servers[0].Address = other.URL + "/source"
		return servers
	})
	if page := postLogin(t, link, "wr0ng", true); !strings.Contains(page, "does not work any more") {
		t.Errorf("page:\n%s", page)
	}
	if grok.rejected.Load() != 0 || other.logins() != "" {
		t.Error("the login was sent")
	}
	if servers(t)[0].Login != "" {
		t.Error("the login was saved")
	}
}

func TestLoginsOfASavedServer(t *testing.T) {
	grok := newLockedOpenGrok(t)
	saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	first, second := savedSession(t, nil), savedSession(t, nil)
	link := wantLoginLink(t, first, "AUTH_REQUIRED")
	wantLoginLink(t, second, "AUTH_REQUIRED")

	// Remembered in one process, used in the other.
	postLogin(t, link, "s3cret", true)
	wantResult(t, first)
	wantResult(t, second)
	name := servers(t)[0].Login
	if name == "" {
		t.Fatal("no login in the settings file")
	}
	// The command removes it in both.
	if err := runLogin([]string{"--remove"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	link = wantLoginLink(t, first, "AUTH_REQUIRED")
	wantLoginLink(t, second, "AUTH_REQUIRED")
	if saved, _ := login.NewNamedStore(name, grok.URL+"/source/api/v1", grok.URL+"/source", false).Load(); saved != "" {
		t.Error("the login is still in the credential store")
	}
	// Without a tick it is for this process.
	postLogin(t, link, "s3cret", false)
	wantResult(t, first)
	wantLoginLink(t, second, "AUTH_REQUIRED")

	// The command saves one by name or address, for both.
	for i, target := range []string{"work", grok.URL + "/source"} {
		password := fmt.Sprintf("pass-%d", i)
		grok.password.Store(password)
		useBrowser(t, func(link string) { postLogin(t, link, password, false) })
		var out bytes.Buffer
		if err := runLogin([]string{target}, &out); err != nil || !strings.Contains(out.String(), "work (") {
			t.Fatalf("%v: %s", err, out.String())
		}
		wantResult(t, first)
		wantResult(t, second)
	}
	wantResult(t, connectClient(t, grok.config())) // the address was given, so this one has it too

	saveServer(t, config.SavedServer{Name: "again", Address: grok.URL + "/source"})
	if err := runLogin([]string{grok.URL + "/source"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "work, again") {
		t.Errorf("two servers with one address: %v", err)
	}
}

func TestVariablesOfAnAddressAreNotForSavedServers(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	grok.require("Bearer mine")
	saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Bearer other")
	body, raw := searchCompact(t, savedSession(t, nil))
	if body.ErrorCode != "AUTH_REQUIRED" || !strings.Contains(raw, "it is not used") || strings.Contains(raw, "Bearer other") {
		t.Errorf("got %s", raw)
	}
	if got := grok.logins(); got != "" {
		t.Errorf("received %q", got)
	}
}

func TestLoginPagesOfTwoServersOverHTTP(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	groks := map[string]*recordingOpenGrok{"work": newRecordingOpenGrok(t, "work"), "oss": newRecordingOpenGrok(t, "oss")}
	for name, grok := range groks {
		grok.require("Bearer for-" + name)
		saveServer(t, config.SavedServer{Name: name, Address: grok.URL + "/source"})
	}
	var handler http.Handler
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	defer web.Close()
	server, pages, cfg := savedServer(t, func(cfg *config.Config) {
		cfg.Transport, cfg.Listen, cfg.LoginPageURL = config.TransportHTTP, "0.0.0.0:8765", web.URL
	})
	handler = newHTTPHandler(cfg, server, pages)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	find := func(name string) (string, string) {
		body, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": name})
		link, _ := body.Details["login_url"].(string)
		return link, raw
	}
	links := map[string]string{}
	for name := range groks {
		link, raw := find(name)
		if !strings.HasPrefix(link, web.URL+"/login/") {
			t.Fatalf("%s: %s", name, raw)
		}
		links[name] = link
	}
	for name, link := range links {
		resp, err := http.PostForm(link, map[string][]string{"token": {"for-" + name}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if link, raw := find(name); link != "" || !strings.Contains(raw, "only "+name) {
			t.Errorf("%s after the login: %s", name, raw)
		}
	}
	for name, grok := range groks {
		if got := grok.logins(); got != "Bearer for-"+name {
			t.Errorf("%s received %q", name, got)
		}
	}
}

// Every session pays for the tool definitions, so the choice of a server has a budget.
func TestToolDefinitionsForTwoServersStaySmall(t *testing.T) {
	setupHome(t)
	for _, name := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		saveServer(t, config.SavedServer{Name: name, Address: "https://opengrok.invalid/" + name})
	}
	list, tools := listed(t, savedSession(t, nil))
	if len(list) > 26_000 {
		t.Errorf("compact tool definitions take %d bytes, more than the budget of 26000", len(list))
	}
	if !strings.Contains(list, "A server can lack some.") || strings.Contains(list, "Discriminator") {
		t.Error("the operations are described as if every server had them")
	}
	if tools["opengrok_servers"] == nil {
		t.Error("no tool for the page")
	}
	delete(tools, "opengrok_servers") // it is for all servers
	for name, tool := range tools {
		var schema struct {
			Properties map[string]any
			Required   []string
			OneOf      []struct {
				Properties map[string]any
				Required   []string
			}
		}
		data, _ := json.Marshal(tool.InputSchema)
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Properties["server"] == nil || !slices.Contains(schema.Required, "server") || len(schema.OneOf) == 0 {
			t.Errorf("%s: %s", name, data)
		}
		for i, branch := range schema.OneOf {
			if branch.Properties["server"] == nil || !slices.Contains(branch.Required, "server") || !slices.Contains(branch.Required, "operation") {
				t.Errorf("%s does not require server and operation in branch %d", name, i)
			}
		}
	}
}

func TestClientShowsTheLinkForOneOfTwoServers(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			grok := newLockedOpenGrok(t)
			saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
			saveServer(t, config.SavedServer{Name: "oss", Address: newRecordingOpenGrok(t, "oss").URL + "/source"})
			server, _, _ := savedServer(t, nil)
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
				t.Fatal(err)
			}
			client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
				Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
				ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					if !strings.Contains(req.Params.Message, "the OpenGrok server work at "+grok.URL) {
						t.Errorf("message = %s", req.Params.Message)
					}
					go postLogin(t, req.Params.URL, "s3cret", false)
					return &mcp.ElicitResult{Action: "accept"}, nil
				},
			})
			session, err := client.Connect(t.Context(), clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: version})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			body, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": "work"})
			if body.ErrorCode != "" || !strings.Contains(raw, `"server":"work"`) {
				t.Errorf("got %s", raw)
			}
		})
	}
}

// Other processes edit the file while calls run.
func TestEditsDuringCalls(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	groks := map[string]*recordingOpenGrok{"work": newRecordingOpenGrok(t, "work"), "oss": newRecordingOpenGrok(t, "oss")}
	for name, grok := range groks {
		grok.require("Bearer for-" + name)
		saveServerLogin(t, saveServer(t, config.SavedServer{Name: name, Address: grok.URL + "/source"}), "Bearer for-"+name)
	}
	session := savedSession(t, func(cfg *config.Config) { cfg.CacheEnabled = true })
	var group sync.WaitGroup
	var edited atomic.Bool
	for name := range groks {
		for range 4 {
			group.Go(func() {
				for !edited.Load() {
					body, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": name})
					if body.ErrorCode == "" && !strings.Contains(raw, "only "+name) {
						t.Errorf("%s: %s", name, raw)
					}
					time.Sleep(time.Millisecond)
				}
			})
		}
	}
	group.Go(func() {
		defer edited.Store(true)
		for i := range 30 {
			editServers(t, func(servers []config.SavedServer) []config.SavedServer {
				for j := range servers {
					switch i % 3 {
					case 0: // the names change places
						servers[j].Name = map[string]string{"work": "x", "oss": "work", "x": "oss"}[servers[j].Name]
						if servers[j].Name == "oss" || servers[j].Name == "work" {
							servers[j].Name += "-old"
						}
					case 1:
						servers[j].DefaultProject = map[bool]string{true: "platform"}[i%2 == 0] // opens a new connection
					case 2:
						for name, grok := range groks {
							if servers[j].Address == grok.URL+"/source" {
								servers[j].Name = name
							}
						}
					}
				}
				return servers
			})
			time.Sleep(3 * time.Millisecond)
		}
	})
	group.Wait()
	for name, grok := range groks {
		// During the edits, a slow computer may never see one of the names.
		if _, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": name}); !strings.Contains(raw, "only "+name) {
			t.Errorf("%s after the edits: %s", name, raw)
		}
		if got := grok.logins(); got != "Bearer for-"+name {
			t.Errorf("%s received %q", name, got)
		}
	}
}

// Each notice makes a client read all tools again.
func TestFirstUseOfAServerIsNoChangeOfTheTools(t *testing.T) {
	setupHome(t)
	for _, name := range []string{"work", "oss"} {
		saveServer(t, config.SavedServer{Name: name, Address: newRecordingOpenGrok(t, name).URL + "/source"})
	}
	server, _, _ := savedServer(t, nil)
	changed := make(chan struct{}, 100)
	session := connectTo(t, server, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	})
	for _, name := range []string{"work", "oss"} {
		if body, raw := call(t, session, "opengrok_search", map[string]any{"operation": "code", "query": "x", "allow_all_projects": true, "server": name}); body.ErrorCode != "" {
			t.Fatal(raw)
		}
	}
	select {
	case <-changed:
		t.Error("the client was told that the tools changed")
	case <-time.After(300 * time.Millisecond):
	}
}

// OpenGrok also answers without a login, so nothing else would ask for it again.
func TestLoginSavedDuringACheckIsUsed(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	hold := make(chan struct{})
	grok.hold = hold
	saved := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	session := savedSession(t, nil)
	grok.wantRequest(t) // the check has read the login, and waits
	saveServerLogin(t, saved, "Bearer mine")
	listed(t, session) // reads the file
	close(hold)
	wantResult(t, session)
	if got := grok.logins(); got != "Bearer mine" {
		t.Errorf("received %q", got)
	}
}

func TestCapabilitiesSayWhatHelpsASavedServer(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	grok.partly = true
	saved := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	saveServer(t, config.SavedServer{Name: "oss", Address: newRecordingOpenGrok(t, "oss").URL + "/source"})
	session := savedSession(t, nil)
	read := func() string {
		t.Helper()
		result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://server/work/capabilities"})
		if err != nil {
			t.Fatal(err)
		}
		return result.Contents[0].Text
	}
	text := read()
	if !strings.Contains(text, "LOGIN_REQUIRED") || !strings.Contains(text, "opengrok-go-mcp login work") || strings.Contains(text, "OPENGROK_MCP_") {
		t.Errorf("without a login: %s", text)
	}
	saveServerLogin(t, saved, "Bearer mine")
	if text := read(); strings.Contains(text, "LOGIN_REQUIRED") {
		t.Errorf("after the login, without a restart: %s", text)
	}
}

func TestSetupDropsARejectedLoginEvenIfTheNewOneCannotBeSaved(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	grok := newRecordingOpenGrok(t, "work")
	grok.require("Bearer new")
	saved := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	saveServerLogin(t, saved, "Bearer old")
	old := servers(t)[0].Login
	useBrowser(t, func(link string) {
		keyring.MockInitWithError(errors.New("locked"))
		resp, err := http.PostForm(link, map[string][]string{"token": {"new"}})
		if err == nil {
			resp.Body.Close()
		}
	})
	var out bytes.Buffer
	if err := setup([]string{grok.URL + "/source"}, &out); err != nil {
		t.Fatal(err)
	}
	if servers(t)[0].Login == old {
		t.Error("the rejected login is still in use")
	}
	if strings.Contains(out.String(), "login: in the credential store") || !strings.Contains(out.String(), "could not be saved") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestLoginForAnAddressOfTwoServersCanBeDeleted(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	const address = "https://opengrok.example.com/source"
	saveServer(t, config.SavedServer{Name: "work", Address: address})
	saveServerLogin(t, servers(t)[0], "Bearer mine")
	saveServer(t, config.SavedServer{Name: "again", Address: "https://OpenGrok.example.com:443/source"})
	store := login.NewStore(address+"/api/v1", address, false)
	if err := store.Save("Bearer mine"); err != nil {
		t.Fatal(err)
	}
	if err := runLogin([]string{address}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "work, again") {
		t.Errorf("login: %v", err)
	}
	if err := runLogin([]string{address, "--remove"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if left, _ := store.Load(); left != "" || servers(t)[0].Login == "" {
		t.Errorf("address login %q, login of work %q", left, servers(t)[0].Login)
	}
}

// workAndOSS saves two servers that each need a login of their own.
func workAndOSS(t *testing.T) (work, oss *recordingOpenGrok) {
	t.Helper()
	setupHome(t)
	keyring.MockInit()
	work, oss = newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
	for _, grok := range []*recordingOpenGrok{work, oss} {
		grok.require("Bearer for-" + grok.name)
		saveServer(t, config.SavedServer{Name: grok.name, Address: grok.URL + "/source"})
	}
	return work, oss
}

func searchOn(t *testing.T, session *mcp.ClientSession, server any) (code, raw string) {
	t.Helper()
	args := map[string]any{"operation": "code", "query": "x", "allow_all_projects": true}
	if server != nil {
		args["server"] = server
	}
	body, raw := call(t, session, "opengrok_search", args)
	return body.ErrorCode, raw
}

func submitToken(t *testing.T, link, token string, remember bool) (status int) {
	t.Helper()
	form := map[string][]string{"token": {token}}
	if remember {
		form["remember"] = []string{"on"}
	}
	resp, err := http.PostForm(link, form)
	if err != nil {
		return 0 // the page is closed
	}
	resp.Body.Close()
	return resp.StatusCode
}

func loginURL(t *testing.T, raw string) string {
	t.Helper()
	link := regexp.MustCompile(`http://127\.0\.0\.1:\d+/login/\w+`).FindString(raw)
	if link == "" {
		t.Fatalf("no link in %s", raw)
	}
	return link
}

func TestAServerIsNeverGuessed(t *testing.T) {
	setupHome(t)
	saveServer(t, config.SavedServer{Name: "123", Address: newRecordingOpenGrok(t, "123").URL + "/source"})
	session := savedSession(t, nil)
	for range 2 { // with one server, then with two
		for _, server := range []any{"   ", "", 123, true, []string{"123"}, map[string]any{}} {
			if code, raw := searchOn(t, session, server); code != "UNKNOWN_SERVER" {
				t.Errorf("server %#v: %s", server, raw)
			}
		}
		saveServer(t, config.SavedServer{Name: "oss", Address: newRecordingOpenGrok(t, "oss").URL + "/source"})
	}
}

// No call runs between the login on the page and the logout elsewhere.
func TestLogoutRightAfterALoginOnThePage(t *testing.T) {
	workAndOSS(t)
	session := savedSession(t, nil)
	_, raw := searchOn(t, session, "work")
	if status := submitToken(t, loginURL(t, raw), "for-work", true); status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	if err := runLogin([]string{"work", "--remove"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if code, raw := searchOn(t, session, "work"); code != "AUTH_REQUIRED" {
		t.Errorf("after the logout: %s", raw)
	}
}

func TestOldLinkDoesNotReplaceANewerLogin(t *testing.T) {
	workAndOSS(t)
	session := savedSession(t, nil)
	_, raw := searchOn(t, session, "work")
	link := loginURL(t, raw)
	saveServerLogin(t, servers(t)[0], "Bearer for-work") // another process
	if code, raw := searchOn(t, session, "work"); code != "" {
		t.Fatal(raw)
	}
	newer := servers(t)[0].Login
	if status := submitToken(t, link, "for-work", true); status == http.StatusOK {
		t.Error("the old link still works")
	}
	if servers(t)[0].Login != newer {
		t.Error("the newer login was replaced")
	}
}

// Another default project opens a new connection to the same server.
func TestEditKeepsTheLoginAndItsRejection(t *testing.T) {
	work, _ := workAndOSS(t)
	session := savedSession(t, nil)
	edit := func(project string) {
		editServers(t, func(servers []config.SavedServer) []config.SavedServer {
			servers[0].DefaultProject = project
			return servers
		})
	}
	_, raw := searchOn(t, session, "work")
	if status := submitToken(t, loginURL(t, raw), "for-work", false); status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	edit("platform")
	if code, raw := searchOn(t, session, "work"); code != "" {
		t.Errorf("a login that is only in memory was lost: %s", raw)
	}

	work.require("Bearer changed")
	if code, raw := searchOn(t, session, "work"); code != "AUTH_REJECTED" {
		t.Fatalf("got %s", raw)
	}
	work.forgetLogins()
	edit("")
	if code, raw := searchOn(t, session, "work"); code != "AUTH_REJECTED" {
		t.Errorf("after the edit: %s", raw)
	}
	if got := work.logins(); got != "" {
		t.Errorf("the rejected login was sent again: %q", got)
	}
}

func TestCheckOfARemovedServerStopsSendingTheLogin(t *testing.T) {
	work, _ := workAndOSS(t)
	saveServerLogin(t, servers(t)[0], "Bearer for-work")
	hold := make(chan struct{})
	work.mu.Lock()
	work.hold = hold
	work.mu.Unlock()
	session := savedSession(t, nil)
	done := make(chan struct{})
	go func() { defer close(done); searchOn(t, session, "work") }()
	work.wantRequest(t)
	editServers(t, func(servers []config.SavedServer) []config.SavedServer { return servers[1:] })
	listed(t, session) // reads the file
	work.forgetLogins()
	close(hold)
	<-done
	time.Sleep(100 * time.Millisecond)
	if got := work.logins(); got != "" {
		t.Errorf("received %q after it was removed", got)
	}
}

func TestSetupDoesNotOverwriteAnEditDuringTheLogin(t *testing.T) {
	work, oss := workAndOSS(t)
	useBrowser(t, func(link string) {
		editServers(t, func(servers []config.SavedServer) []config.SavedServer {
			servers[0].Address = oss.URL + "/source"
			return servers
		})
		submitToken(t, link, "for-work", false)
	})
	err := setup([]string{work.URL + "/source", "--name", "work"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "changed since setup started") {
		t.Errorf("error = %v", err)
	}
	if got := servers(t)[0]; got.Address != oss.URL+"/source" || got.Login != "" {
		t.Errorf("the edit was overwritten: %+v", got)
	}
}

func TestLoginCommandSendsNothingAfterAnEdit(t *testing.T) {
	work, oss := workAndOSS(t)
	useBrowser(t, func(link string) {
		editServers(t, func(servers []config.SavedServer) []config.SavedServer {
			servers[0].Address = oss.URL + "/source"
			return servers
		})
		for range 5 { // then the page closes
			submitToken(t, link, "for-work", false)
		}
	})
	if err := runLogin([]string{"work"}, &bytes.Buffer{}); err == nil {
		t.Error("no error")
	}
	if got := work.logins() + oss.logins(); got != "" {
		t.Errorf("sent %q", got)
	}
}

func TestCapabilitiesNameTheServerAsItIsNow(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	grok.partly = true
	saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	saveServer(t, config.SavedServer{Name: "oss", Address: newRecordingOpenGrok(t, "oss").URL + "/source"})
	session := savedSession(t, nil)
	if code, raw := searchOn(t, session, "work"); code != "" {
		t.Fatal(raw)
	}
	editServers(t, func(servers []config.SavedServer) []config.SavedServer {
		servers[0].Name, servers[1].Name = "archive", "work"
		return servers
	})
	read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://server/archive/capabilities"})
	if err != nil || !strings.Contains(read.Contents[0].Text, "login archive") || strings.Contains(read.Contents[0].Text, "login work") {
		t.Errorf("%v: %+v", err, read)
	}
}

// Only lists are read after the login, and no tool is called.
func TestListOfToolsFollowsALoginElsewhere(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	grok.partly = true
	saved := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	session := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = config.ToolSurfaceFull })
	wantListed := func(when string, name string, want bool) {
		t.Helper()
		for range 200 {
			if _, tools := listed(t, session); (tools[name] != nil) == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Errorf("%s: %s in the list is not %t", when, name, want)
	}
	call(t, session, "search_code", map[string]any{"query": "x", "allow_all_projects": true})
	wantListed("without a login", "get_file_history", false)
	saveServerLogin(t, saved, "Bearer mine")
	wantListed("after the login", "get_file_history", true)
}

func TestForeignFileCursorReadsNothing(t *testing.T) {
	setupHome(t)
	saveServer(t, config.SavedServer{Name: "work", Address: newRecordingOpenGrok(t, "work").URL + "/source"})
	session := savedSession(t, func(cfg *config.Config) { cfg.ToolSurface = config.ToolSurfaceFull })
	for _, args := range []map[string]any{{"line_number": 1}, {}} {
		args["project"], args["file_path"], args["cursor"] = "platform", "missing.go", "eyJ4IjoxfQ"
		if body, raw := call(t, session, "get_file_context", args); body.ErrorCode != "INVALID_CURSOR" {
			t.Errorf("got %s", raw)
		}
	}
}

// These texts misled an agent that had two servers.
func TestTextsForSeveralServers(t *testing.T) {
	work, _ := workAndOSS(t)
	saveServerLogin(t, servers(t)[0], "Bearer for-work")
	session := savedSession(t, nil)
	if _, raw := searchOn(t, session, "third"); !strings.Contains(raw, "opengrok-go-mcp setup") || !strings.Contains(raw, "no restart") {
		t.Errorf("does not say how to add a server: %s", raw)
	}
	if code, raw := searchOn(t, session, "work"); code != "" {
		t.Fatal(raw)
	}
	list, tools := listed(t, session)
	if tools["opengrok_projects"] == nil || strings.Contains(string(list), "enabled operations: ") || strings.Contains(string(list), "none configured") {
		t.Errorf("the tools promise what a server may not have: %s", list)
	}
	read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://server/work/capabilities"})
	if err != nil {
		t.Fatal(err)
	}
	if text := read.Contents[0].Text; !strings.Contains(text, "PROBE_FAILED") || strings.Contains(text, "opengrok-go-mcp login") {
		t.Errorf("a user who is logged in is told to log in: %s", text)
	}
	if work.logins() == "" {
		t.Error("the login was not used")
	}
}

func TestUnreadableCredentialStoreIsNotAMissingLogin(t *testing.T) {
	grok := newLockedOpenGrok(t)
	logs := captureLog(t)
	entry := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	saveServerLogin(t, entry, "Basic amFuZTpzM2NyZXQ=")
	keyring.MockInitWithError(errors.New("locked"))
	t.Cleanup(keyring.MockInit)

	_, raw := searchCompact(t, savedSession(t, nil))
	if !strings.Contains(raw, "A login is saved, but the credential store") || strings.Contains(raw, "none is configured") {
		t.Errorf("saved login that cannot be read: %s", raw)
	}
	if !strings.Contains(raw, "login_url") {
		t.Errorf("no link to log in: %s", raw)
	}
	if !strings.Contains(logs.String(), "saved login not read: locked") {
		t.Errorf("the log does not say why: %s", logs)
	}

	editServers(t, func(servers []config.SavedServer) []config.SavedServer { servers[0].Login = ""; return servers })
	if _, raw := searchCompact(t, savedSession(t, nil)); !strings.Contains(raw, "none is configured") {
		t.Errorf("no saved login: %s", raw)
	}
}

func TestSlowCredentialStoreNeedsNoRestart(t *testing.T) {
	err := explainUnread(&mcpserver.Error{Message: "OpenGrok requires a login" + noLoginConfigured}, login.ErrStoreSlow)
	if text := err.Error(); !strings.Contains(text, "call the tool again") || strings.Contains(text, "restart") {
		t.Errorf("message: %s", text)
	}
}
