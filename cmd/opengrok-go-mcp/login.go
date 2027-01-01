// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// userLogin is the login of a running server if no variable sets one. It comes
// from the credential store or from the login page.
type userLogin struct {
	cfg        config.Config
	httpClient *http.Client
	client     *opengrok.Client
	page       *login.Page // nil if HTTP mode must not have one
	clearCache func()

	mu    sync.Mutex
	store *login.Store
	// entry is the saved server that the login is for, as the settings file had
	// it last. It has no ID if the address is from a variable.
	entry   config.SavedServer
	header  string
	failed  bool  // OpenGrok did not accept header
	changed bool  // connect has not checked header yet
	unread  error // why the login that the settings file names could not be read
	version int   // counts the changes of header and store
	gone    bool  // the server was removed, or has another address or login
}

func newUserLogin(cfg config.Config, httpClient *http.Client, client *opengrok.Client, clearCache func()) *userLogin {
	u := &userLogin{cfg: cfg, httpClient: httpClient, client: client, clearCache: clearCache, store: loginStore(cfg, cfg.Transport == config.TransportHTTP)}
	if cfg.Transport == config.TransportHTTP && cfg.LoginPageURL == "" && !isLoopback(cfg.Listen) {
		return u
	}
	u.page = &login.Page{
		OpenGrok:  loginAddress(cfg),
		Warnings:  loginWarnings(cfg, cfg.Transport == config.TransportHTTP),
		PublicURL: cfg.LoginPageURL,
		Submit:    u.submit,
		Remember: func() login.Remember {
			if _, err := u.currentStore().Load(); err != nil {
				return login.RememberNever
			}
			return login.RememberAsk
		},
	}
	return u
}

func loginStore(cfg config.Config, shared bool) *login.Store {
	return login.NewStore(cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, shared)
}

func (u *userLogin) shared() bool { return u.cfg.Transport == config.TransportHTTP }

func (u *userLogin) currentStore() *login.Store {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.store
}

// useStore looks for the login of a saved server under this name.
func (u *userLogin) useStore(name string) {
	u.store = login.NewNamedStore(name, u.cfg.OpenGrokAPIBaseURL, u.cfg.OpenGrokWebBaseURL, u.shared())
}

// update is called when the settings file names another login. The old one was
// replaced or removed, so it is not sent any more. The next check loads the new one.
func (u *userLogin) update(entry config.SavedServer) {
	u.mu.Lock()
	defer u.mu.Unlock()
	replaced := entry.LoginName(u.shared()) != u.entry.LoginName(u.shared())
	u.entry = entry
	if replaced {
		u.useStore(entry.LoginName(u.shared()))
		u.forget()
		u.clearCache()
		u.page.Expire() // it was opened before the change, which must win
	}
}

// forget stops using the login. The caller holds mu.
func (u *userLogin) forget() {
	u.header, u.failed, u.changed = "", false, true
	u.version++
	u.client.SetAuthorizationHeader("")
}

// retire is called when another userLogin takes over. now is the entry as it
// is in the settings file, or empty if it was removed.
func (u *userLogin) retire(now config.SavedServer) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if now.ID == "" || !u.sameLogin(now) {
		u.gone = true
		u.forget() // a check that still runs must not send it
	}
	u.page.Expire()
}

func (u *userLogin) sameLogin(entry config.SavedServer) bool {
	return u.entry.SameAddress(entry) && u.entry.LoginName(u.shared()) == entry.LoginName(u.shared())
}

// takeOver keeps the login after an edit such as another default project. So
// one that is only in memory is not lost, and a rejected one is not sent again.
func (u *userLogin) takeOver(old *userLogin) {
	old.mu.Lock()
	defer old.mu.Unlock()
	if !old.gone && old.sameLogin(u.entry) {
		u.header, u.failed = old.header, old.failed
		u.client.CopyLogin(old.client)
	}
}

// loginAddress names every address that gets the login.
func loginAddress(cfg config.Config) string {
	if cfg.OpenGrokAPIBaseURL == cfg.OpenGrokWebBaseURL+"/api/v1" {
		return cfg.WebAddress()
	}
	return cfg.WebAddress() + " and " + cfg.APIAddress()
}

