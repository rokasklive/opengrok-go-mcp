// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	TransportStdio = "stdio"
	TransportHTTP  = "http"
)

const (
	ToolSurfaceFull    = "full"
	ToolSurfaceCompact = "compact"
	ToolSurfaceGateway = "gateway"
)

const (
	ContextBudgetMinimal = "minimal"
	ContextBudgetDefault = "default"
	ContextBudgetMaximal = "maximal"
)

const (
	ProjectSourceConfigured = "configured"
	ProjectSourceAPI        = "api"
	ProjectSourceScraped    = "scraped"
	ProjectSourceNone       = "none"
)

type Capabilities struct {
	ListProjects            bool
	SearchCode              bool
	SearchSymbolDefinitions bool
	SearchSymbolReferences  bool
	GetFileContext          bool
	ListSymbols             bool
	ListFiles               bool
	FileOutline             bool
	FileHistory             bool
	ServerSideSort          bool
	Memory                  bool
	// Refused has the startup checks, by their name in the log, that OpenGrok answered
	// with 401 or 403. Others can still work, with the same login or without one.
	Refused []string
}

type BudgetValues struct {
	ContextBefore      int
	ContextAfter       int
	MaxExpandedResults int
	MaxExpandedFiles   int
}

type BudgetTiers struct {
	Minimal BudgetValues
	Default BudgetValues
	Maximal BudgetValues
}

type Config struct {
	Transport               string
	ToolSurface             string
	Debug                   bool
	Diagnostics             bool
	Listen                  string
	OpenGrokAPIBaseURL      string
	OpenGrokWebBaseURL      string
	OpenGrokAuthHeader      string
	LoginPageURL            string // address of this server for the login page, if other computers may use it
	Projects                []string
	ProjectSource           string
	ProjectScrapeEnabled    bool
	ProbeFile               string
	DefaultProject          string
	ProjectRequired         bool
	Capabilities            Capabilities
	CapabilityReport        CapabilityReport
	AgentProfile            string
	PageSizeDefault         int
	PageSizeMax             int
	MaxLineLength           int // characters
	MaxReplyBytes           int
	IncludeLinksDefault     bool
	EnableRawLinks          bool
	ReadTimeout             time.Duration
	WriteTimeout            time.Duration
	LogLevel                string
	InsecureSkipTLSVerify   bool
	CAFile                  string
	AllowLegacyTLS          bool
	AutoExpandContext       bool
	ContextBefore           int
	ContextAfter            int
	MaxExpandedResults      int
	MaxExpandedFiles        int
	ContextFetchConcurrency int
	RetryMaxAttempts        int
	RetryBaseDelay          time.Duration
	CursorSecret            string
	CacheEnabled            bool
	CacheTTL                time.Duration
	CacheMaxSize            int
	BudgetTiers             BudgetTiers
	Saved                   *Saved   // nil if the address comes from a variable or flag
	SettingsFile            string   // path of the settings file, if the address comes from it
	AppliedEnv              []string // names of the environment variables in effect
	invalidEnv              []string // problems for Validate to report
}

func Default() Config {
	return Config{
		Transport:            TransportStdio,
		ToolSurface:          ToolSurfaceCompact,
		Listen:               "127.0.0.1:8765",
		ProjectRequired:      true,
		ProjectScrapeEnabled: true,
		Capabilities: Capabilities{
			ListProjects:            true,
			SearchCode:              true,
			SearchSymbolDefinitions: true,
			SearchSymbolReferences:  true,
			GetFileContext:          true,
			Memory:                  true,
		},
		PageSizeDefault:         20,
		PageSizeMax:             100,
		MaxLineLength:           2000,
		MaxReplyBytes:           500_000,
		IncludeLinksDefault:     true,
		EnableRawLinks:          true,
		ReadTimeout:             10 * time.Second,
		WriteTimeout:            10 * time.Second,
		LogLevel:                "info",
		AutoExpandContext:       true,
		ContextBefore:           5,
		ContextAfter:            10,
		MaxExpandedResults:      10,
		MaxExpandedFiles:        5,
		ContextFetchConcurrency: 3,
		RetryMaxAttempts:        2,
		RetryBaseDelay:          200 * time.Millisecond,
		CacheEnabled:            false,
		CacheTTL:                5 * time.Minute,
		CacheMaxSize:            1000,
		BudgetTiers: BudgetTiers{
			Minimal: BudgetValues{
				ContextBefore:      2,
				ContextAfter:       3,
				MaxExpandedResults: 3,
				MaxExpandedFiles:   2,
			},
			Default: BudgetValues{
				ContextBefore:      5,
				ContextAfter:       10,
				MaxExpandedResults: 10,
				MaxExpandedFiles:   5,
			},
			Maximal: BudgetValues{
				ContextBefore:      15,
				ContextAfter:       30,
				MaxExpandedResults: 25,
				MaxExpandedFiles:   10,
			},
		},
	}
}

