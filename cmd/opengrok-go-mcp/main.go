// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// Set at link time by GoReleaser (-X main.version={{.Tag}}).
var version = "dev"

// buildVersion returns the release that "go run ...@version" and "go install"
// record in the binary, or "dev" for a local build without one.
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); version == "dev" && ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func main() {
	if err := run(); err != nil {
		log.Printf("opengrok-go-mcp: %v", err)
		os.Exit(1)
	}
}

func run() error {
	version = buildVersion()
	if len(os.Args) > 1 && os.Args[1] == "setup" {
		return setup(os.Args[2:], os.Stdout)
	}
	if len(os.Args) > 1 && os.Args[1] == "login" {
		return runLogin(os.Args[2:], os.Stdout)
	}

	if len(os.Args) > 1 && os.Args[1] == "servers" {
		return runServers(os.Args[2:], os.Stdout)
	}

	cfg := config.FromEnv()

	fs := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	showVersion := fs.Bool("version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: opengrok-go-mcp [flags]\n"+
			"       opengrok-go-mcp servers                   manage the saved OpenGrok servers on a local page\n"+
			"       opengrok-go-mcp setup <address> [flags]   test and save a connection; see setup --help\n"+
			"       opengrok-go-mcp login [name or address]   log in with the browser; see login --help\n\n")
		fs.PrintDefaults()
	}
	if err := cfg.RegisterFlags(fs); err != nil {
		return fmt.Errorf("register flags: %w", err)
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("parse flags: %w", err)
	}
	if *showVersion {
		fmt.Println("opengrok-go-mcp " + version)
		return nil
	}
	cfg.DropEnvReplacedBy(fs)
	if strings.TrimSpace(cfg.OpenGrokAPIBaseURL) == "" {
		return serveSaved(cfg)
	}
	if err := cfg.Validate(); err != nil {
		return reportInvalidConfig(cfg, err)
	}
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return reportInvalidConfig(cfg, err)
	}

	if err := initCursorSecret(cfg); err != nil {
		return err
	}

	mcpServer, userLogin := newServer(cfg, httpClient)
	if cfg.Transport == config.TransportStdio {
		return serveStdio(mcpServer)
	}

	var loginPage http.Handler
	if userLogin != nil {
		loginPage = userLogin.page
	}
	return serve(newHTTPServer(cfg.Listen, newHTTPHandler(cfg, mcpServer, loginPage), cfg.ReadTimeout, cfg.WriteTimeout))
}

// serveSaved serves the servers in the settings file.
func serveSaved(cfg config.Config) error {
	ignored := cfg.IgnoredForSaved()
	cfg = cfg.ForSaved()
	if err := cfg.ValidateShared(); err != nil {
		return reportInvalidConfig(cfg, err)
	}
	if err := initCursorSecret(cfg); err != nil {
		return err
	}
	log.Printf("startup config: OPENGROK_MCP_BASE_URL is not set, so the servers come from %s", cfg.SettingsFile)
	if len(ignored) > 0 {
		log.Printf("WARNING: not used, because it belongs to an address in OPENGROK_MCP_BASE_URL: %s", strings.Join(ignored, ", "))
	}
	if cfg.Transport == config.TransportStdio {
		server, _ := newSavedServers(cfg)
		return serveStdio(server)
	}
	// Whoever runs an HTTP server reads its exit, so it does not wait for a first server.
	servers, err := config.LoadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return fmt.Errorf("validate config: %w", config.ErrNoAddress)
	}
	server, loginPages := newSavedServers(cfg)
	return serve(newHTTPServer(cfg.Listen, newHTTPHandler(cfg, server, loginPages), cfg.ReadTimeout, cfg.WriteTimeout))
}