// isLoopback reports whether only this computer can reach address, which is a
// host, or a host and port.
func isLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// isUnencrypted reports whether others on the network can read what is sent to
// address.
func isUnencrypted(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && strings.EqualFold(parsed.Scheme, "http") && !isLoopback(parsed.Hostname())
}

func loginWarnings(cfg config.Config, shared bool) []string {
	var warnings []string
	if shared {
		warnings = append(warnings, "This login will be shared. Everyone who can reach the MCP server can search and read OpenGrok with it.")
	}
	if isUnencrypted(cfg.LoginPageURL) {
		warnings = append(warnings, "This page is not encrypted. Others on the network can read what you enter.")
	}
	if isUnencrypted(cfg.OpenGrokAPIBaseURL) || isUnencrypted(cfg.OpenGrokWebBaseURL) {
		warnings = append(warnings, "The address of OpenGrok starts with http://, so your login is sent to it without encryption.")
	}
	if cfg.InsecureSkipTLSVerify {
		warnings = append(warnings, "The certificate of OpenGrok is not checked, so another server could receive your login.")
	}
	return warnings
}

// connect is like the function connect, with the login the user gave. If the
// user logs in during the check, here or in another process, it checks again.
func (u *userLogin) connect(backend mcpserver.Backend) (config.Config, error) {
	for {
		cfg := u.cfg
		var version int
		cfg.OpenGrokAuthHeader, version = u.choose()
		resolved, err := connect(cfg, u.client, backend)
		if rejection := u.client.AuthRejection(); rejection != nil {
			err = rejection
		}
		u.mu.Lock()
		if u.version == version || u.gone {
			u.failed, u.changed = needsLogin(err), false
			unread := u.unread
			u.mu.Unlock()
			return resolved, explainUnread(err, unread)
		}
		u.mu.Unlock()
	}
}

// explainUnread says that a login is saved, if it is missing only because the
// credential store could not be read.
func explainUnread(err, unread error) error {
	var problem *mcpserver.Error
	if unread == nil || !errors.As(err, &problem) {
		return err
	}
	before, found := strings.CutSuffix(problem.Message, noLoginConfigured)
	if !found {
		return err
	}
	explained := *problem
	cause, remedy := "could not be read", "unlock it and restart the OpenGrok MCP server"
	if errors.Is(unread, login.ErrStoreSlow) {
		cause, remedy = "did not answer, maybe because it waits for its own password", "unlock it, and then call the tool again"
	}
	explained.Message = fmt.Sprintf("%s. A login is saved, but the credential store of the computer (such as Keychain, GNOME Keyring or KWallet) %s. "+
		"First ask the user to %s: the saved login then works again. "+
		"A new login replaces the saved one and lasts only until the server stops, so offer it only if that does not help.", before, cause, remedy)
	return &explained
}

func needsLogin(err error) bool {
	var problem *mcpserver.Error
	return opengrok.IsAuthRejection(err) || errors.As(err, &problem) && problem.Code == mcpserver.CodeAuthRequired
}

// choose returns the login to use. It reads the credential store if there is
// none that works, because the login command can have saved another one. version
// tells if the login changed since.
func (u *userLogin) choose() (header string, version int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.gone && (u.header == "" || u.failed || u.client.AuthRejection() != nil) {
		store, before := u.store, u.version
		u.mu.Unlock() // the store can be slow, and calls to other servers would wait too
		saved, err := store.Load()
		u.mu.Lock()
		u.unread = nil
		if err != nil && u.entry.LoginName(u.shared()) != "" {
			u.unread = err
		}
		if err != nil && (u.cfg.Debug || u.unread != nil) {
			log.Printf("saved login not read: %v", err)
		}
		if saved != "" && u.version == before {
			u.use(saved)
		}
	}
	return u.header, u.version
}

