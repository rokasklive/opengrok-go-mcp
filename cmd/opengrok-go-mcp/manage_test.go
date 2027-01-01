// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/zalando/go-keyring"
)

func openTestManager(t *testing.T, first bool) *manager {
	t.Helper()
	m, err := openManager(first, time.Minute, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.site.Close)
	return m
}

// visit returns the text of a page without the pictures, and fails if it has a
// login of these tests.
func visit(t *testing.T, resp *http.Response, err error) (int, string) {
	t.Helper()
	if err != nil {
		return 0, "" // the site is closed
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"for-work", "for-oss", "s3cret", base64.StdEncoding.EncodeToString([]byte("jane:s3cret"))} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("the page has the login %q", secret)
		}
	}
	text := string(body)
	if i := strings.Index(text, "<main>"); i >= 0 {
		text = text[i:strings.Index(text, "</main>")]
	}
	return resp.StatusCode, html.UnescapeString(text)
}

func (m *manager) get(t *testing.T, page string) (int, string) {
	t.Helper()
	resp, err := http.Get(m.site.URL + page)
	return visit(t, resp, err)
}

func (m *manager) send(t *testing.T, action string, form url.Values) (int, string) {
	t.Helper()
	resp, err := http.PostForm(m.site.URL+action, form)
	return visit(t, resp, err)
}

func formFor(server config.SavedServer, fields ...string) url.Values {
	form := url.Values{"id": {server.ID}, "seen": {fingerprint(server)}, "name": {server.Name}, "address": {server.Address}, "project": {server.DefaultProject}}
	for i := 0; i < len(fields); i += 2 {
		form.Set(fields[i], fields[i+1])
	}
	return form
}

// hidden returns the value of a hidden field.
func hidden(t *testing.T, page, name string) string {
	t.Helper()
	match := regexp.MustCompile(`name="` + name + `" value="(\w+)"`).FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("no field %s in %s", name, page)
	}
	return match[1]
}

func has(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("no %q in %s", part, text)
		}
	}
}

func TestManageServersOnThePage(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("jane:s3cret"))
	grok.require(basic)
	m := openTestManager(t, false)
	_, page := m.get(t, "")
	has(t, page, "No server is saved yet")

	// It is saved only once it works.
	add := url.Values{"name": {"Work"}, "address": {grok.URL + "/source/"}}
	status, page := m.send(t, "save", add)
	if has(t, page, "OpenGrok needs a login", "Log in to work", `name="password"`); status != http.StatusUnprocessableEntity || len(servers(t)) != 0 {
		t.Fatalf("status %d, servers %v", status, servers(t))
	}
	add.Set("for", hidden(t, page, "for"))
	add.Set("username", "jane")
	add.Set("password", "wrong")
	_, page = m.send(t, "save", add)
	if has(t, page, "did not accept", `value="jane"`); len(servers(t)) != 0 {
		t.Fatal("saved with a wrong login")
	}
	add.Set("password", "s3cret")
	add.Set("project", "nope")
	if _, page = m.send(t, "save", add); len(servers(t)) != 0 {
		t.Fatal("saved with an unknown project")
	}
	has(t, page, `no project "nope"`)
	add.Set("project", "platform")
	_, page = m.send(t, "save", add)
	has(t, page, "work is saved.", "Login: user name and password", "Default project: platform", "Works")
	work := servers(t)[0]
	if work.Name != "work" || work.Address != grok.URL+"/source" || work.Login == "" {
		t.Fatalf("saved %+v", work)
	}

	// A new name needs no request, and keeps the login.
	grok.Close()
	_, page = m.send(t, "save", formFor(work, "name", "office"))
	has(t, page, "office is saved.", "Works")
	if got := servers(t)[0]; len(servers(t)) != 1 || got.ID != work.ID || got.Login != work.Login || got.Name != "office" {
		t.Fatalf("after the new name: %+v", servers(t))
	}
	_, page = m.send(t, "test", formFor(servers(t)[0]))
	has(t, page, "Not working")

	_, page = m.get(t, "remove?id="+work.ID)
	has(t, page, "Remove office?")
	_, page = m.send(t, "remove", formFor(servers(t)[0]))
	if has(t, page, "office is removed."); len(servers(t)) != 0 {
		t.Fatal("still there")
	}
	api, web := work.Addresses()
	if header, _ := login.NewNamedStore(work.Login, api, web, false).Load(); header != "" {
		t.Error("the login is still saved")
	}
	_, page = m.send(t, "close", nil)
	has(t, page, "Closed")
	<-m.site.Done
}