// newHTTPHandler returns the handler for HTTP mode. It includes the login page
// only if the user set an address for it.
func newHTTPHandler(cfg config.Config, mcpServer *mcp.Server, loginPage http.Handler) http.Handler {
	// HTTP mode has no inbound client auth, so origin verification is the only
	// thing standing between a browser page and tool execution (CVE-2026-33252).
	// The SDK stopped applying this by default in v1.6.0; set it explicitly.
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:             true,
		CrossOriginProtection: http.NewCrossOriginProtection(),
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", handler)
	if cfg.LoginPageURL != "" && loginPage != nil {
		mux.Handle("/login/", loginPage)
	}
	return mux
}

// reportInvalidConfig ends an HTTP server, because whoever runs it reads its
// exit. A stdio client hides that, so there the tools say what to correct.
func reportInvalidConfig(cfg config.Config, err error) error {
	err = fmt.Errorf("validate config: %w", err)
	if cfg.Transport != config.TransportStdio {
		return err
	}
	log.Printf("opengrok-go-mcp: %v", err)
	return serveStdio(newInvalidConfigServer(cfg, err))
}

// initCursorSecret resolves the cursor signing key. Over HTTP a cursor is an
// attacker-reachable blob, so an unset secret gets a process-local random key
// rather than no signing at all. Stdio cursors never leave the process, so an
// unset secret there stays a warning (and keeps cursors stable across restarts).
func initCursorSecret(cfg config.Config) error {
	cursor.Secret = cfg.CursorSecret
	if cursor.Secret != "" {
		return nil
	}
	if cfg.Transport == config.TransportStdio {
		log.Printf("WARNING: cursor signing disabled; set OPENGROK_MCP_CURSOR_SECRET for integrity")
		return nil
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("generate cursor signing key: %w", err)
	}
	cursor.Secret = hex.EncodeToString(key)
	log.Printf(
		"cursor signing enabled with a process-local key; " +
			"cursors are invalidated on restart. Set OPENGROK_MCP_CURSOR_SECRET to keep them valid across restarts and replicas.",
	)
	return nil
}

func newHTTPServer(
	addr string,
	handler http.Handler,
	readTimeout time.Duration,
	writeTimeout time.Duration,
) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
	}
}

func serve(server *http.Server) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		defer close(errCh)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err, ok := <-errCh:
		if !ok {
			return nil
		}
		return err
	case <-ctx.Done():
		stop()
	}

	shutdownTimeout := server.WriteTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = 10 * time.Second
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown server: %w", err)
	}

	if err, ok := <-errCh; ok {
		return err
	}
	return nil
}

type projectResolver interface {
	ListProjects(context.Context) ([]string, error)
	ScrapeProjects(context.Context) ([]string, error)
}