// FromEnv returns the defaults with the environment's settings applied.
// Validate reports the invalid ones.
func FromEnv() Config {
	cfg := Default()
	var env envReader

	env.text(&cfg.Listen, "OPENGROK_MCP_LISTEN")
	env.text(&cfg.LoginPageURL, "OPENGROK_MCP_LOGIN_PAGE_URL")
	env.text(&cfg.Transport, "OPENGROK_MCP_TRANSPORT")
	cfg.Transport = strings.ToLower(cfg.Transport)
	env.text(&cfg.ToolSurface, "OPENGROK_MCP_TOOL_SURFACE")
	cfg.ToolSurface = strings.ToLower(cfg.ToolSurface)
	env.text(&cfg.AgentProfile, "OPENGROK_MCP_AGENT_PROFILE")
	cfg.AgentProfile = strings.TrimSpace(cfg.AgentProfile)
	env.boolean(&cfg.Capabilities.Memory, "OPENGROK_MCP_MEMORY_ENABLED")
	env.text(&cfg.OpenGrokAPIBaseURL, "OPENGROK_MCP_BASE_URL")
	env.text(&cfg.OpenGrokWebBaseURL, "OPENGROK_MCP_WEB_BASE_URL")
	var projects string
	if env.text(&projects, "OPENGROK_MCP_PROJECTS") {
		cfg.Projects = splitCSV(projects)
	}
	env.text(&cfg.ProbeFile, "OPENGROK_MCP_PROBE_FILE")
	env.text(&cfg.DefaultProject, "OPENGROK_MCP_DEFAULT_PROJECT")
	env.text(&cfg.LogLevel, "OPENGROK_MCP_LOG_LEVEL")
	env.boolean(&cfg.ProjectRequired, "OPENGROK_MCP_PROJECT_REQUIRED")
	env.boolean(&cfg.Diagnostics, "OPENGROK_MCP_DIAGNOSTICS")
	env.boolean(&cfg.InsecureSkipTLSVerify, "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY")
	env.text(&cfg.CAFile, "OPENGROK_MCP_CA_FILE")
	env.boolean(&cfg.AllowLegacyTLS, "OPENGROK_MCP_ALLOW_LEGACY_TLS")
	var disableScrape bool
	if env.boolean(&disableScrape, "OPENGROK_MCP_DISABLE_PROJECT_SCRAPE") {
		cfg.ProjectScrapeEnabled = !disableScrape
	} else {
		env.boolean(&cfg.ProjectScrapeEnabled, "OPENGROK_MCP_PROJECT_SCRAPE")
	}
	env.boolean(&cfg.AutoExpandContext, "OPENGROK_MCP_AUTO_EXPAND_CONTEXT")
	env.number(&cfg.ContextBefore, "OPENGROK_MCP_CONTEXT_BEFORE", 0)
	env.number(&cfg.ContextAfter, "OPENGROK_MCP_CONTEXT_AFTER", 0)
	env.number(&cfg.MaxExpandedResults, "OPENGROK_MCP_MAX_EXPANDED_RESULTS", 0)
	env.number(&cfg.MaxExpandedFiles, "OPENGROK_MCP_MAX_EXPANDED_FILES", 0)
	env.number(&cfg.MaxLineLength, "OPENGROK_MCP_MAX_LINE_LENGTH", 500)
	env.number(&cfg.MaxReplyBytes, "OPENGROK_MCP_MAX_REPLY_BYTES", 50_000)
	env.number(&cfg.ContextFetchConcurrency, "OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY", 1)
	env.number(&cfg.RetryMaxAttempts, "OPENGROK_MCP_RETRY_MAX_ATTEMPTS", 1)
	env.duration(&cfg.RetryBaseDelay, "OPENGROK_MCP_RETRY_BASE_DELAY")
	env.text(&cfg.CursorSecret, "OPENGROK_MCP_CURSOR_SECRET")
	env.boolean(&cfg.CacheEnabled, "OPENGROK_MCP_CACHE_ENABLED")
	env.duration(&cfg.CacheTTL, "OPENGROK_MCP_CACHE_TTL")
	env.number(&cfg.CacheMaxSize, "OPENGROK_MCP_CACHE_MAX_SIZE", 1)
	for tier, budget := range map[string]*BudgetValues{
		"MINIMAL": &cfg.BudgetTiers.Minimal,
		"DEFAULT": &cfg.BudgetTiers.Default,
		"MAXIMAL": &cfg.BudgetTiers.Maximal,
	} {
		env.number(&budget.ContextBefore, "OPENGROK_MCP_BUDGET_"+tier+"_BEFORE", 0)
		env.number(&budget.ContextAfter, "OPENGROK_MCP_BUDGET_"+tier+"_AFTER", 0)
		env.number(&budget.MaxExpandedResults, "OPENGROK_MCP_BUDGET_"+tier+"_RESULTS", 0)
		env.number(&budget.MaxExpandedFiles, "OPENGROK_MCP_BUDGET_"+tier+"_FILES", 0)
	}
	cfg.invalidEnv = env.invalid

	// Other programs use DEBUG too, with values of their own, so one that is
	// invalid here must not stop the server.
	env.invalid = nil
	env.boolean(&cfg.Debug, "DEBUG")
	for _, problem := range env.invalid {
		log.Printf("WARNING: %s to have an effect on this server; it is ignored", problem)
	}

	slices.Sort(env.applied)
	slices.Sort(cfg.invalidEnv)
	cfg.AppliedEnv = env.applied
	return cfg
}