// use sends header with all further requests. The caller holds mu.
func (u *userLogin) use(header string) {
	if header != u.header {
		u.header, u.failed, u.changed = header, false, true
		u.version++
		u.client.SetAuthorizationHeader(header)
		u.clearCache() // another login can see other projects
		warnUnencrypted(u.cfg)
	}
}

// submit handles the form of the login page.
func (u *userLogin) submit(header string, remember bool) (string, error) {
	if u.cfg.Saved != nil {
		return u.submitSaved(header, remember)
	}
	resolved, err := tryLogin(u.cfg, u.httpClient, header)
	if err != nil {
		return "", err
	}
	u.mu.Lock()
	u.header = "" // it works now, even if it is the one that was rejected
	u.use(header)
	u.mu.Unlock()

	note := refusedNote(resolved)
	if !remember {
		if saved, _ := u.store.Load(); saved == "" {
			return note, nil // or the store cannot be used, and would only ask for a password
		}
		_, _ = u.store.Delete() // an earlier one that did not work, or that the user no longer wants
		return note, nil
	}
	if err := u.store.Save(header); err != nil {
		log.Printf("the login could not be saved: %v", err)
		return strings.TrimSpace("The login could not be saved, so it works only until the MCP server stops. " + note), nil
	}
	return note, nil
}

const linkIsOld = "The settings of this OpenGrok server changed, so this link does not work any more. Nothing was sent. " +
	"Ask your AI client to call the tool again."

// submitSaved is submit for a saved server. The file can change while the page
// is open, so it is checked before the login is sent, and again before it is saved.
func (u *userLogin) submitSaved(header string, remember bool) (string, error) {
	u.mu.Lock()
	entry := u.entry
	u.mu.Unlock()
	servers, err := config.LoadServers()
	if err == nil {
		_, err = config.Unchanged(servers, entry, u.shared())
	}
	if err != nil {
		return "", errors.New(linkIsOld)
	}
	resolved, err := tryLogin(u.cfg, u.httpClient, header)
	if err != nil {
		return "", err
	}

	name, note := "", refusedNote(resolved)
	if remember {
		if name, err = saveLogin(entry, u.cfg, u.shared(), header); errors.Is(err, config.ErrChanged) {
			return "", errors.New("The settings of this OpenGrok server changed, so the login was not saved. Ask your AI client to call the tool again.")
		} else if err != nil {
			log.Printf("the login could not be saved: %v", err)
			name = ""
			note = strings.TrimSpace("The login could not be saved, so it works only until the MCP server stops. " + note)
		}
	}
	old := entry.LoginName(u.shared())
	if name == "" && old != "" {
		// An earlier one that did not work, or that the user no longer wants.
		if err := config.SetLogin(entry, u.shared(), ""); err != nil {
			return "", errors.New("The settings file could not be changed, so the login is not used. Ask your AI client to call the tool again.")
		}
		deleteLogin(old, u.cfg, u.shared())
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if now := u.entry.LoginName(u.shared()); now != old && now != name {
		return note, nil // another process logged in or out since, and that counts
	}
	if u.shared() {
		u.entry.HTTPLogin = name
	} else {
		u.entry.Login = name
	}
	u.useStore(name)
	u.header = "" // it works now, even if it is the one that was rejected
	u.use(header)
	return note, nil
}

// saveLogin saves a login of a saved server under a new name, which it returns.
// If only the settings could not be changed, it returns the name with the error.
func saveLogin(entry config.SavedServer, cfg config.Config, shared bool, header string) (string, error) {
	name := rand.Text()
	store := login.NewNamedStore(name, cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, shared)
	if err := store.Save(header); err != nil {
		return "", err
	}
	if err := config.SetLogin(entry, shared, name); err != nil {
		_, _ = store.Delete()
		return name, err
	}
	if old := entry.LoginName(shared); old != "" {
		deleteLogin(old, cfg, shared)
	}
	return name, nil
}

// deleteLogin deletes a login that the settings file does not name any more, so
// no server uses it, also if this fails.
func deleteLogin(name string, cfg config.Config, shared bool) {
	if _, err := login.NewNamedStore(name, cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, shared).Delete(); err != nil {
		log.Printf("an old login is not used any more, but could not be deleted from the credential store: %v", err)
	}
}

// tryLogin checks the login with a client of its own, so that one that fails
// changes nothing. Its errors are for the login page.
func tryLogin(cfg config.Config, httpClient *http.Client, header string) (config.Config, error) {
	cfg.OpenGrokAuthHeader = header
	client := opengrok.NewClient(cfg.OpenGrokAPIBaseURL, httpClient, opengrokOptions(cfg)...)
	resolved, err := connect(cfg, client, client)
	if client.AuthRejection() != nil {
		return resolved, errors.New("OpenGrok did not accept this login. Check it before you try again: repeated failures can lock the account.")
	}
	var problem *mcpserver.Error
	switch {
	case needsLogin(err):
		return resolved, errors.New("OpenGrok does not allow this login to search. Check the login, or ask for access.")
	case errors.As(err, &problem):
		return resolved, errors.New("The login could not be tested. " + problem.Message)
	}
	return resolved, err
}

func refusedNote(cfg config.Config) string {
	if len(cfg.Capabilities.Refused) == 0 {
		return ""
	}
	return fmt.Sprintf("OpenGrok refused this login for: %s. The login may be wrong or lack a permission, even if searches work.", refusedFunctions(cfg))
}

func refusedFunctions(cfg config.Config) string {
	names := make([]string, 0, len(cfg.Capabilities.Refused))
	for _, name := range cfg.Capabilities.Refused {
		names = append(names, cmp.Or(checkedFunctions[name], name))
	}
	return strings.Join(names, ", ")
}

func (u *userLogin) Rejection() *opengrok.AuthRejectedError { return u.client.AuthRejection() }

func (u *userLogin) Changed() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.changed
}