func resolveProjectAllowlist(
	ctx context.Context,
	cfg *config.Config,
	resolver projectResolver,
	logf func(string, ...any),
) error {
	if len(cfg.Projects) > 0 {
		cfg.ProjectSource = config.ProjectSourceConfigured
		logf("startup config: project source=%s count=%d", cfg.ProjectSource, len(cfg.Projects))
		return validateDefaultProjectAfterDiscovery(cfg)
	}

	apiProjects, apiErr := resolver.ListProjects(ctx)
	if apiErr == nil && len(apiProjects) > 0 {
		cfg.Projects = apiProjects
		cfg.ProjectSource = config.ProjectSourceAPI
		logf("startup config: project source=%s count=%d", cfg.ProjectSource, len(cfg.Projects))
		return validateDefaultProjectAfterDiscovery(cfg)
	}

	if apiErr == nil && len(apiProjects) == 0 {
		logf("startup config: projects API returned empty list")
	} else if apiErr != nil {
		logf("startup config: projects API unavailable: %v", apiErr)
		if refused(apiErr) {
			cfg.Capabilities.Refused = []string{"list_projects"}
		}
	}
	if opengrok.IsAuthRejection(apiErr) {
		// Web-UI discovery would only resend the rejected credentials.
		cfg.Projects = nil
		cfg.ProjectSource = config.ProjectSourceNone
		logf("startup config: project source=%s count=0 (credentials rejected; web-UI discovery skipped)", cfg.ProjectSource)
		return validateDefaultProjectAfterDiscovery(cfg)
	}

	if !cfg.ProjectScrapeEnabled {
		if apiErr != nil || len(apiProjects) == 0 {
			logf("startup config: web-UI project discovery disabled (OPENGROK_MCP_DISABLE_PROJECT_SCRAPE)")
		}
		cfg.Projects = nil
		cfg.ProjectSource = config.ProjectSourceNone
		logf("startup config: project source=%s count=0", cfg.ProjectSource)
		return validateDefaultProjectAfterDiscovery(cfg)
	}

	logf("startup config: web-UI project discovery enabled; fetching landing page")
	scraped, scrapeErr := resolver.ScrapeProjects(ctx)
	if scrapeErr != nil {
		logf("startup config: web-UI project scrape failed: %v", scrapeErr)
		if refused(scrapeErr) {
			cfg.Capabilities.Refused = []string{"list_projects"}
		}
		cfg.Projects = nil
		cfg.ProjectSource = config.ProjectSourceNone
		logf("startup config: project source=%s count=0", cfg.ProjectSource)
		return validateDefaultProjectAfterDiscovery(cfg)
	}
	if len(scraped) == 0 {
		logf("startup config: web-UI project scrape returned no projects")
		cfg.Projects = nil
		cfg.ProjectSource = config.ProjectSourceNone
		logf("startup config: project source=%s count=0", cfg.ProjectSource)
		return validateDefaultProjectAfterDiscovery(cfg)
	}

	if apiErr == nil && len(apiProjects) == 0 {
		logf(
			"startup config: projects API returned empty list but web-UI scrape found %d projects; using scraped list",
			len(scraped),
		)
	}

	cfg.Projects = scraped
	cfg.Capabilities.Refused = nil // nothing is missing
	cfg.ProjectSource = config.ProjectSourceScraped
	logf(
		"startup config: project source=%s count=%d (web-UI discovery; best-effort project list)",
		cfg.ProjectSource,
		len(cfg.Projects),
	)
	return validateDefaultProjectAfterDiscovery(cfg)
}

func validateDefaultProjectAfterDiscovery(cfg *config.Config) error {
	switch len(cfg.Projects) {
	case 0:
		return nil
	case 1:
		cfg.DefaultProject = cfg.Projects[0]
		return nil
	default:
		if cfg.DefaultProject == "" {
			return nil
		}
		for _, project := range cfg.Projects {
			if project == cfg.DefaultProject {
				return nil
			}
		}
		return fmt.Errorf(
			"validate config: OPENGROK_MCP_DEFAULT_PROJECT %q is not in the resolved OpenGrok project allowlist",
			cfg.DefaultProject,
		)
	}
}

type capabilityChecker interface {
	ListProjects(context.Context) ([]string, error)
	ListFiles(context.Context, string, string) ([]opengrok.FileEntry, error)
	Search(context.Context, opengrok.SearchRequest) (opengrok.SearchResult, error)
	FileContent(context.Context, string, string) (string, error)
	FileDefinitions(context.Context, string, string) ([]opengrok.Definition, error)
	History(context.Context, string, string, int, int, bool) (opengrok.History, error)
}

// probeLog logs the startup checks and keeps the names of those that OpenGrok refused.
type probeLog struct {
	logf    func(string, ...any)
	refused []string
}

func (p *probeLog) failed(name string, err error, anyAuthedProbeSucceeded bool) {
	logCapability(p.logf, name, false, formatProbeFailure(err, anyAuthedProbeSucceeded))
	if refused(err) {
		p.refused = append(p.refused, name)
	}
}

func refused(err error) bool {
	var status *opengrok.StatusError
	return opengrok.IsAuthRejection(err) || errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden)
}