func (c *Config) RegisterFlags(fs *flag.FlagSet) error {
	if fs == nil {
		return errors.New("flag set is nil")
	}
	fs.StringVar(&c.Listen, "listen", c.Listen, "address for the MCP server to listen on")
	fs.StringVar(&c.Transport, "transport", c.Transport, "MCP transport: stdio or http")
	fs.StringVar(&c.OpenGrokAPIBaseURL, "base-url", c.OpenGrokAPIBaseURL, "OpenGrok address, with or without /api/v1")
	fs.StringVar(&c.OpenGrokWebBaseURL, "web-base-url", c.OpenGrokWebBaseURL, "OpenGrok web base URL")
	fs.StringVar(&c.DefaultProject, "default-project", c.DefaultProject, "default OpenGrok project")
	fs.BoolVar(&c.ProjectRequired, "project-required", c.ProjectRequired, "require project parameter")
	fs.DurationVar(&c.ReadTimeout, "read-timeout", c.ReadTimeout, "server read timeout")
	fs.DurationVar(&c.WriteTimeout, "write-timeout", c.WriteTimeout, "server write timeout")
	fs.StringVar(&c.LogLevel, "log-level", c.LogLevel, "log level")

	// Usage output prints the defaults before Validate can refuse a login.
	fs.Lookup("base-url").DefValue = ""
	fs.Lookup("web-base-url").DefValue = ""
	return nil
}

// DropEnvReplacedBy forgets the variables that a given flag replaces, so that
// they are neither listed as applied nor reported as invalid.
func (c *Config) DropEnvReplacedBy(fs *flag.FlagSet) {
	fs.Visit(func(f *flag.Flag) {
		name := "OPENGROK_MCP_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
		c.AppliedEnv = slices.DeleteFunc(c.AppliedEnv, func(env string) bool { return env == name })
		c.invalidEnv = slices.DeleteFunc(c.invalidEnv, func(problem string) bool {
			return strings.HasPrefix(problem, name+" ")
		})
	})
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			values = append(values, part)
		}
	}
	return values
}

const apiPath = "/api/v1"

// splitBaseURL returns the web and API addresses for an address copied from a
// browser or from the API documentation.
func splitBaseURL(address string) (web, api string) {
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		address = address[:end]
	}
	web = strings.TrimSuffix(strings.TrimRight(address, "/"), apiPath)
	web = strings.TrimRight(web, "/")
	return web, web + apiPath
}

// APIAddress returns the OpenGrok API address for messages, without a login or
// query. If the path may contain a mistyped login, it returns only the host.
func (c Config) APIAddress() string { return addressForMessages(c.OpenGrokAPIBaseURL) }

// WebAddress is like APIAddress, for the web UI.
func (c Config) WebAddress() string { return addressForMessages(c.OpenGrokWebBaseURL) }

func addressForMessages(value string) string {
	address, err := url.Parse(value)
	if err != nil {
		return ""
	}
	if strings.Contains(address.Path, "@") {
		return address.Host
	}
	address.User, address.RawQuery, address.Fragment = nil, "", ""
	return address.String()
}