func (u *userLogin) Wait() time.Duration {
	if u.cfg.Transport == config.TransportHTTP {
		return 5 * time.Second // the answer must be sent before the write timeout
	}
	return 30 * time.Second
}

const setTokenVariable = "set OPENGROK_MCP_API_TOKEN to \"Bearer <token>\" or \"Basic <user>:<password>\" " +
	"in the configuration of the OpenGrok MCP server and restart it"

// setVariables is the way to log in without a page or the command.
func (u *userLogin) setVariables() string {
	if u.cfg.Saved != nil {
		return "set OPENGROK_MCP_BASE_URL and OPENGROK_MCP_API_TOKEN in the configuration of the OpenGrok MCP server and restart it, which then uses only that address and none of the saved servers"
	}
	return setTokenVariable
}

func (u *userLogin) ignoredVariable() string {
	if u.cfg.Saved == nil || os.Getenv("OPENGROK_MCP_API_TOKEN")+os.Getenv("OPENGROK_MCP_BASIC_AUTH_TOKEN") == "" {
		return ""
	}
	return " A login is set in a variable, but it is not used: it belongs to an address in OPENGROK_MCP_BASE_URL, and this address is from the settings file."
}

// openGrokName names the server for the user.
func (u *userLogin) openGrokName() string {
	if u.cfg.Saved == nil {
		return "OpenGrok"
	}
	return "the OpenGrok server " + u.cfg.Saved.Name()
}

func (u *userLogin) Offer() mcpserver.LoginOffer {
	shared := u.cfg.Transport == config.TransportHTTP
	if u.page != nil {
		link, done, err := u.page.Open()
		if err == nil {
			return u.offer(link, done, shared)
		}
		log.Printf("the login page could not be opened: %v", err)
	}
	return mcpserver.LoginOffer{Advice: fmt.Sprintf("Ask the user to log in on the computer where the OpenGrok MCP server runs, with the command %q, "+
		"and then call the tool again; no restart is needed. Or the user can %s. Never ask for the password in the chat.",
		loginCommand(u.cfg, shared), u.setVariables()) + u.ignoredVariable()}
}