func detectCapabilities(
	ctx context.Context,
	backend capabilityChecker,
	cfg config.Config,
	logf func(string, ...any),
) (config.Capabilities, error) {
	var caps config.Capabilities
	probes := &probeLog{logf: logf, refused: cfg.Capabilities.Refused}
	caps.ListProjects = true
	caps.Memory = cfg.Capabilities.Memory
	switch cfg.ProjectSource {
	case config.ProjectSourceConfigured:
		logCapability(logf, "list_projects", true, "using operator-configured projects")
	case config.ProjectSourceScraped:
		logCapability(logf, "list_projects", true, "using web-UI discovery snapshot")
	case config.ProjectSourceNone:
		logCapability(logf, "list_projects", true, "falling back to default project")
	default:
		logCapability(logf, "list_projects", true, "")
	}

	// A successful /projects/indexed call (source=api) is itself a probe success, so
	// seed the flag — a later 401 then classifies as endpoint_refused rather than
	// unauthorized (R5 / FR-016). It does not prove that the login was accepted,
	// because OpenGrok may answer without one.
	anyAuthedProbeSucceeded := cfg.ProjectSource == config.ProjectSourceAPI
	probeProjects := capabilityProbeProjects(cfg)
	var searchErr error
	caps.SearchCode, searchErr = probeSearchCapability(
		ctx,
		backend,
		opengrok.ModeFullText,
		"test",
		probeProjects,
		probes,
		"search_code",
		&anyAuthedProbeSucceeded,
	)
	caps.SearchSymbolDefinitions, _ = probeSearchCapability(
		ctx,
		backend,
		opengrok.ModeDefinition,
		"test",
		probeProjects,
		probes,
		"search_symbol_definitions",
		&anyAuthedProbeSucceeded,
	)
	caps.SearchSymbolReferences, _ = probeSearchCapability(
		ctx,
		backend,
		opengrok.ModeReference,
		"test",
		probeProjects,
		probes,
		"search_symbol_references",
		&anyAuthedProbeSucceeded,
	)

	// Rejected credentials on these requests must not stop the tools that work.
	optional := opengrok.BackgroundRead(ctx)
	probeFile := findProbeFile(optional, backend, cfg, probeProjects)
	caps.GetFileContext = probeFileCapability(optional, backend, cfg, probes, anyAuthedProbeSucceeded)
	caps.ListFiles = probeFileListCapability(optional, backend, cfg, probes, anyAuthedProbeSucceeded)
	caps.ListSymbols = caps.SearchSymbolDefinitions
	if caps.ListSymbols {
		logCapability(logf, "list_symbols", true, "enabled via search_symbol_definitions")
	}

	caps.FileOutline = probeFileEndpoint(probes, "get_file_outline", probeFile, anyAuthedProbeSucceeded, func(project, path string) error {
		_, err := backend.FileDefinitions(optional, project, path)
		return err
	})
	caps.FileHistory = probeFileEndpoint(probes, "get_file_history", probeFile, anyAuthedProbeSucceeded, func(project, path string) error {
		_, err := backend.History(optional, project, path, 0, 1, false)
		return err
	})

	caps.ServerSideSort = probeSortCapability(ctx, backend, probeProjects, probes, anyAuthedProbeSucceeded)

	caps.Refused = probes.refused
	if !caps.SearchCode && !caps.SearchSymbolDefinitions && !caps.SearchSymbolReferences {
		return caps, fmt.Errorf("check OpenGrok access: no search capabilities are available: %w", searchErr)
	}
	return caps, nil
}

// authRejectionReporter exposes the client's credential rejection, if any.
type authRejectionReporter interface {
	AuthRejection() *opengrok.AuthRejectedError
}

// probeCapabilities runs the startup capability probes unless OpenGrok has
// rejected the configured credentials, before or during probing. Then the
// server stays up instead of exiting — an exit makes MCP clients restart it,
// and every restart is another failed login — with the tools registered so
// each call returns AUTH_REJECTED and the agent can tell the user what to fix.
func probeCapabilities(
	ctx context.Context,
	backend capabilityChecker,
	auth authRejectionReporter,
	cfg config.Config,
	logf func(string, ...any),
) (config.Capabilities, error) {
	if auth.AuthRejection() == nil {
		caps, err := detectCapabilities(ctx, backend, cfg, logf)
		if auth.AuthRejection() == nil {
			return caps, err
		}
	}
	logf("startup config: %v. Tools stay registered and return AUTH_REJECTED until the token is fixed "+
		"(or the password is reset to match it) and the server is restarted.", auth.AuthRejection())
	return authRejectedCapabilities(cfg), nil
}