func TestManagedLogins(t *testing.T) {
	work, oss := workAndOSS(t)
	m := openTestManager(t, false)
	entry := func(i int) config.SavedServer { return servers(t)[i] }
	_, page := m.send(t, "login", formFor(entry(0), "token", "for-work"))
	has(t, page, "Logged in to work.", "Login: API token", "Login: none")
	if oss.logins() != "" || entry(1).Login != "" {
		t.Fatal("the other server got the login")
	}

	// A rejected login is sent once, not with each test.
	work.require("Bearer another")
	work.forgetLogins()
	_, page = m.send(t, "test", formFor(entry(0)))
	has(t, page, "rejected the saved login")
	work.forgetLogins()
	_, page = m.send(t, "test", formFor(entry(0)))
	_, page2 := m.send(t, "save", formFor(entry(0), "project", "platform"))
	if has(t, page, "rejected the saved login"); work.logins() != "" {
		t.Error("a rejected login was sent again")
	}
	has(t, page2, `name="password"`)

	// The login of an old address does not go to a new one.
	oss.require("")
	_, page = m.send(t, "save", formFor(entry(0), "address", oss.URL+"/source"))
	if has(t, page, "Its login was for the old address"); oss.logins() != "" || entry(0).Login != "" {
		t.Errorf("sent %q, saved %+v", oss.logins(), entry(0))
	}

	// If a login cannot be deleted, the page says so and can try again.
	oss.require("Bearer for-oss")
	_, page = m.send(t, "login", formFor(entry(1), "token", "for-oss"))
	has(t, page, "Logged in to oss.")
	keyring.MockInitWithError(errors.New("locked"))
	_, page = m.send(t, "logout", formFor(entry(1)))
	if has(t, page, "still in the credential store", "Try to delete again"); entry(1).Login != "" {
		t.Error("still used")
	}
	keyring.MockInit()
	_, page = m.send(t, "retry", nil)
	has(t, page, "The unused logins are deleted.")
}

// The page says what it did not do.
func TestManagerTellsTheTruth(t *testing.T) {
	work, oss := workAndOSS(t)
	m := openTestManager(t, false)
	entry := func() config.SavedServer { return servers(t)[0] }
	m.send(t, "login", formFor(entry(), "token", "for-work"))

	work.require("Bearer another")
	m.send(t, "test", formFor(entry()))
	_, page := m.send(t, "test", formFor(entry()))
	if has(t, page, "was not tested again"); strings.Contains(page, "Tested work.") {
		t.Error("says that it was tested")
	}

	// A login that is entered with the settings as they were is used.
	before := entry().Login
	m.send(t, "save", formFor(entry(), "asked", "yes", "for", destination(entry()), "token", "another"))
	if entry().Login == before {
		t.Error("the entered login was ignored")
	}

	// Replaced logins that cannot be deleted are reported, and so is the lost one of HTTP mode.
	editServers(t, func(servers []config.SavedServer) []config.SavedServer {
		servers[0].HTTPLogin = "SHARED"
		return servers
	})
	oss.require("")
	keyring.MockInitWithError(errors.New("locked"))
	_, page = m.send(t, "save", formFor(entry(), "address", oss.URL+"/source"))
	has(t, page, "The login for HTTP mode was for the old address too", "2 logins that are not used any more are")

	// The store can work again later.
	editServers(t, func(servers []config.SavedServer) []config.SavedServer {
		servers[0].Login = "OTHER"
		return servers
	})
	_, page = m.get(t, "")
	has(t, page, "could not be read")
	keyring.MockInit()
	_, page = m.get(t, "")
	has(t, page, "missing from the credential store")
}

