// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	manageIdle      = 30 * time.Minute
	browserWait     = 3 * time.Second
	maxFailedLogins = 5 // in a row, as on the login page
)

// manager answers the pages for the saved servers. With first it can only add a
// server while none is saved, because an agent sees that link.
type manager struct {
	site  *login.Site
	first bool
	out   io.Writer // for the details of a failed test; nil in an MCP server, which has a log

	mu       sync.Mutex // one request at a time
	notice   string     // for the next list, which shows it only for a moment
	caution  string     // also for the next list, but it stays
	failures int
	tested   map[string]testResult // by ID
	kinds    map[string]string     // of saved logins, by name
	storeErr error
	leftover []leftoverLogin
}

type testResult struct {
	seen                        string // what was tested
	works, rejected, needsLogin bool
	text, offer                 string
	projects                    int    // if it works
	refused                     string // functions that OpenGrok does not allow
}

// leftoverLogin is not used any more, but still in the credential store.
type leftoverLogin struct {
	name   string
	cfg    config.Config
	shared bool
}

func openManager(first bool, idle time.Duration, out io.Writer) (*manager, error) {
	m := &manager{first: first, out: out, tested: map[string]testResult{}, kinds: map[string]string{}}
	var err error
	m.site, err = login.OpenSite(idle, func(*login.Site) http.Handler { return m })
	return m, err
}

// runServers opens the page that manages the saved servers.
func runServers(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("servers", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), `Usage: opengrok-go-mcp servers

Opens a page in the browser to add, test, rename, edit and remove the saved
OpenGrok servers, and to log in and out of each. MCP servers that use them
notice changes with the next call. They need no restart.

Without a browser on this computer, use the commands setup and login.
`)
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New("servers takes no arguments. To add a server without the page, use \"opengrok-go-mcp setup <address> --name <name>\"")
	}
	// The log of each test would bury the link.
	logOutput := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(logOutput)

	m, err := openManager(false, manageIdle, out)
	if err != nil {
		return fmt.Errorf("the page could not be opened: %w", err)
	}
	defer m.site.Close()
	fmt.Fprintf(out, "Manage your OpenGrok servers on this page, in a browser on this computer:\n  %s\n"+
		"Anyone with this link can change them while the page is open. Press Done there, or Ctrl+C here, to close it.\n", m.site.URL)
	_ = waitForPage(out, m.site.URL, m.site.Done) // stopping the command is a way to close it
	fmt.Fprintln(out, "The page is closed.")
	return nil
}

// waitForPage shows a page to the user and returns when it is closed.
func waitForPage(out io.Writer, link string, done <-chan struct{}) error {
	opened := make(chan error, 1) // some systems return only when the browser is closed
	go func() { opened <- openBrowser(link) }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-opened:
			if err != nil {
				fmt.Fprintln(out, "The browser could not be opened. Open the page yourself.")
			}
		case <-done:
			return nil
		}
	}
}