func (u *userLogin) offer(link string, done <-chan struct{}, shared bool) mcpserver.LoginOffer {
	request := fmt.Sprintf("Log in to %s at %s. The AI does not see your password.", u.openGrokName(), loginAddress(u.cfg))
	place := "It works only in a browser on the computer where the OpenGrok MCP server runs."
	if u.cfg.LoginPageURL != "" {
		place = "It opens a page of the OpenGrok MCP server."
	}
	if shared {
		const warning = " Everyone who can reach the MCP server will use this login."
		if u.cfg.LoginPageURL == "" {
			request += " The page opens only on the computer where the MCP server runs."
		}
		request += warning
		place += " Tell the user:" + warning
	}
	return mcpserver.LoginOffer{
		URL:     link,
		Done:    done,
		Request: request,
		Advice: fmt.Sprintf("Give the user this link to log in: %s %s "+
			"Never ask for the password in the chat, and do not open or fill in the page yourself. "+
			"When the user says that they have logged in, call the tool again; no restart is needed. The link stops working after %d minutes. "+
			"If the user cannot open it, for example because the server runs in a container, they can %s.",
			link, place, int(login.LinkLifetime.Minutes()), u.setVariables()) + u.ignoredVariable(),
	}
}

// loginCommand returns the command that saves a login for this server.
func loginCommand(cfg config.Config, shared bool) string {
	command := "opengrok-go-mcp login "
	if shared {
		command += "--http "
	}
	if cfg.Saved != nil {
		return command + cfg.Saved.Name()
	}
	if cfg.CAFile != "" {
		command += "--ca-file '" + cfg.CAFile + "' "
	}
	if cfg.AllowLegacyTLS {
		command += "--allow-legacy-tls "
	}
	if cfg.InsecureSkipTLSVerify {
		command += "--insecure-skip-tls-verify "
	}
	if cfg.OpenGrokAPIBaseURL == cfg.OpenGrokWebBaseURL+"/api/v1" {
		return command + cfg.WebAddress()
	}
	return command + "--web-base-url " + cfg.WebAddress() + " " + cfg.APIAddress()
}

// openBrowser is a variable for tests.
var openBrowser = func(link string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", link).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Run()
	default:
		return exec.Command("xdg-open", link).Run()
	}
}

// savedLogin is where the login command saves a login: for a saved server, for
// servers that have the address in a variable, or for both.
type savedLogin struct {
	cfg     config.Config
	entry   *config.SavedServer
	address *login.Store
	shared  bool
}

// findLogin finds the server that the argument names. It is the name of a saved
// server or an address, and can be missing if there is only one server.
func findLogin(cfg config.Config, target, webAddress string, shared, remove bool) (savedLogin, error) {
	found := savedLogin{shared: shared}
	isAddress := strings.Contains(target, "://") || target == "" && cfg.OpenGrokAPIBaseURL != ""
	if isAddress && target != "" {
		var err error
		if cfg.OpenGrokAPIBaseURL, err = cleanAddress("the address", target); err != nil {
			return found, err
		}
		if cfg.OpenGrokWebBaseURL, err = cleanAddress("--web-base-url", webAddress); err != nil {
			return found, err
		}
	} else if webAddress != "" {
		return found, errors.New("--web-base-url needs the address of the API too")
	}

	servers, err := config.LoadServers()
	if err != nil {
		return found, err
	}
	if !isAddress {
		i, err := config.FindServer(servers, target)
		switch {
		case err != nil:
			return found, err
		case i < 0 && target != "":
			return found, fmt.Errorf("no server with the name %q is saved. Saved: %s. An address starts with https:// or http://",
				target, cmp.Or(config.ServerNames(servers), "none"))
		case i < 0:
			return found, errors.New("login needs the address of OpenGrok, such as https://opengrok.example.com/source")
		}
		found.entry = &servers[i]
	} else {
		if err := cfg.Validate(); err != nil {
			return found, errors.New(inSetupTerms(err.Error()))
		}
		found.cfg = cfg
		found.address = login.NewStore(cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, shared)
		address := config.SavedServer{Address: cfg.OpenGrokAPIBaseURL, WebAddress: cfg.OpenGrokWebBaseURL}
		var same []config.SavedServer
		for _, server := range servers {
			if server.SameAddress(address) {
				same = append(same, server)
			}
		}
		if len(same) > 1 && !remove { // the login for the address alone can still be deleted
			return found, fmt.Errorf("several saved servers have this address. Give the name of one: %s", config.ServerNames(same))
		}
		if len(same) == 1 {
			found.entry = &same[0]
		}
	}
	if found.entry != nil {
		found.cfg, err = cfg.ForServer(*found.entry, config.NewSaved(found.entry.ID, found.entry.Name))
		if err != nil {
			return found, errors.New(inSetupTerms(err.Error()))
		}
	}
	return found, nil
}