func TestLoginPageOfTheManagerExplainsFailures(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			fmt.Fprint(conn, "nonsense\r\n\r\n")
			conn.Close()
		}
	}))
	defer broken.Close()
	entry := saveServer(t, config.SavedServer{Name: "work", Address: broken.URL + "/source"})
	var out bytes.Buffer
	m := openTestManager(t, false)
	m.out = &out
	_, page := m.send(t, "login", formFor(entry, "token", "for-work"))
	has(t, page, "the terminal has the details")
	if out.Len() == 0 || strings.Contains(out.String(), "for-work") {
		t.Errorf("the terminal has %q", out.String())
	}
}

func TestFirstServerPageTellsLimits(t *testing.T) {
	setupHome(t)
	m := openTestManager(t, true)
	answer := httptest.NewRecorder()
	server := config.SavedServer{Name: "work", Address: "https://opengrok.example.com/source"}
	resolved := config.Config{OpenGrokAPIBaseURL: "https://opengrok.example.com/source/api/v1", Projects: []string{"platform"}}
	resolved.Capabilities.Refused = []string{"list_files"}
	m.put(answer, httptest.NewRequest("POST", "/save", nil), server, config.SavedServer{}, resolved, "", func(problem string) { t.Error(problem) })
	has(t, answer.Body.String(), "It works.", "Missing or limited without a login: file lists")
}

// A login goes only where the page said when it was entered.
func TestEnteredLoginStaysWithItsAddress(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	work, oss := newRecordingOpenGrok(t, "work"), newRecordingOpenGrok(t, "oss")
	work.require("Bearer for-work")
	oss.require("Bearer for-oss")
	m := openTestManager(t, false)
	form := url.Values{"name": {"work"}, "address": {work.URL + "/source"}}
	_, page := m.send(t, "save", form)
	form.Set("asked", "yes")
	form.Set("for", hidden(t, page, "for"))
	form.Set("token", "for-work")
	for field, value := range map[string]string{"address": oss.URL + "/source", "web": oss.URL + "/source", "insecure": "yes"} {
		changed := maps.Clone(form)
		changed[field] = []string{value}
		if field == "web" {
			changed["address"] = []string{work.URL + "/source/api/v1"}
		}
		_, page = m.send(t, "save", changed)
		if has(t, page, "it was not sent"); oss.logins()+work.logins() != "" || len(servers(t)) != 0 {
			t.Fatalf("%s: sent %q and %q", field, work.logins(), oss.logins())
		}
	}
	// It works once it is entered for the new address.
	form.Set("address", oss.URL+"/source")
	_, page = m.send(t, "save", form)
	form.Set("for", hidden(t, page, "for"))
	form.Set("token", "for-oss")
	_, page = m.send(t, "save", form)
	if has(t, page, "work is saved."); oss.logins() != "Bearer for-oss" {
		t.Errorf("sent %q", oss.logins())
	}
}

func TestEditRemembersARejectedLogin(t *testing.T) {
	work, _ := workAndOSS(t)
	m := openTestManager(t, false)
	m.send(t, "login", formFor(servers(t)[0], "token", "for-work"))
	work.require("Bearer another")
	_, page := m.send(t, "save", formFor(servers(t)[0], "project", "platform"))
	has(t, page, "rejected the saved login")
	work.forgetLogins()
	m.send(t, "save", formFor(servers(t)[0], "project", "platform"))
	_, page = m.send(t, "test", formFor(servers(t)[0]))
	if has(t, page, "was not tested again"); work.logins() != "" {
		t.Error("a rejected login was sent again")
	}
}

func TestUnsavedLoginIsNotReportedAsWorking(t *testing.T) {
	work, _ := workAndOSS(t)
	m := openTestManager(t, false)
	entry := servers(t)[0]
	keyring.MockInitWithError(errors.New("locked"))
	_, page := m.send(t, "save", formFor(entry, "asked", "yes", "for", destination(entry), "token", "for-work"))
	if has(t, page, "could not be saved", "Needs login"); strings.Contains(page, ">Works<") || work.logins() == "" {
		t.Error(page)
	}
}