func (m *manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case <-m.site.Done: // while this request waited
		login.RenderServers(w, http.StatusNotFound, login.ServersPage{View: "gone"})
		return
	default:
	}
	servers, err := config.LoadServers()
	if m.first && len(servers) > 0 {
		login.RenderServers(w, http.StatusNotFound, login.ServersPage{View: "gone"})
		m.site.Close()
		return
	}
	if err != nil {
		login.RenderServers(w, http.StatusInternalServerError, login.ServersPage{View: "closed",
			Error: sentence(err) + " Correct that file, or delete it and add the servers again."})
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/")
	if r.Method == http.MethodPost {
		m.post(w, r, action, servers)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if m.first || action == "add" {
		m.form(w, http.StatusOK, config.SavedServer{}, config.SavedServer{}, login.ServersPage{})
		return
	}
	i := slices.IndexFunc(servers, func(s config.SavedServer) bool { return s.ID == r.URL.Query().Get("id") })
	switch {
	case i >= 0 && action == "edit":
		page := login.ServersPage{}
		if result := m.tested[servers[i].ID]; result.seen == fingerprint(servers[i]) && result.offer != "" {
			page.Error, page.Offer = result.text, result.offer
		}
		m.form(w, http.StatusOK, servers[i], servers[i], page)
	case i >= 0 && action == "login":
		m.loginForm(w, http.StatusOK, servers[i], login.ServersPage{})
	case i >= 0 && action == "remove":
		login.RenderServers(w, http.StatusOK, login.ServersPage{View: "remove", Server: formOf(servers[i], servers[i])})
	default:
		m.list(w, http.StatusOK, servers, "")
	}
}

func (m *manager) post(w http.ResponseWriter, r *http.Request, action string, servers []config.SavedServer) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return
	}
	if m.first && action != "save" {
		http.Error(w, "this link can only add a server", http.StatusForbidden)
		return
	}
	switch action {
	case "close":
		login.RenderServers(w, http.StatusOK, login.ServersPage{View: "closed"})
		m.site.Close() // after the answer is sent, because the command ends then
		return
	case "retry":
		m.deleteLeftovers()
		m.back(w, r, map[bool]string{true: "The unused logins are deleted."}[len(m.leftover) == 0])
		return
	}

	var entry config.SavedServer
	if id := r.PostForm.Get("id"); id != "" {
		i := slices.IndexFunc(servers, func(s config.SavedServer) bool { return s.ID == id })
		if i < 0 {
			m.list(w, http.StatusConflict, servers, "This server was removed in the meantime. Nothing was changed.")
			return
		}
		if entry = servers[i]; fingerprint(entry) != r.PostForm.Get("seen") {
			m.list(w, http.StatusConflict, servers, "The server "+entry.Name+" was changed elsewhere after this page was opened. Nothing was changed or sent. "+
				"Here is how it is now.")
			return
		}
	} else if action != "save" {
		m.list(w, http.StatusBadRequest, servers, "")
		return
	}
	switch action {
	case "save":
		m.save(w, r, entry, servers)
	case "test":
		if !m.test(entry) {
			m.caution = entry.Name + " was not tested again, because OpenGrok rejected its login and repeated failures can lock the account. Log in first."
			m.back(w, r, "")
			return
		}
		m.back(w, r, "Tested "+entry.Name+".")
	case "login":
		m.login(w, r, entry)
	case "logout":
		if err := config.SetLogin(entry, false, ""); err != nil {
			m.list(w, http.StatusConflict, servers, saveError(err))
			return
		}
		m.discard(entry, entry.Login, false)
		m.back(w, r, "Logged out of "+entry.Name+".")
	case "remove":
		if err := config.RemoveServer(entry); err != nil {
			m.list(w, http.StatusConflict, servers, saveError(err))
			return
		}
		m.discard(entry, entry.Login, false)
		m.discard(entry, entry.HTTPLogin, true)
		m.back(w, r, entry.Name+" is removed.")
	default:
		m.list(w, http.StatusNotFound, servers, "")
	}
}

// back shows the list at its own address, so that a reload repeats nothing.
func (m *manager) back(w http.ResponseWriter, r *http.Request, notice string) {
	m.notice = notice
	http.Redirect(w, r, m.site.URL, http.StatusSeeOther)
}

func (m *manager) list(w http.ResponseWriter, status int, servers []config.SavedServer, problem string) {
	page := login.ServersPage{View: "list", Error: problem, Full: len(servers) >= config.MaxServers, Leftover: len(m.leftover)}
	if problem == "" {
		if page.Notice, m.notice = m.notice, ""; m.caution != "" {
			page.Warnings, m.caution = []string{m.caution}, ""
		}
	}
	m.storeErr = nil // it can work again, for example once it is unlocked
	for _, server := range servers {
		row := login.ServerRow{ID: server.ID, Seen: fingerprint(server), Name: server.Name, Address: server.Address, Project: server.DefaultProject,
			Login: m.kind(server), Status: "Not tested here yet", HasLogin: server.Login != "", Insecure: server.InsecureSkipTLSVerify, HasHTTPLogin: server.HTTPLogin != ""}
		if result := m.tested[server.ID]; result.seen == row.Seen {
			row.Tested, row.Works, row.NeedsLogin, row.Details = true, result.works, result.needsLogin, result.text
			row.Projects, row.Refused = result.projects, upperFirst(result.refused)
			switch {
			case result.works:
				row.Status = "Works"
			case result.needsLogin:
				row.Status = "Needs login"
			default:
				row.Status = "Not working"
			}
		}
		page.Servers = append(page.Servers, row)
	}
	login.RenderServers(w, status, page)
}