func (l savedLogin) name() string {
	if l.entry != nil {
		return l.entry.Name + " (" + l.cfg.OpenGrokWebBaseURL + ")"
	}
	return l.cfg.OpenGrokWebBaseURL
}

// check returns an error if the login would go to a server that was edited since.
func (l savedLogin) check() error {
	if l.entry == nil {
		return nil
	}
	servers, err := config.LoadServers()
	if err == nil {
		_, err = config.Unchanged(servers, *l.entry, l.shared)
	}
	if err != nil {
		return errors.New("The settings of this server changed. Nothing was sent. Stop the command and run it again.")
	}
	return nil
}

func (l savedLogin) save(header string) error {
	if l.entry != nil {
		if _, err := saveLogin(*l.entry, l.cfg, l.shared, header); err != nil {
			return err
		}
	}
	if l.address != nil {
		return l.address.Save(header)
	}
	return nil
}

func (l savedLogin) remove() (removed bool, err error) {
	if l.entry != nil && l.entry.LoginName(l.shared) != "" {
		// First the settings file, so that no server uses the login any more.
		if err := config.SetLogin(*l.entry, l.shared, ""); err != nil {
			return false, err
		}
		if _, err := login.NewNamedStore(l.entry.LoginName(l.shared), l.cfg.OpenGrokAPIBaseURL, l.cfg.OpenGrokWebBaseURL, l.shared).Delete(); err != nil {
			return false, fmt.Errorf("servers do not use it any more, but it is still in the credential store: %w", err)
		}
		removed = true
	}
	if l.address != nil {
		deleted, err := l.address.Delete()
		return removed || deleted, err
	}
	return removed, nil
}

// runLogin saves a login in the credential store, or removes it.
func runLogin(args []string, out io.Writer) error {
	cfg := config.FromEnv()
	webAddress, caFile, legacyTLS, insecure := "", cfg.CAFile, cfg.AllowLegacyTLS, cfg.InsecureSkipTLSVerify
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	shared := flags.Bool("http", false, "save the login for servers in HTTP mode, where everyone who can reach the server uses it")
	remove := flags.Bool("remove", false, "delete the saved login")
	flags.StringVar(&webAddress, "web-base-url", "", "address of the web UI, only if it differs from the API's; <address> must then be the full API address")
	flags.StringVar(&caFile, "ca-file", caFile, "PEM file with certificates to trust in addition to the system's")
	flags.BoolVar(&legacyTLS, "allow-legacy-tls", legacyTLS, "allow TLS 1.0 and 1.1 and outdated ciphers")
	flags.BoolVar(&insecure, "insecure-skip-tls-verify", insecure, "do not verify the server's certificate (last resort)")
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), `Usage: opengrok-go-mcp login [name or address] [flags]

Opens a page in the browser to log in to OpenGrok, and saves the login in the
credential store of this computer. Give the name of a server that the setup
command saved, or the address in OPENGROK_MCP_BASE_URL of an MCP server without
OPENGROK_MCP_API_TOKEN. With one saved server, the name can be left out.

`)
		flags.PrintDefaults()
	}
	target, err := parseAddress(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	// The page of this command is always on this computer.
	cfg.Transport, cfg.LoginPageURL = config.TransportStdio, ""
	found, err := findLogin(cfg, target, webAddress, *shared, *remove)
	if err != nil {
		return err
	}
	if *remove {
		return removeLogin(out, found)
	}
	flags.Visit(func(f *flag.Flag) { // instead of what is saved
		switch f.Name {
		case "ca-file":
			found.cfg.CAFile = caFile
		case "allow-legacy-tls":
			found.cfg.AllowLegacyTLS = legacyTLS
		case "insecure-skip-tls-verify":
			found.cfg.InsecureSkipTLSVerify = insecure
		}
	})
	if err := storeWorks(found.cfg, *shared); err != nil {
		return fmt.Errorf("this computer has no credential store that can be used (%w). "+
			"Set OPENGROK_MCP_BASE_URL and OPENGROK_MCP_API_TOKEN in the configuration of the MCP server instead", err)
	}
	fromVariable := found.cfg.OpenGrokAuthHeader != ""
	found.cfg.OpenGrokAuthHeader = "" // the warning about an unencrypted login is on the page
	httpClient, err := newHTTPClient(found.cfg)
	if err != nil {
		return err
	}
	err = askForLogin(out, found.cfg, httpClient, *shared, found.check, func(header string, _ config.Config) error { return found.save(header) })
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "The login for %s is saved.", found.name())
	if found.entry != nil {
		fmt.Fprint(out, " MCP servers that use this saved server take it with the next tool call.")
	}
	if found.address != nil {
		fmt.Fprint(out, " MCP servers with this address in OPENGROK_MCP_BASE_URL use it with the next tool call if they wait for a login; restart others.")
	}
	fmt.Fprintln(out)
	if fromVariable {
		fmt.Fprintln(out, "OPENGROK_MCP_API_TOKEN is set here. Servers that have it too use it instead of the saved login.")
	}
	return nil
}