// The name is needed to try again to delete a login that was saved for nothing.
func TestFailedSaveReturnsTheLogin(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	saved, _, _, err := saveTested(config.SavedServer{Name: "work"}, config.Config{}, "Bearer x", func(config.SavedServer) (config.SavedServer, []string, string, error) {
		return config.SavedServer{}, nil, "", config.ErrChanged
	})
	if err == nil || saved.Login == "" {
		t.Errorf("saved %+v, error %v", saved, err)
	}
	entry := config.SavedServer{ID: "GONE", Name: "work", Address: "https://opengrok.example.com/source"}
	if name, err := saveLogin(entry, config.Config{}, false, "Bearer x"); err == nil || name == "" {
		t.Errorf("name %q, error %v", name, err)
	}
}

func TestClosedPageRunsNoWaitingRequest(t *testing.T) {
	workAndOSS(t)
	m := openTestManager(t, false)
	m.site.Close() // while the request waits for another one
	entry := servers(t)[0]
	req := httptest.NewRequest("POST", "/remove", strings.NewReader(formFor(entry).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	answer := httptest.NewRecorder()
	if m.ServeHTTP(answer, req); answer.Code != http.StatusNotFound || len(servers(t)) != 2 {
		t.Errorf("status %d, servers %v", answer.Code, servers(t))
	}
}

func TestPageStaysOpenDuringARequest(t *testing.T) {
	var open bool
	site, err := login.OpenSite(200*time.Millisecond, func(s *login.Site) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			select {
			case <-s.Done:
			case <-time.After(600 * time.Millisecond):
				open = true
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer site.Close()
	if resp, err := http.Get(site.URL); err != nil || !open {
		t.Errorf("it closed during a request: %v", err)
	} else {
		resp.Body.Close()
	}
}

func TestCAFileMustBeASmallFile(t *testing.T) {
	big := filepath.Join(t.TempDir(), "big.pem")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxCAFile+1); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{big, t.TempDir()} {
		if _, err := loadRoots(path); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// Forms of a page that is older than the settings change and send nothing.
func TestStaleFormsDoNothing(t *testing.T) {
	work, _ := workAndOSS(t)
	old := servers(t)[0]
	editServers(t, func(servers []config.SavedServer) []config.SavedServer {
		servers[0].DefaultProject = "tools"
		return servers
	})
	m := openTestManager(t, false)
	before := servers(t)
	for _, action := range []string{"save", "test", "login", "logout", "remove"} {
		status, page := m.send(t, action, formFor(old, "token", "for-work", "name", "new"))
		if has(t, page, "changed elsewhere"); status != http.StatusConflict {
			t.Errorf("%s: status %d", action, status)
		}
		gone := old
		gone.ID = "GONE"
		_, page = m.send(t, action, formFor(gone, "token", "for-work"))
		has(t, page, "removed in the meantime")
	}
	if after := servers(t); after[0] != before[0] || len(after) != 2 || work.asked != 0 {
		t.Errorf("after %+v, requests %d", after, work.asked)
	}
}

func TestPageRefusesOthers(t *testing.T) {
	workAndOSS(t)
	m := openTestManager(t, false)
	try := func(method, link string, change func(*http.Request)) int {
		req, _ := http.NewRequest(method, link, strings.NewReader(formFor(servers(t)[0]).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		change(req)
		status, page := visitRequest(t, req)
		if strings.Contains(page, servers(t)[0].Address) {
			t.Error("the answer shows the servers")
		}
		return status
	}
	nothing := func(*http.Request) {}
	base := m.site.URL[:strings.Index(m.site.URL, "/servers/")]
	for name, status := range map[string]int{
		"other website":  try("POST", m.site.URL+"remove", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.com") }),
		"other port":     try("POST", m.site.URL+"remove", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }),
		"other host":     try("GET", m.site.URL, func(r *http.Request) { r.Host = "evil.example.com" }),
		"wrong code":     try("POST", base+"/servers/WRONG/remove", nothing),
		"no code":        try("GET", base+"/servers/", nothing),
		"login site":     try("GET", base+"/login/", nothing),
		"another method": try("PUT", m.site.URL, nothing),
	} {
		if status < 400 {
			t.Errorf("%s: status %d", name, status)
		}
	}
	if len(servers(t)) != 2 {
		t.Error("a server was removed")
	}

	// After several wrong logins the page is closed.
	for range maxFailedLogins - 1 {
		m.send(t, "login", formFor(servers(t)[0], "token", "wrong"))
	}
	_, page := m.send(t, "login", formFor(servers(t)[0], "token", "wrong"))
	has(t, page, "too many have failed")
	<-m.site.Done
}

func visitRequest(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	return visit(t, resp, err)
}

func TestPageClosesWithoutUse(t *testing.T) {
	setupHome(t)
	m, err := openManager(false, 20*time.Millisecond, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.site.Done:
	case <-time.After(5 * time.Second):
		t.Fatal("still open")
	}
}

func TestServersCommand(t *testing.T) {
	setupHome(t)
	useBrowser(t, func(link string) {
		resp, err := http.PostForm(link+"close", nil)
		visit(t, resp, err)
	})
	var out bytes.Buffer
	if err := runServers(nil, &out); err != nil {
		t.Fatal(err)
	}
	has(t, out.String(), "http://127.0.0.1:", "/servers/", "The page is closed.")
	if err := runServers([]string{"work"}, &out); err == nil {
		t.Error("an argument was ignored")
	}
}

// The link in a tool result adds the first server, and can do nothing else.
func TestFirstServerFromAToolCall(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	grok.require("Bearer for-work")
	session := savedSession(t, nil)
	code, raw := searchOn(t, session, nil)
	link := regexp.MustCompile(`http://127\.0\.0\.1:\d+/servers/\w+/`).FindString(raw)
	if code != "CONFIG_INVALID" || link == "" {
		t.Fatalf("no link in %s", raw)
	}
	has(t, raw, "add_server_url", "opengrok-go-mcp setup", "OPENGROK_MCP_BASE_URL", "To add another one later")
	if _, again := searchOn(t, session, nil); !strings.Contains(again, link) {
		t.Error("the second call has another link")
	}
	form := url.Values{"name": {"work"}, "address": {grok.URL + "/source"}, "token": {"for-work"},
		"for": {destination(config.SavedServer{Address: grok.URL + "/source"})}}
	for _, action := range []string{"login", "remove", "logout", "test", "retry", "close"} {
		if resp, err := http.PostForm(link+action, form); err != nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %v", action, err)
		}
	}
	resp, err := http.PostForm(link+"save", form)
	status, page := visit(t, resp, err)
	if has(t, page, "Server added", "work is saved."); status != http.StatusOK {
		t.Errorf("status %d", status)
	}
	if code, raw := searchOn(t, session, nil); code != "" || !strings.Contains(raw, "only work") {
		t.Errorf("after the server was added: %s", raw)
	}
}

func TestFirstServerLinkStopsWhenOneIsSaved(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	m := openTestManager(t, true)
	grok := newRecordingOpenGrok(t, "oss")
	saved := saveServer(t, config.SavedServer{Name: "work", Address: grok.URL + "/source"})
	status, page := m.send(t, "save", url.Values{"name": {"oss"}, "address": {grok.URL + "/source"}})
	if has(t, page, "does not work any more"); status != http.StatusNotFound || len(servers(t)) != 1 || strings.Contains(page, saved.Address) {
		t.Errorf("status %d, %s", status, page)
	}
	<-m.site.Done
	if _, _, err := config.PutFirstServer(config.SavedServer{Name: "oss", Address: grok.URL + "/source"}); !errors.Is(err, config.ErrChanged) {
		t.Errorf("under the lock: %v", err)
	}
}

func TestHTTPModeOffersNoPageForTheFirstServer(t *testing.T) {
	setupHome(t)
	session := savedSession(t, func(cfg *config.Config) { cfg.Transport = config.TransportHTTP })
	if code, raw := searchOn(t, session, nil); code != "CONFIG_INVALID" || strings.Contains(raw, "/servers/") {
		t.Errorf("%s", raw)
	}
}

func TestInstructionsNameThePage(t *testing.T) {
	workAndOSS(t)
	for transport, want := range map[string]bool{config.TransportStdio: true, config.TransportHTTP: false} { // others can reach an HTTP server
		session := savedSession(t, func(cfg *config.Config) { cfg.Transport = transport })
		if got := strings.Contains(session.InitializeResult().Instructions, "opengrok_servers"); got != want {
			t.Errorf("%s: %v", transport, got)
		}
	}
}

func TestClientShowsTheLinkForTheFirstServer(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		for _, action := range []string{"accept", "decline"} {
			t.Run(version+" "+action, func(t *testing.T) {
				setupHome(t)
				keyring.MockInit()
				grok := newRecordingOpenGrok(t, "work")
				server, _, _ := savedServer(t, nil)
				var ids []string
				server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
					return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
						result, err := next(ctx, method, req)
						if call, ok := result.(*mcp.CallToolResult); ok && call != nil {
							ids = slices.AppendSeq(ids, maps.Keys(call.InputRequests))
						}
						return result, err
					}
				})
				clientTransport, serverTransport := mcp.NewInMemoryTransports()
				if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
					t.Fatal(err)
				}
				asked := 0
				client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
					Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
					ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
						asked++
						if action == "accept" {
							resp, err := http.PostForm(req.Params.URL+"save", url.Values{"name": {"work"}, "address": {grok.URL + "/source"}})
							visit(t, resp, err)
						}
						return &mcp.ElicitResult{Action: action}, nil
					},
				})
				session, err := client.Connect(t.Context(), clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: version})
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				code, raw := searchOn(t, session, nil)
				if action == "accept" && (code != "" || !strings.Contains(raw, "only work")) ||
					action == "decline" && (code != "CONFIG_INVALID" || !strings.Contains(raw, "declined") || strings.Contains(raw, "/servers/")) {
					t.Errorf("%s", raw)
				}
				if want := version == "2026-07-28"; asked != 1 || want != slices.Equal(ids, []string{"opengrok_first_server"}) {
					t.Errorf("asked %d times, IDs %v", asked, ids)
				}
			})
		}
	}
}