// kind describes the saved login, which is never shown.
func (m *manager) kind(server config.SavedServer) string {
	if server.Login == "" {
		return "None"
	}
	if kind := m.kinds[server.Login]; kind != "" {
		return kind
	}
	if m.storeErr != nil {
		return "Saved, but the credential store could not be read"
	}
	api, web := server.Addresses()
	header, err := login.NewNamedStore(server.Login, api, web, false).Load()
	switch {
	case err != nil:
		m.storeErr = err // do not ask it for each server
		return m.kind(server)
	case header == "":
		return "Missing from the credential store. Log in again"
	}
	return m.remember(server.Login, header)
}

// remember keeps the kind of a login. Its name belongs to this login only.
func (m *manager) remember(name, header string) string {
	kind := "API token"
	if strings.HasPrefix(strings.ToLower(header), "basic ") {
		kind = "User name and password"
	}
	m.kinds[name] = kind
	return kind
}

// fingerprint changes with every setting and login of a server.
func fingerprint(server config.SavedServer) string {
	data, _ := json.Marshal(server) // it has only text and booleans
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// destination changes with everything that decides where a login goes and how safely.
func destination(server config.SavedServer) string {
	server = withoutIDs(server)
	server.Name, server.DefaultProject = "", ""
	return fingerprint(server)
}

func formOf(server, entry config.SavedServer) login.ServerForm {
	form := login.ServerForm{ID: entry.ID, Name: server.Name, Address: server.Address, WebAddress: server.WebAddress,
		For: destination(server), Project: server.DefaultProject, CAFile: server.CAFile, LegacyTLS: server.AllowLegacyTLS, Insecure: server.InsecureSkipTLSVerify}
	if entry.ID != "" {
		form.Seen = fingerprint(entry)
	}
	return form
}

// form shows server, which has the entered values, for a change of entry.
func (m *manager) form(w http.ResponseWriter, status int, server, entry config.SavedServer, page login.ServersPage) {
	page.View, page.First, page.Server = "form", m.first, formOf(server, entry)
	page.FormIsOpen = server.WebAddress != "" || server.CAFile != "" || server.AllowLegacyTLS || server.InsecureSkipTLSVerify
	login.RenderServers(w, status, page)
}

// pageWarnings leaves out the certificate, because the page shows that next to
// the address, and the user has accepted it before.
func pageWarnings(cfg config.Config) []string {
	cfg.InsecureSkipTLSVerify = false
	return loginWarnings(cfg, false)
}

func (m *manager) loginForm(w http.ResponseWriter, status int, entry config.SavedServer, page login.ServersPage) {
	page.View, page.Server, page.OpenGrok = "login", formOf(entry, entry), entry.Address
	if cfg, _, err := newTest(entry, config.SavedServer{}); err == nil {
		page.OpenGrok = loginAddress(cfg)
		page.Warnings = pageWarnings(cfg)
	}
	login.RenderServers(w, status, page)
}

// failed counts a login that did not work. After too many the site is closed,
// and the result is true.
func (m *manager) failed(w http.ResponseWriter) bool {
	if m.failures++; m.failures < maxFailedLogins {
		return false
	}
	login.RenderServers(w, http.StatusUnprocessableEntity, login.ServersPage{View: "closed",
		Error: "OpenGrok did not accept the login, and too many have failed. This page is closed, because repeated failures can lock the account."})
	m.site.Close()
	return true
}

func (m *manager) login(w http.ResponseWriter, r *http.Request, entry config.SavedServer) {
	again := func(problem error) {
		m.loginForm(w, http.StatusUnprocessableEntity, entry, login.ServersPage{Error: sentence(problem), User: r.PostForm.Get("username"), Method: r.PostForm.Get("method")})
	}
	header, err := login.ReadForm(r)
	if err != nil {
		again(err)
		return
	}
	cfg, httpClient, err := newTest(entry, config.SavedServer{})
	if err != nil {
		again(errors.New(m.explain(err)))
		return
	}
	resolved, err := m.quietly(func() (config.Config, error) { return tryLogin(cfg, httpClient, header) })
	if err != nil {
		if !m.failed(w) {
			again(errors.New(m.explain(err)))
		}
		return
	}
	m.failures = 0
	name, err := saveLogin(entry, cfg, false, header)
	if err != nil {
		m.discard(entry, name, false)
	}
	if errors.Is(err, config.ErrChanged) {
		again(errors.New(saveError(err)))
		return
	}
	if err != nil {
		again(fmt.Errorf("The login works, but it could not be saved: %w.", err))
		return
	}
	m.discard(entry, entry.Login, false) // again if that failed, to tell the user
	entry.Login = name
	m.remember(name, header)
	m.works(entry, resolved)
	m.back(w, r, "Logged in to "+entry.Name+".")
}

func (m *manager) save(w http.ResponseWriter, r *http.Request, entry config.SavedServer, servers []config.SavedServer) {
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	server := config.SavedServer{Name: strings.ToLower(value("name")), DefaultProject: value("project"), CAFile: value("ca"),
		AllowLegacyTLS: value("legacy") != "", InsecureSkipTLSVerify: value("insecure") != ""}
	page := login.ServersPage{User: value("username"), Method: value("method")}
	again := func(problem string) {
		page.Error = problem
		m.form(w, http.StatusUnprocessableEntity, server, entry, page)
	}
	// An address with an @ can have a login in it, so it is not shown again.
	for _, field := range []struct {
		name string
		to   *string
	}{{"address", &server.Address}, {"web", &server.WebAddress}} {
		if strings.Contains(value(field.name), "@") {
			again("The address contains an @, so it may contain a login. Give it without the login. This page asks for one if OpenGrok needs it.")
			return
		}
		*field.to, _ = cleanAddress("", value(field.name))
	}
	if err := config.CheckServerName(server.Name); err != nil {
		again(sentence(err))
		return
	}
	if slices.ContainsFunc(servers, func(s config.SavedServer) bool { return s.Name == server.Name && s.ID != entry.ID }) {
		again("Another server has the name " + server.Name + ".")
		return
	}
	if server.Address == "" {
		again("Enter the address of OpenGrok.")
		return
	}
	if server.CAFile != "" && !filepath.IsAbs(server.CAFile) {
		again("Give the full path of the certificate file.")
		return
	}
	entered := value("username") != "" || r.PostForm.Get("password") != "" || value("token") != ""
	renamed := entry
	if renamed.Name = server.Name; entry.ID != "" && !entered && server == withoutIDs(renamed) {
		m.put(w, r, renamed, entry, config.Config{}, "", again) // nothing to test
		return
	}

	header, moved := "", entered && r.PostForm.Get("for") != destination(server)
	if moved {
		entered = false // it was entered for what the page showed
	}
	if entered {
		var err error
		page.AskLogin, page.LoginStep = true, true
		if header, err = login.ReadForm(r); err != nil {
			again(sentence(err))
			return
		}
	}
	old := entry
	if rejected := m.tested[entry.ID]; entered || value("asked") != "" || rejected.rejected && rejected.seen == fingerprint(entry) {
		old = config.SavedServer{} // test without the saved login, which was rejected or gets replaced
	}
	cfg, httpClient, err := newTest(server, old)
	if err != nil {
		page.LoginStep = false
		again(m.explain(err))
		return
	}
	if page.OpenGrok = loginAddress(cfg); entered {
		page.Warnings = pageWarnings(cfg)
	}
	var resolved config.Config
	if entered {
		if resolved, err = m.quietly(func() (config.Config, error) { return tryLogin(cfg, httpClient, header) }); err != nil {
			if !m.failed(w) {
				again(m.explain(err))
			}
			return
		}
		m.failures = 0
		page.LoginStep = false // what is wrong now is not the login
	} else if resolved, err = m.quietly(func() (config.Config, error) { return runTest(cfg, httpClient) }); needsLogin(err) {
		if opengrok.IsAuthRejection(err) { // it was the saved one
			m.tested[entry.ID] = rejectedLogin(entry)
		}
		page.AskLogin, page.LoginStep, page.Warnings = true, true, pageWarnings(cfg)
		if moved {
			again("You changed where the login goes, so it was not sent. Check the address and the server settings, then enter the login again.")
		} else if opengrok.IsAuthRejection(err) {
			again("OpenGrok rejected the saved login. Enter it again below.")
		} else {
			again("") // the page says that it needs one
		}
		return
	} else if err != nil {
		page.Offer = offer(err)
		again(m.explain(err))
		return
	}
	if server.WebAddress == "" {
		server.Address = cfg.OpenGrokWebBaseURL
	}
	if err := checkDefaultProject(server, resolved); err != nil {
		again(sentence(err))
		return
	}
	m.put(w, r, server, entry, resolved, header, again)
}

// put saves a server that was tested, or only has another name.
func (m *manager) put(w http.ResponseWriter, r *http.Request, server, entry config.SavedServer, resolved config.Config, header string, again func(string)) {
	saved, _, loginErr, err := saveTested(server, resolved, header, func(server config.SavedServer) (config.SavedServer, []string, string, error) {
		if m.first {
			saved, path, err := config.PutFirstServer(server)
			return saved, nil, path, err
		}
		return config.PutServer(server, &entry)
	})
	if err != nil {
		if header != "" {
			m.discard(server, saved.Login, false)
		}
		again(saveError(err))
		return
	}
	notice, caution := saved.Name+" is saved.", ""
	if resolved.OpenGrokAPIBaseURL == "" {
		if result, ok := m.tested[entry.ID]; ok && result.seen == fingerprint(entry) {
			result.seen = fingerprint(saved)
			m.tested[entry.ID] = result
		}
	} else {
		m.works(saved, resolved)
	}
	if loginErr != nil {
		m.tested[saved.ID] = testResult{seen: fingerprint(saved), needsLogin: true, text: "The login could not be saved in the credential store."}
	}
	// Try those again that could not be deleted, and tell the user if that fails.
	if entry.Login != saved.Login {
		m.discard(entry, entry.Login, false)
	}
	if entry.HTTPLogin != saved.HTTPLogin {
		m.discard(entry, entry.HTTPLogin, true)
	}
	switch {
	case loginErr != nil:
		caution = " The login could not be saved in the credential store, so your AI client asks for it again."
	case header != "":
		m.remember(saved.Login, header)
	case entry.Login != "" && saved.Login == "":
		caution = " The login of " + saved.Name + " was for the old address, so it is not used any more."
	}
	if entry.HTTPLogin != "" && saved.HTTPLogin == "" {
		caution += " The login for HTTP mode was for the old address too. To set a new one, run: opengrok-go-mcp login " + saved.Name + " --http"
	}
	if m.first {
		if notice += caution + " It works."; len(resolved.Capabilities.Refused) > 0 {
			notice += " " + m.tested[saved.ID].text
		}
		login.RenderServers(w, http.StatusOK, login.ServersPage{View: "added", Notice: notice})
		m.site.Close()
		return
	}
	m.caution = strings.TrimSpace(caution)
	m.back(w, r, notice)
}

func withoutIDs(server config.SavedServer) config.SavedServer {
	server.ID, server.Login, server.HTTPLogin = "", "", ""
	return server
}

func (m *manager) works(server config.SavedServer, resolved config.Config) {
	text := ""
	switch count := len(resolved.Projects); {
	case count == 1:
		text = "1 project"
	case count > 1:
		text = fmt.Sprintf("%d projects", count)
	}
	if len(resolved.Capabilities.Refused) > 0 {
		if text != "" {
			text += "."
		}
		if resolved.OpenGrokAuthHeader == "" {
			text += " Missing or limited without a login: " + refusedFunctions(resolved) + "."
		} else {
			text += " " + refusedNote(resolved)
		}
	}
	m.tested[server.ID] = testResult{seen: fingerprint(server), works: true, text: strings.TrimSpace(text),
		projects: len(resolved.Projects), refused: refusedFunctions(resolved)}
}

func rejectedLogin(entry config.SavedServer) testResult {
	return testResult{seen: fingerprint(entry), rejected: true, needsLogin: true, text: "OpenGrok rejected the saved login."}
}

// test returns false if the login was rejected before, and then sends nothing.
func (m *manager) test(entry config.SavedServer) bool {
	if old := m.tested[entry.ID]; old.rejected && old.seen == fingerprint(entry) {
		return false // sending it again can lock the account
	}
	result := testResult{seen: fingerprint(entry)}
	cfg, httpClient, err := newTest(entry, entry)
	if err == nil {
		var resolved config.Config
		if resolved, err = m.quietly(func() (config.Config, error) { return runTest(cfg, httpClient) }); err == nil {
			m.works(entry, resolved)
			return true
		}
	}
	switch {
	case opengrok.IsAuthRejection(err):
		result = rejectedLogin(entry)
	case needsLogin(err) && cfg.OpenGrokAuthHeader != "":
		result.needsLogin, result.text = true, "OpenGrok does not allow the saved login to search."
	case needsLogin(err):
		result.needsLogin = true
	default:
		result.text, result.offer = m.explain(err), offer(err)
	}
	m.tested[entry.ID] = result
	return true
}

// quietly runs a test and shows its log only if the error refers to it.
func (m *manager) quietly(test func() (config.Config, error)) (config.Config, error) {
	if m.out == nil {
		return test()
	}
	var details bytes.Buffer
	before := log.Writer()
	log.SetOutput(&details)
	defer log.SetOutput(before)
	resolved, err := test()
	if err != nil && strings.Contains(err.Error(), detailsInLog) {
		_, _ = details.WriteTo(m.out)
	}
	return resolved, err
}

// explain says why a test failed, in the words of the page.
func (m *manager) explain(err error) string {
	text := sentence(err)
	var problem *mcpserver.Error
	if errors.As(err, &problem) {
		text = problem.Message + " " + strings.Replace(testSuggestion(problem), lastResort, "", 1) // the page offers that
	}
	if m.out != nil {
		text = strings.Replace(text, detailsInLog, "the terminal has the details", 1)
	}
	return strings.NewReplacer(
		"Ask the user whether to set", "Try",
		"Ask the user to check", "Check",
		"Ask the user to set", "Set",
		"Ask the user to use", "Use",
		"Ask the user to add", "Add",
		"Ask the user to get", "Get",
		"Ask the user to have", "Have",
	).Replace(onThePage.Replace(inSetupTerms(text)))
}

// onThePage gives the arguments of setup the names of the fields on the page.
var onThePage = strings.NewReplacer(
	"--web-base-url", "\"Web address\"",
	"--ca-file", "\"Certificate file\"",
	"--allow-legacy-tls", "\"Allow outdated TLS\"",
	"--insecure-skip-tls-verify", "\"Do not check the certificate\"",
)

// offer names the check that the page can leave out to connect anyway.
func offer(err error) string {
	var problem *mcpserver.Error
	switch {
	case !errors.As(err, &problem):
		return ""
	case strings.Contains(problem.Suggestion, "OPENGROK_MCP_ALLOW_LEGACY_TLS=true"):
		return "legacy"
	case strings.Contains(problem.Suggestion, lastResort):
		return "insecure"
	}
	return ""
}

// sentence makes a sentence of an error.
func sentence(err error) string {
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return ""
	}
	return upperFirst(strings.TrimSuffix(text, ".")) + "."
}