func (c *Config) applyDerivedDefaults() {
	if c.OpenGrokWebBaseURL == "" {
		c.OpenGrokWebBaseURL, c.OpenGrokAPIBaseURL = splitBaseURL(c.OpenGrokAPIBaseURL)
	}
	if c.DefaultProject == "" && len(c.Projects) == 1 {
		c.DefaultProject = c.Projects[0]
	}
}

// ValidateShared checks the settings that do not belong to one address.
func (c *Config) ValidateShared() error {
	if err := c.validateGeneral(); err != nil {
		return err
	}
	return c.validateLimits()
}

func (c *Config) Validate() error {
	if err := c.validateGeneral(); err != nil {
		return err
	}
	c.OpenGrokAPIBaseURL = strings.TrimSpace(c.OpenGrokAPIBaseURL)
	c.OpenGrokWebBaseURL = strings.TrimSpace(c.OpenGrokWebBaseURL)
	if c.OpenGrokAPIBaseURL == "" {
		return ErrNoAddress
	}
	if err := rejectURLLogin(c); err != nil {
		return err
	}
	if err := validateHTTPURL("OPENGROK_MCP_BASE_URL", c.OpenGrokAPIBaseURL); err != nil {
		return err
	}
	c.applyDerivedDefaults()
	if c.Saved == nil {
		if err := applyAuthFromEnv(c); err != nil {
			return err
		}
	}
	if err := validateHTTPURL("OPENGROK_MCP_WEB_BASE_URL", c.OpenGrokWebBaseURL); err != nil {
		return err
	}
	return c.validateLimits()
}

// ErrNoAddress means that there is no OpenGrok to connect to.
var ErrNoAddress = errors.New("OPENGROK_MCP_BASE_URL is not set; it must be the address of OpenGrok (such as https://opengrok.example.com/source). The command \"opengrok-go-mcp setup <address>\" can save it for all clients instead")

func (c *Config) validateGeneral() error {
	c.Transport = strings.ToLower(c.Transport)
	switch c.Transport {
	case TransportStdio:
	case TransportHTTP:
		if c.Listen == "" {
			return errors.New("listen address is required")
		}
	default:
		return fmt.Errorf("unsupported transport %q", c.Transport)
	}
	c.ToolSurface = strings.ToLower(c.ToolSurface)
	switch c.ToolSurface {
	case ToolSurfaceFull, ToolSurfaceCompact, ToolSurfaceGateway:
	default:
		return fmt.Errorf("OPENGROK_MCP_TOOL_SURFACE must be compact, full or gateway, not %q", c.ToolSurface)
	}
	if c.AgentProfile == "" {
		c.AgentProfile = AgentProfileEconomy
	} else {
		profile, err := NormalizeAgentProfile(c.AgentProfile)
		if err != nil {
			return err
		}
		c.AgentProfile = profile
	}
	if len(c.invalidEnv) > 0 {
		return errors.New(strings.Join(c.invalidEnv, "; "))
	}
	return nil
}

func (c *Config) validateLimits() error {
	if err := c.validateLoginPageURL(); err != nil {
		return err
	}
	if c.PageSizeDefault < 1 {
		return fmt.Errorf("page size default must be at least 1: %d", c.PageSizeDefault)
	}
	if c.PageSizeMax < c.PageSizeDefault {
		return fmt.Errorf(
			"page size max must be greater than or equal to default: max %d, default %d",
			c.PageSizeMax,
			c.PageSizeDefault,
		)
	}

	return nil
}

func (c *Config) validateLoginPageURL() error {
	const name = "OPENGROK_MCP_LOGIN_PAGE_URL"
	if c.LoginPageURL = strings.TrimSpace(c.LoginPageURL); c.LoginPageURL == "" {
		return nil
	}
	if c.Transport != TransportHTTP {
		return errors.New(name + " works only with OPENGROK_MCP_TRANSPORT=http; without it, the login page is always on this computer")
	}
	if strings.ContainsAny(c.LoginPageURL, "@?#") {
		return errors.New(name + ` must not contain "@", "?" or "#"; it is the address of this MCP server without /mcp, such as https://mcp.example.com`)
	}
	c.LoginPageURL = strings.TrimSuffix(strings.TrimRight(c.LoginPageURL, "/"), "/mcp")
	return validateHTTPURL(name, c.LoginPageURL)
}

// validateHTTPURL never repeats the value or the parse error, which quotes it.
func validateHTTPURL(name, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%s is not a valid address; it must start with http:// or https:// and contain a host", name)
	}
	return nil
}
