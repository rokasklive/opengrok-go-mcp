// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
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
	store      *login.Store
	page       *login.Page // nil if HTTP mode must not have one
	clearCache func()

	mu      sync.Mutex
	header  string
	failed  bool // OpenGrok did not accept header
	changed bool // connect has not checked header yet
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
			if _, err := u.store.Load(); err != nil {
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
// user logs in during the check, it checks again with the new login.
func (u *userLogin) connect(backend mcpserver.Backend) (config.Config, error) {
	for {
		cfg := u.cfg
		cfg.OpenGrokAuthHeader = u.choose()
		resolved, err := connect(cfg, u.client, backend)
		if rejection := u.client.AuthRejection(); rejection != nil {
			err = rejection
		}
		u.mu.Lock()
		if u.header == cfg.OpenGrokAuthHeader {
			u.failed, u.changed = needsLogin(err), false
			u.mu.Unlock()
			return resolved, err
		}
		u.mu.Unlock()
	}
}

func needsLogin(err error) bool {
	var problem *mcpserver.Error
	return opengrok.IsAuthRejection(err) || errors.As(err, &problem) && problem.Code == mcpserver.CodeAuthRequired
}

// choose returns the login to use. It reads the credential store if there is
// none that works, because the login command can have saved another one.
func (u *userLogin) choose() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.header == "" || u.failed || u.client.AuthRejection() != nil {
		saved, err := u.store.Load()
		if err != nil && u.cfg.Debug {
			log.Printf("saved login not read: %v", err)
		}
		if saved != "" {
			u.use(saved)
		}
	}
	return u.header
}

// use sends header with all further requests. The caller holds mu.
func (u *userLogin) use(header string) {
	if header != u.header {
		u.header, u.failed, u.changed = header, false, true
		u.client.SetAuthorizationHeader(header)
		u.clearCache() // another login can see other projects
		warnUnencrypted(u.cfg)
	}
}

// submit handles the form of the login page.
func (u *userLogin) submit(header string, remember bool) (string, error) {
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
		loginCommand(u.cfg, shared), setTokenVariable)}
}

func (u *userLogin) offer(link string, done <-chan struct{}, shared bool) mcpserver.LoginOffer {
	request := fmt.Sprintf("Log in to OpenGrok at %s. The AI does not see your password.", loginAddress(u.cfg))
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
			link, place, int(login.LinkLifetime.Minutes()), setTokenVariable),
	}
}

// loginCommand returns the command that saves a login for this server.
func loginCommand(cfg config.Config, shared bool) string {
	command := "opengrok-go-mcp login "
	if shared {
		command += "--http "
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

// runLogin saves a login in the credential store, or removes it.
func runLogin(args []string, out io.Writer) error {
	cfg := config.FromEnv()
	webAddress := ""
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	shared := flags.Bool("http", false, "save the login for servers in HTTP mode, where everyone who can reach the server uses it")
	remove := flags.Bool("remove", false, "delete the saved login")
	flags.StringVar(&webAddress, "web-base-url", "", "address of the web UI, only if it differs from the API's; <address> must then be the full API address")
	flags.StringVar(&cfg.CAFile, "ca-file", cfg.CAFile, "PEM file with certificates to trust in addition to the system's")
	flags.BoolVar(&cfg.AllowLegacyTLS, "allow-legacy-tls", cfg.AllowLegacyTLS, "allow TLS 1.0 and 1.1 and outdated ciphers")
	flags.BoolVar(&cfg.InsecureSkipTLSVerify, "insecure-skip-tls-verify", cfg.InsecureSkipTLSVerify, "do not verify the server's certificate (last resort)")
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), `Usage: opengrok-go-mcp login [address] [flags]

Opens a page in the browser to log in to OpenGrok, and saves the login in the
credential store of this computer. MCP servers for the same address use it if
OPENGROK_MCP_API_TOKEN is not set. Without [address], it is the one from
OPENGROK_MCP_BASE_URL or from the setup command.

`)
		flags.PrintDefaults()
	}
	address, err := parseAddress(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if address != "" {
		if cfg.OpenGrokAPIBaseURL, err = cleanAddress("the address", address); err != nil {
			return err
		}
		if cfg.OpenGrokWebBaseURL, err = cleanAddress("--web-base-url", webAddress); err != nil {
			return err
		}
	} else if webAddress != "" {
		return errors.New("--web-base-url needs the address of the API too")
	}
	// The page of this command is always on this computer.
	cfg.Transport, cfg.LoginPageURL = config.TransportStdio, ""
	if err := cfg.ApplySettingsFile(); err != nil {
		return err
	}
	if cfg.OpenGrokAPIBaseURL == "" {
		return errors.New("login needs the address of OpenGrok, such as https://opengrok.example.com/source")
	}
	if err := cfg.Validate(); err != nil {
		return errors.New(inSetupTerms(err.Error()))
	}
	store := loginStore(cfg, *shared)
	if *remove {
		return removeLogin(out, store, cfg)
	}
	if _, err := store.Load(); err != nil {
		return fmt.Errorf("this computer has no credential store that can be used (%w). "+
			"Set OPENGROK_MCP_API_TOKEN in the configuration of the MCP server instead", err)
	}
	fromVariable := cfg.OpenGrokAuthHeader != ""
	cfg.OpenGrokAuthHeader = "" // the warning about an unencrypted login is on the page
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return err
	}
	if err := askForLogin(out, cfg, httpClient, store, *shared); err != nil {
		return err
	}
	fmt.Fprintf(out, "The login for %s is saved. MCP servers that wait for it use it with the next tool call; restart others.\n", cfg.OpenGrokWebBaseURL)
	if fromVariable {
		fmt.Fprintln(out, "OPENGROK_MCP_API_TOKEN is set here. Servers that have it too use it instead of the saved login.")
	}
	return nil
}

func removeLogin(out io.Writer, store *login.Store, cfg config.Config) error {
	removed, err := store.Delete()
	if err != nil {
		return fmt.Errorf("the login could not be deleted: %w", err)
	}
	if !removed {
		fmt.Fprintf(out, "No login is saved for %s.\n", cfg.OpenGrokWebBaseURL)
		return nil
	}
	fmt.Fprintf(out, "The saved login for %s is deleted. Servers that already use it keep it until they are restarted.\n", cfg.OpenGrokWebBaseURL)
	return nil
}

// askForLogin shows the login page until a login is saved.
func askForLogin(out io.Writer, cfg config.Config, httpClient *http.Client, store *login.Store, shared bool) error {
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
			resolved, err := tryLogin(cfg, httpClient, header)
			if err != nil {
				return "", err
			}
			if err := store.Save(header); err != nil {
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
	opened := make(chan error, 1) // some systems return only when the browser is closed
	go func() { opened <- openBrowser(link) }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for waiting := true; waiting; {
		select {
		case <-ctx.Done():
			return errors.New("stopped; no login was saved")
		case err := <-opened:
			if err != nil {
				fmt.Fprintln(out, "The browser could not be opened. Open the page yourself.")
			}
		case <-done:
			waiting = false
		}
	}
	if !saved {
		return errors.New("no login was saved: the page was open too long, or too many logins failed. Run the command again")
	}
	return nil
}