// authRejectedCapabilities registers the search and read tools without
// probing; with the credentials rejected, every call fails with AUTH_REJECTED
// until restart, when capabilities are probed again.
func authRejectedCapabilities(cfg config.Config) config.Capabilities {
	return config.Capabilities{
		ListProjects:            true,
		SearchCode:              true,
		SearchSymbolDefinitions: true,
		SearchSymbolReferences:  true,
		GetFileContext:          true,
		ListSymbols:             true,
		FileHistory:             true,
		FileOutline:             true,
		Memory:                  cfg.Capabilities.Memory,
	}
}

func capabilityProbeProjects(cfg config.Config) []string {
	switch {
	case len(cfg.Projects) > 0:
		return []string{cfg.Projects[0]}
	case cfg.DefaultProject != "":
		return []string{cfg.DefaultProject}
	default:
		return []string{}
	}
}

func probeSearchCapability(
	ctx context.Context,
	backend capabilityChecker,
	mode opengrok.Mode,
	query string,
	projects []string,
	probes *probeLog,
	name string,
	anyAuthedProbeSucceeded *bool,
) (bool, error) {
	_, err := backend.Search(ctx, opengrok.SearchRequest{
		Projects: projects,
		Query:    query,
		Mode:     mode,
		Limit:    1,
		Offset:   0,
	})
	if err != nil {
		probes.failed(name, err, *anyAuthedProbeSucceeded)
		return false, err
	}

	*anyAuthedProbeSucceeded = true
	logCapability(probes.logf, name, true, "")
	return true, nil
}

// probeSortCapability reports whether OpenGrok sorts. Versions before 1.14.5
// ignore the parameter without an error, so only a changed order proves it. An
// index with too few matches to tell counts as unsupported.
func probeSortCapability(
	ctx context.Context,
	backend capabilityChecker,
	projects []string,
	probes *probeLog,
	anyAuthedProbeSucceeded bool,
) bool {
	var unsorted []opengrok.Hit
	for _, sort := range []string{"", opengrok.SortByPath, opengrok.SortByDate} {
		result, err := backend.Search(ctx, opengrok.SearchRequest{
			Projects: projects,
			Query:    "test",
			Mode:     opengrok.ModeFullText,
			Limit:    5,
			Offset:   0,
			Sort:     sort,
		})
		if err != nil {
			if sort == "" {
				logCapability(probes.logf, "server_side_sort", false, "not checked, because a search without sorting failed")
				return false
			}
			probes.failed("server_side_sort", err, anyAuthedProbeSucceeded)
			return false
		}
		if sort == "" {
			unsorted = result.Hits
			continue
		}
		sameFile := func(a, b opengrok.Hit) bool { return a.Project == b.Project && a.FilePath == b.FilePath }
		if !slices.EqualFunc(unsorted, result.Hits, sameFile) {
			logCapability(probes.logf, "server_side_sort", true, "")
			return true
		}
	}

	logCapability(probes.logf, "server_side_sort", false, "sorting did not change the order of a test search")
	return false
}

func probeFileCapability(
	ctx context.Context,
	backend capabilityChecker,
	cfg config.Config,
	probes *probeLog,
	anyAuthedProbeSucceeded bool,
) bool {
	probeFile := cfg.ProbeFile
	if probeFile == "" {
		if cfg.OpenGrokWebBaseURL != "" {
			logCapability(probes.logf, "get_file_context", true, "raw web fallback configured without probe file")
			return true
		}
		logCapability(probes.logf, "get_file_context", false, "OPENGROK_MCP_PROBE_FILE and OPENGROK_MCP_WEB_BASE_URL are not configured")
		return false
	}

	project, filePath, ok := strings.Cut(strings.Trim(probeFile, "/"), "/")
	if !ok || project == "" || filePath == "" {
		logCapability(probes.logf, "get_file_context", false, "OPENGROK_MCP_PROBE_FILE must be project/path")
		return false
	}
	if _, err := backend.FileContent(ctx, project, filePath); err != nil {
		probes.failed("get_file_context", err, anyAuthedProbeSucceeded)
		return false
	}

	logCapability(probes.logf, "get_file_context", true, "")
	return true
}