func upperFirst(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func saveError(err error) string {
	if errors.Is(err, config.ErrChanged) {
		return "The server was changed elsewhere after this page was opened, so nothing was saved. Go back to the list and try again."
	}
	return "The settings could not be saved: " + strings.TrimSuffix(err.Error(), ".") + "."
}

// discard deletes a login that the settings file does not name any more.
func (m *manager) discard(entry config.SavedServer, name string, shared bool) {
	if name == "" {
		return
	}
	var cfg config.Config
	cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL = entry.Addresses()
	m.leftover = append(m.leftover, leftoverLogin{name, cfg, shared})
	m.deleteLeftovers()
}

func (m *manager) deleteLeftovers() {
	m.leftover = slices.DeleteFunc(m.leftover, func(l leftoverLogin) bool {
		_, err := login.NewNamedStore(l.name, l.cfg.OpenGrokAPIBaseURL, l.cfg.OpenGrokWebBaseURL, l.shared).Delete()
		return err == nil
	})
}

// firstServer offers the page that adds the first server, for a tool call while
// none is saved.
type firstServer struct {
	mu   sync.Mutex
	page *manager
}

func (f *firstServer) Offer() mcpserver.LoginOffer {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.page != nil {
		select {
		case <-f.page.site.Done:
			f.page = nil
		default:
			f.page.site.Extend()
		}
	}
	const other = "save the address of OpenGrok (such as https://opengrok.example.com/source) with the command " +
		"\"opengrok-go-mcp setup <address>\", or set OPENGROK_MCP_BASE_URL in the configuration of the OpenGrok MCP server and restart it"
	if f.page == nil {
		page, err := openManager(true, login.LinkLifetime, nil)
		if err != nil {
			log.Printf("the page for the first server could not be opened: %v", err)
			return mcpserver.LoginOffer{Advice: "Ask the user to " + other + ". After the command, call the tool again; no restart is needed."}
		}
		f.page = page
	}
	return mcpserver.LoginOffer{
		URL:     f.page.site.URL,
		Done:    f.page.site.Done,
		Request: "Add your OpenGrok server. The page opens on the computer where the MCP server runs. The AI does not see a login that you enter there.",
		Advice: fmt.Sprintf("Give the user this link to add their OpenGrok server: %s It works only in a browser on the computer where the OpenGrok MCP server runs. "+
			"Do not open or fill in the page yourself, and never ask for a password in the chat. "+
			"When the user says that the server is added, call the tool again; no restart is needed. The link adds only the first server and stops working after %d minutes. "+
			"To add another one later, call the tool opengrok_servers. "+
			"If the user cannot open it, they can %s.", f.page.site.URL, int(login.LinkLifetime.Minutes()), other),
	}
}

// serversPage opens the page for all servers from an MCP server. Its link only
// goes to the browser.
type serversPage struct {
	mu   sync.Mutex
	page *manager
}

func (p *serversPage) open() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.page != nil {
		select {
		case <-p.page.site.Done:
			p.page = nil
		default:
			p.page.site.Extend()
		}
	}
	if p.page == nil {
		page, err := openManager(false, manageIdle, nil)
		if err != nil {
			return err
		}
		p.page = page
	}
	opened, link := make(chan error, 1), p.page.site.URL
	go func() { opened <- openBrowser(link) }()
	select {
	case err := <-opened:
		return err
	case <-time.After(browserWait): // some systems return only when the browser is closed
		return nil
	}
}

func (f *firstServer) Rejection() *opengrok.AuthRejectedError { return nil }
func (f *firstServer) Changed() bool                          { return false }
func (f *firstServer) Wait() time.Duration                    { return 30 * time.Second }