func TestConnectDespiteABadCertificate(t *testing.T) {
	setupHome(t)
	keyring.MockInit()
	grok := newRecordingOpenGrok(t, "work")
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("jane:s3cret"))
	grok.require(basic)
	bad := httptest.NewUnstartedServer(grok.Config.Handler)
	bad.Config.ErrorLog = log.New(io.Discard, "", 0)
	bad.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	bad.StartTLS()
	t.Cleanup(bad.Close)
	m := openTestManager(t, false)

	// The server is old in both ways, and the page offers one after the other.
	add := url.Values{"name": {"work"}, "address": {bad.URL + "/source"}}
	_, page := m.send(t, "save", add)
	has(t, page, "Connect anyway?", `name="legacy" value="yes">Connect with`)
	add.Set("legacy", "yes")
	_, page = m.send(t, "save", add)
	has(t, page, "failed to verify certificate", "Connect anyway?", `name="insecure" value="yes">Connect without`, `name="legacy" type="checkbox" value="yes" checked`)
	if strings.Contains(page, "last resort") || len(servers(t)) != 0 {
		t.Fatalf("saved %v, page %s", servers(t), page)
	}
	add.Set("insecure", "yes")
	_, page = m.send(t, "save", add)
	has(t, page, "Log in to work", "certificate of OpenGrok is not checked")
	if strings.Contains(page, "Connect anyway?") {
		t.Fatal("still offered")
	}
	add.Set("for", hidden(t, page, "for"))
	add.Set("username", "jane")
	add.Set("password", "s3cret")
	_, page = m.send(t, "save", add)
	has(t, page, "work is saved.", "Works", "Certificate not checked")
	work := servers(t)[0]
	if !work.InsecureSkipTLSVerify || !work.AllowLegacyTLS {
		t.Fatalf("saved %+v", work)
	}

	// A saved server whose certificate goes bad gets the same offer.
	work.InsecureSkipTLSVerify = false
	work, _, _, err := config.PutServer(work, &servers(t)[0])
	if err != nil {
		t.Fatal(err)
	}
	_, page = m.send(t, "test", formFor(work))
	has(t, page, "Not working", "failed to verify certificate")
	_, page = m.get(t, "edit?id="+work.ID)
	has(t, page, "failed to verify certificate", "Connect without checking the certificate")
}