// findProbeFile returns project/path of an indexed file: the configured one, or
// one that a search returns. It is empty if there is none.
func findProbeFile(ctx context.Context, backend capabilityChecker, cfg config.Config, projects []string) string {
	if file := strings.Trim(cfg.ProbeFile, "/"); file != "" {
		return file
	}
	result, err := backend.Search(ctx, opengrok.SearchRequest{Projects: projects, Query: "*", Mode: opengrok.ModeDefinition, Limit: 1})
	if err != nil || len(result.Hits) == 0 || result.Hits[0].Project == "" || result.Hits[0].AttributionUncertain {
		return ""
	}
	return result.Hits[0].Project + "/" + result.Hits[0].FilePath
}

// probeFileEndpoint checks an endpoint that needs the path of a file. Without a
// file to ask for it stays enabled, and a call reports what is wrong.
func probeFileEndpoint(
	probes *probeLog,
	name string,
	probeFile string,
	anyAuthedProbeSucceeded bool,
	request func(project, path string) error,
) bool {
	project, path, ok := strings.Cut(probeFile, "/")
	if !ok || project == "" || path == "" {
		logCapability(probes.logf, name, true, "not checked, because no indexed file is known")
		return true
	}
	if err := request(project, path); err != nil {
		probes.failed(name, err, anyAuthedProbeSucceeded)
		return false
	}
	logCapability(probes.logf, name, true, "")
	return true
}

func probeFileListCapability(
	ctx context.Context,
	backend capabilityChecker,
	cfg config.Config,
	probes *probeLog,
	anyAuthedProbeSucceeded bool,
) bool {
	probeProjects := capabilityProbeProjects(cfg)
	var project string
	if len(probeProjects) > 0 {
		project = probeProjects[0]
	} else {
		project = cfg.DefaultProject
	}
	if project == "" {
		logCapability(probes.logf, "list_files", false, "no project configured for probe")
		return false
	}

	if _, err := backend.ListFiles(ctx, project, ""); err != nil {
		probes.failed("list_files", err, anyAuthedProbeSucceeded)
		return false
	}

	logCapability(probes.logf, "list_files", true, "")
	return true
}

func logCapability(logf func(string, ...any), name string, enabled bool, reason string) {
	if reason == "" {
		logf("opengrok capability %s: enabled", name)
		return
	}
	if enabled {
		logf("opengrok capability %s: enabled: %s", name, reason)
		return
	}
	logf("opengrok capability %s: disabled: %s", name, reason)
}

func classifyProbeError(err error, anyAuthedProbeSucceeded bool) (string, []string) {
	if opengrok.IsAuthRejection(err) {
		return "credentials_rejected", nil
	}

	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) && len(certErr.UnverifiedCertificates) > 0 {
		return "tls_mismatch", certErr.UnverifiedCertificates[0].DNSNames
	}

	var statusErr *opengrok.StatusError
	if errors.As(err, &statusErr) {
		switch {
		case statusErr.Code == http.StatusUnauthorized || statusErr.Code == http.StatusForbidden:
			if anyAuthedProbeSucceeded {
				return "endpoint_refused", nil
			}
			return "unauthorized", nil
		case statusErr.Code >= 400 && statusErr.Code < 500:
			return "feature_unsupported", nil
		}
	}

	return "transport_error", nil
}

func formatProbeFailure(err error, anyAuthedProbeSucceeded bool) string {
	category, certSANs := classifyProbeError(err, anyAuthedProbeSucceeded)
	if category == "tls_mismatch" && len(certSANs) > 0 {
		return fmt.Sprintf(
			"classification=%s cert_valid_for=%s: %s",
			category,
			strings.Join(certSANs, ", "),
			err.Error(),
		)
	}
	return fmt.Sprintf("classification=%s: %s", category, err.Error())
}

