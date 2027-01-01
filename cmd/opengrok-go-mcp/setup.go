// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const maxListedProjects = 50

// setup tests the connection to an OpenGrok server and saves it for the servers
// that MCP clients start. It asks only for a login, on a page, so an agent can
// run it. It uses no variable: with one, the test could pass here and the saved
// settings fail in a client.
func setup(args []string, out io.Writer) error {
	var server config.SavedServer
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.StringVar(&server.Name, "name", "", "short name for the server, such as work; needed for a second server and to change one of several")
	flags.StringVar(&server.DefaultProject, "default-project", "", "project to search when a tool call names none")
	flags.StringVar(&server.WebAddress, "web-base-url", "", "address of the web UI, only if it differs from the API's; <address> must then be the full API address")
	flags.StringVar(&server.CAFile, "ca-file", "", "PEM file with certificates to trust in addition to the system's")
	flags.BoolVar(&server.AllowLegacyTLS, "allow-legacy-tls", false, "allow TLS 1.0 and 1.1 and outdated ciphers")
	flags.BoolVar(&server.InsecureSkipTLSVerify, "insecure-skip-tls-verify", false, "do not verify the server's certificate (last resort)")
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), `Usage: opengrok-go-mcp setup <address> [flags]

Tests the connection to OpenGrok, lists its projects and saves the settings for
every MCP client. <address> is that of the OpenGrok start page, such as
https://opengrok.example.com/source.

If OpenGrok requires a login, a page opens in the browser. The login is saved in
the credential store of this computer. Variables such as OPENGROK_MCP_API_TOKEN
are not used.

To use several OpenGrok servers, give each one a name:
  opengrok-go-mcp setup https://opengrok.example.com/source --name work

MCP servers that already use the saved settings notice a new or changed server
with the next call. They need no restart.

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
	if address == "" {
		return errors.New("setup needs the address of OpenGrok, such as https://opengrok.example.com/source")
	}
	servers, err := config.LoadServers()
	if err != nil {
		return err
	}
	i, err := config.FindServer(servers, server.Name)
	if err != nil {
		return fmt.Errorf("nothing was saved: %w. Use --name with one of them to change it, or with a new name to add a server", err)
	}
	var old config.SavedServer
	if i >= 0 {
		old = servers[i]
		server.Name = old.Name
	}
	server.Name = cmp.Or(server.Name, "default")
	if err := config.CheckServerName(server.Name); err != nil {
		return fmt.Errorf("nothing was saved: %w", err)
	}
	if server.Address, err = cleanAddress("the address", address); err != nil {
		return err
	}
	if server.WebAddress, err = cleanAddress("--web-base-url", server.WebAddress); err != nil {
		return err
	}
	if server.CAFile != "" {
		// Clients start the server in another directory.
		if server.CAFile, err = filepath.Abs(server.CAFile); err != nil {
			return err
		}
	}

	cfg, header, err := testConnection(out, server, old)
	if err != nil {
		return fmt.Errorf("nothing was saved: %s", inSetupTerms(err.Error()))
	}
	if server.WebAddress == "" {
		server.Address = cfg.OpenGrokWebBaseURL
	}
	server.DefaultProject = strings.TrimSpace(server.DefaultProject)
	if err := checkDefaultProject(server, cfg); err != nil {
		return fmt.Errorf("nothing was saved: %w", err)
	}
	saved, path, loginErr, err := saveTested(server, cfg, header, func(server config.SavedServer) (config.SavedServer, []string, string, error) {
		return config.PutServer(server, &old)
	})
	if errors.Is(err, config.ErrChanged) {
		return errors.New("nothing was saved: the settings of this server were changed since setup started. Run it again")
	}
	if err != nil {
		return fmt.Errorf("the connection works, but it could not be saved: %w", err)
	}
	if loginErr != nil {
		saved.Login = ""
		fmt.Fprintf(out, "The login could not be saved (%v), so each MCP client asks for it again.\n", loginErr)
	}
	servers, _ = config.LoadServers()
	report(out, saved, cfg, path, servers)
	return nil
}

func checkDefaultProject(server config.SavedServer, cfg config.Config) error {
	if server.DefaultProject != "" && len(cfg.Projects) > 0 && !slices.Contains(cfg.Projects, server.DefaultProject) {
		return fmt.Errorf("OpenGrok has no project %q. Projects: %s", server.DefaultProject, listProjects(cfg.Projects))
	}
	return nil
}

type putFunc func(config.SavedServer) (saved config.SavedServer, dropped []string, path string, err error)

// saveTested saves a server that works with header, the login that the user
// entered for it, if any. loginErr is the reason if only the login was not saved.
func saveTested(server config.SavedServer, cfg config.Config, header string, put putFunc) (saved config.SavedServer, path string, loginErr, err error) {
	if header != "" {
		server.Login = rand.Text() // also if it cannot be saved, so that no server sends the old one again
		loginErr = login.NewNamedStore(server.Login, cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, false).Save(header)
	}
	saved, dropped, path, err := put(server)
	if err != nil {
		if header != "" {
			deleteLogin(server.Login, cfg, false)
		}
		return config.SavedServer{Login: server.Login}, path, nil, err // for another attempt to delete it
	}
	for _, name := range dropped {
		deleteLogin(name, cfg, false)
		deleteLogin(name, cfg, true)
	}
	return saved, path, loginErr, nil
}

// parseAddress accepts flags before and after the address, and returns "" if
// there is none. Its errors do not repeat an argument, which may be a login.
func parseAddress(flags *flag.FlagSet, args []string) (string, error) {
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	address := flags.Arg(0)
	if flags.NArg() > 1 {
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return "", err
		}
		if flags.NArg() > 0 {
			return "", fmt.Errorf("%s takes one address; a login goes on the page that opens, never in an argument", flags.Name())
		}
	}
	return strings.TrimSpace(address), nil
}

// cleanAddress keeps credentials out of the file. It looks for the @ before it
// cuts the query, because a password can contain a ? or #.
func cleanAddress(name, address string) (string, error) {
	if strings.Contains(address, "@") {
		return "", fmt.Errorf("nothing was saved: %s contains an @, so it may contain a login. "+
			"Give it without the login. A page asks for it", name)
	}
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		address = address[:end]
	}
	return strings.TrimSpace(address), nil
}

// newTest returns the connection for a test with only the settings that will be
// saved, and with the login of old if that is for the same address.
func newTest(server, old config.SavedServer) (config.Config, *http.Client, error) {
	server.DefaultProject = "" // checked after the test
	cfg, err := config.Default().ForServer(server, config.NewSaved("", server.Name))
	if err != nil {
		return cfg, nil, err
	}
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return cfg, nil, err
	}
	if old.Login != "" && server.SameAddress(old) {
		cfg.OpenGrokAuthHeader, _ = login.NewNamedStore(old.Login, cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL, false).Load()
	}
	return cfg, httpClient, nil
}

// runTest does what a server does at startup.
func runTest(cfg config.Config, httpClient *http.Client) (config.Config, error) {
	client := opengrok.NewClient(cfg.OpenGrokAPIBaseURL, httpClient, opengrokOptions(cfg)...)
	resolved, err := connect(cfg, client, client)
	if rejection := client.AuthRejection(); rejection != nil {
		err = rejection
	}
	return resolved, err
}

// testConnection tests a server. If OpenGrok needs a login, it asks for one on a
// page and returns it.
func testConnection(out io.Writer, server, old config.SavedServer) (cfg config.Config, header string, err error) {
	cfg, httpClient, err := newTest(server, old)
	if err != nil {
		return cfg, "", err
	}

	// The startup log would bury the outcome, so it is shown only if needed.
	var startupLog bytes.Buffer
	logOutput := log.Writer()
	log.SetOutput(&startupLog)
	defer log.SetOutput(logOutput)

	resolved, err := runTest(cfg, httpClient)
	if needsLogin(err) {
		if opengrok.IsAuthRejection(err) {
			fmt.Fprintf(out, "OpenGrok at %s rejected the saved login.\n", cfg.APIAddress())
		} else {
			fmt.Fprintf(out, "OpenGrok at %s requires a login.\n", cfg.APIAddress())
		}
		cfg.OpenGrokAuthHeader = ""
		err = askForLogin(out, cfg, httpClient, false, nil, func(entered string, working config.Config) error {
			header, resolved = entered, working
			return nil
		})
		return resolved, header, err
	}
	var problem *mcpserver.Error
	if !errors.As(err, &problem) {
		return resolved, "", err
	}

	if strings.Contains(problem.Message, detailsInLog) {
		_, _ = startupLog.WriteTo(logOutput)
		problem.Message = strings.Replace(problem.Message, detailsInLog, "the lines above have the details", 1)
	}
	return cfg, "", errors.New(problem.Message + " " + testSuggestion(problem))
}

// testSuggestion is for somebody who can try another address at once.
func testSuggestion(problem *mcpserver.Error) string {
	if problem.Code == mcpserver.CodeAPINotFound {
		return "Check the address: it must be that of the OpenGrok start page, such as https://opengrok.example.com/source. " +
			"If that is right, a sign-in page of a proxy may be in front of OpenGrok. " +
			"If the API has an address of its own, give that one, including /api/v1, and the start page with --web-base-url."
	}
	return strings.TrimSuffix(problem.Suggestion, retryWithoutRestart)
}

// inSetupTerms names the arguments of setup in a message written for a server,
// whose settings are environment variables.
func inSetupTerms(message string) string {
	return strings.NewReplacer(
		"the address in OPENGROK_MCP_BASE_URL", "the address",
		"OPENGROK_MCP_BASE_URL", "the address",
		"OPENGROK_MCP_WEB_BASE_URL", "--web-base-url",
		"OPENGROK_MCP_DEFAULT_PROJECT", "--default-project",
		"OPENGROK_MCP_CA_FILE", "--ca-file",
		"OPENGROK_MCP_ALLOW_LEGACY_TLS=true", "--allow-legacy-tls",
		"OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true", "--insecure-skip-tls-verify",
	).Replace(message)
}

// checkedFunctions describes the startup checks, which have the names of tools.
var checkedFunctions = map[string]string{
	"list_projects":             "the project list",
	"search_code":               "code search",
	"search_symbol_definitions": "symbol definitions",
	"search_symbol_references":  "symbol references",
	"get_file_context":          "reading files",
	"list_files":                "file lists and project overviews",
	"get_file_outline":          "file outlines",
	"get_file_history":          "file history",
	"server_side_sort":          "sorting",
}

// operationNames is for the words in checkedFunctions, because the names depend on the
// tool surface of the client.
const operationNames = "In a client, the resource opengrok://capabilities explains each and names the operations that are off.\n"

func report(out io.Writer, server config.SavedServer, cfg config.Config, path string, servers []config.SavedServer) {
	fmt.Fprintf(out, "Connected to OpenGrok at %s\n", cfg.APIAddress())
	if len(cfg.Projects) > 0 {
		fmt.Fprintf(out, "Projects (%d): %s\n", len(cfg.Projects), listProjects(cfg.Projects))
	} else {
		fmt.Fprintln(out, "Projects: OpenGrok did not list any, so project names could not be checked.")
	}

	if len(cfg.Capabilities.Refused) > 0 {
		if cfg.OpenGrokAuthHeader == "" {
			fmt.Fprintf(out, "\nOpenGrok refused some requests, so these are missing or limited without a login: %s.\n"+
				"If you have a login, run \"opengrok-go-mcp login %s\".\n"+operationNames, refusedFunctions(cfg), server.Name)
		} else {
			fmt.Fprintf(out, "\nOpenGrok refused this login, so these are missing or limited: %s.\n"+
				"Other functions can work even without a valid login. Check the login, and whether it has permission for these.\n"+operationNames, refusedFunctions(cfg))
		}
	}

	fmt.Fprintf(out, "\nSaved to %s:\n  name: %s\n  address: %s\n", path, server.Name, server.Address)
	if server.WebAddress != "" {
		fmt.Fprintf(out, "  web address: %s\n", server.WebAddress)
	}
	fmt.Fprintf(out, "  default project: %s\n", cmp.Or(server.DefaultProject, "none (choose one with --default-project)"))
	if server.CAFile != "" {
		fmt.Fprintf(out, "  certificates: %s\n", server.CAFile)
	}
	if server.AllowLegacyTLS {
		fmt.Fprintln(out, "  outdated TLS: allowed")
	}
	if server.InsecureSkipTLSVerify {
		fmt.Fprintln(out, "  certificate check: OFF")
	}

	if server.Login != "" {
		fmt.Fprintln(out, "  login: in the credential store of this computer")
	}

	fmt.Fprintln(out, "\nMCP servers that already use the saved settings notice the change with the next call; no restart is needed.\n"+
		"For another MCP client, add opengrok-go-mcp to it without OPENGROK_MCP_BASE_URL, and restart that client. With that variable, a client does not use the saved settings.")
	if len(servers) > 1 {
		fmt.Fprintf(out, "Saved servers: %s. Tell your agent which one to use, by its name.\n", config.ServerNames(servers))
	}
	if os.Getenv("OPENGROK_MCP_API_TOKEN") != "" {
		fmt.Fprintln(out, "OPENGROK_MCP_API_TOKEN is set here, but saved servers do not use it. It belongs to an address in OPENGROK_MCP_BASE_URL.")
	}
	if variable := proxyVariable(cfg.OpenGrokAPIBaseURL); variable != "" {
		fmt.Fprintf(out, "This connection uses the proxy in %s. Clients may not pass that variable to the server: "+
			"set it in the configuration of each client too.\n", variable)
	}
}

// proxyVariable names the variable whose proxy is used for address, or returns
// "" if none is. It does not return the proxy, whose address may hold a login.
func proxyVariable(address string) string {
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return ""
	}
	if proxy, err := http.ProxyFromEnvironment(request); err != nil || proxy == nil {
		return ""
	}
	return strings.ToUpper(request.URL.Scheme) + "_PROXY"
}

func listProjects(projects []string) string {
	if len(projects) <= maxListedProjects {
		return strings.Join(projects, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(projects[:maxListedProjects], ", "), len(projects)-maxListedProjects)
}