// storeWorks returns the reason if the credential store cannot be used.
func storeWorks(cfg config.Config, shared bool) error {
	_, err := login.NewStore(cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, shared).Load()
	return err
}

func removeLogin(out io.Writer, found savedLogin) error {
	removed, err := found.remove()
	if err != nil {
		return fmt.Errorf("the login could not be deleted: %w", err)
	}
	if !removed {
		fmt.Fprintf(out, "No login is saved for %s.\n", found.name())
		return nil
	}
	fmt.Fprintf(out, "The saved login for %s is deleted.", found.name())
	if found.entry != nil {
		fmt.Fprint(out, " MCP servers stop using it with their next tool call.")
	}
	if found.address != nil {
		fmt.Fprint(out, " MCP servers with this address in OPENGROK_MCP_BASE_URL keep it until they are restarted.")
	}
	fmt.Fprintln(out)
	return nil
}

// askForLogin shows the login page until a login works and save has accepted it.
// check, if any, runs before a login is sent.
func askForLogin(out io.Writer, cfg config.Config, httpClient *http.Client, shared bool, check func() error, save func(header string, resolved config.Config) error) error {
	// The log of each test would bury the link.
	logOutput := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(logOutput)

	var saved bool // read after done, which is closed after the last Submit
	page := &login.Page{
		OpenGrok: loginAddress(cfg),
		Warnings: loginWarnings(cfg, shared),
		Remember: func() login.Remember { return login.RememberAlways },
		Submit: func(header string, _ bool) (string, error) {
			if check != nil {
				if err := check(); err != nil {
					return "", err
				}
			}
			resolved, err := tryLogin(cfg, httpClient, header)
			if err != nil {
				return "", err
			}
			if err := save(header, resolved); err != nil {
				return "", fmt.Errorf("The login works, but it could not be saved: %w.", err)
			}
			saved = true
			return refusedNote(resolved), nil
		},
	}
	link, done, err := page.Open()
	if err != nil {
		return fmt.Errorf("the login page could not be opened: %w", err)
	}
	fmt.Fprintf(out, "Log in on this page, in a browser on this computer:\n  %s\n", link)
	if err := waitForPage(out, link, done); err != nil {
		return errors.New("stopped; no login was saved")
	}
	if !saved {
		return errors.New("no login was saved: the page was open too long, or too many logins failed. Run the command again")
	}
	return nil
}