func opengrokOptions(cfg config.Config) []opengrok.Option {
	options := []opengrok.Option{}
	if cfg.DefaultProject != "" {
		options = append(options, opengrok.WithDefaultProject(cfg.DefaultProject))
	}
	if cfg.OpenGrokAuthHeader != "" {
		options = append(options, opengrok.WithAuthorizationHeader(cfg.OpenGrokAuthHeader))
	}
	if cfg.OpenGrokWebBaseURL != "" {
		options = append(options, opengrok.WithWebBaseURL(cfg.OpenGrokWebBaseURL))
	}
	if cfg.Debug {
		options = append(options, opengrok.WithDebug(true))
	}
	options = append(options, opengrok.WithRetryPolicy(opengrok.RetryPolicy{
		MaxAttempts: cfg.RetryMaxAttempts,
		BaseDelay:   cfg.RetryBaseDelay,
	}))

	return options
}

func logStartupDiagnostics(cfg config.Config, cacheStats string) {
	// Derived values
	derivedWebURL := strings.TrimSuffix(strings.TrimRight(cfg.OpenGrokAPIBaseURL, "/"), "/api/v1")
	if derivedWebURL == cfg.OpenGrokWebBaseURL && os.Getenv("OPENGROK_MCP_WEB_BASE_URL") == "" {
		log.Printf("startup config: web URL=%s (derived from API URL)", cfg.OpenGrokWebBaseURL)
	} else {
		log.Printf("startup config: web URL=%s", cfg.OpenGrokWebBaseURL)
	}

	if len(cfg.Projects) == 1 && cfg.DefaultProject == cfg.Projects[0] && os.Getenv("OPENGROK_MCP_DEFAULT_PROJECT") == "" {
		log.Printf("startup config: default project=%s (derived from single project list)", cfg.DefaultProject)
	} else {
		log.Printf("startup config: default project=%s", cfg.DefaultProject)
	}

	if cfg.ProjectScrapeEnabled {
		log.Printf("startup config: project scrape=default-on")
	} else {
		log.Printf("startup config: project scrape=disabled")
	}

	if cfg.Saved != nil {
		log.Printf("startup config: server=%s settings file=%s", cfg.Saved.Name(), cfg.SettingsFile)
	}

	// Explicit overrides
	if len(cfg.AppliedEnv) > 0 {
		log.Printf("startup config: explicit overrides: %s", strings.Join(cfg.AppliedEnv, ", "))
	}

	// Enabled capabilities
	log.Printf("startup config: capabilities list_projects=%t search_code=%t search_symbol_definitions=%t search_symbol_references=%t get_file_context=%t list_symbols=%t list_files=%t get_file_history=%t get_file_outline=%t server_side_sort=%t memory=%t",
		cfg.Capabilities.ListProjects, cfg.Capabilities.SearchCode, cfg.Capabilities.SearchSymbolDefinitions,
		cfg.Capabilities.SearchSymbolReferences, cfg.Capabilities.GetFileContext, cfg.Capabilities.ListSymbols,
		cfg.Capabilities.ListFiles, cfg.Capabilities.FileHistory, cfg.Capabilities.FileOutline, cfg.Capabilities.ServerSideSort, cfg.Capabilities.Memory)

	// Tool surface
	log.Printf("startup config: tool surface=%s", cfg.ToolSurface)

	// Retry policy
	log.Printf("startup config: retry policy max_attempts=%d base_delay=%s", cfg.RetryMaxAttempts, cfg.RetryBaseDelay)

	log.Printf("startup config: diagnostics=%t", cfg.Diagnostics)

	// Expansion budgets
	log.Printf("startup config: expansion budgets max_expanded_results=%d max_expanded_files=%d context_before=%d context_after=%d",
		cfg.MaxExpandedResults, cfg.MaxExpandedFiles, cfg.ContextBefore, cfg.ContextAfter)

	log.Printf("startup config: cache%s", cacheStats)
}
