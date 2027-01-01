// SPDX-License-Identifier: Apache-2.0

package config

import (
	"flag"
	"strings"
	"testing"
	"time"
)

func TestEnvToolSurfaceFullOverridesDefault(t *testing.T) {
	t.Setenv("OPENGROK_MCP_TOOL_SURFACE", "full")
	cfg := FromEnv()
	if cfg.ToolSurface != ToolSurfaceFull {
		t.Fatalf("ToolSurface = %q, want %q", cfg.ToolSurface, ToolSurfaceFull)
	}
}

func TestDefault(t *testing.T) {
	cfg := Default()

	if cfg.Transport != TransportStdio {
		t.Fatalf("Transport = %q, want %q", cfg.Transport, TransportStdio)
	}
	if cfg.ToolSurface != ToolSurfaceCompact {
		t.Fatalf("ToolSurface = %q, want %q", cfg.ToolSurface, ToolSurfaceCompact)
	}
	if cfg.Listen != "127.0.0.1:8765" {
		t.Fatalf("Listen = %q, want %q", cfg.Listen, "127.0.0.1:8765")
	}
	if !cfg.ProjectRequired {
		t.Fatal("ProjectRequired = false, want true")
	}
	if cfg.PageSizeDefault != 20 {
		t.Fatalf("PageSizeDefault = %d, want %d", cfg.PageSizeDefault, 20)
	}
	if cfg.PageSizeMax != 100 {
		t.Fatalf("PageSizeMax = %d, want %d", cfg.PageSizeMax, 100)
	}
	if !cfg.IncludeLinksDefault {
		t.Fatal("IncludeLinksDefault = false, want true")
	}
	if !cfg.EnableRawLinks {
		t.Fatal("EnableRawLinks = false, want true")
	}
	if cfg.ReadTimeout != 10*time.Second {
		t.Fatalf("ReadTimeout = %s, want %s", cfg.ReadTimeout, 10*time.Second)
	}
	if cfg.WriteTimeout != 10*time.Second {
		t.Fatalf("WriteTimeout = %s, want %s", cfg.WriteTimeout, 10*time.Second)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
	if cfg.Debug {
		t.Fatal("Debug = true, want false")
	}
	if cfg.Diagnostics {
		t.Fatal("Diagnostics = true, want false")
	}
	if cfg.OpenGrokAuthHeader != "" {
		t.Fatal("OpenGrokAuthHeader is non-empty, want empty")
	}
	if len(cfg.Projects) != 0 {
		t.Fatalf("Projects = %#v, want empty", cfg.Projects)
	}
	if !cfg.Capabilities.ListProjects || !cfg.Capabilities.SearchCode ||
		!cfg.Capabilities.SearchSymbolDefinitions || !cfg.Capabilities.SearchSymbolReferences ||
		!cfg.Capabilities.GetFileContext {
		t.Fatalf("Capabilities = %#v, want all enabled", cfg.Capabilities)
	}
	if cfg.Capabilities.ListFiles {
		t.Fatal("ListFiles = true, want false (not yet probed)")
	}
	if !cfg.Capabilities.Memory {
		t.Fatal("Memory = false, want local memory capability enabled by default")
	}
}

func TestRegisterFlagsOverridesConfig(t *testing.T) {
	cfg := Default()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)

	if err := cfg.RegisterFlags(fs); err != nil {
		t.Fatalf("RegisterFlags() error = %v", err)
	}

	err := fs.Parse([]string{
		"--listen", "0.0.0.0:9000",
		"--transport", "http",
		"--base-url", "http://localhost:8080/api",
		"--web-base-url", "http://localhost:8080/source",
		"--default-project", "demo",
		"--project-required=false",
		"--read-timeout", "15s",
		"--write-timeout", "20s",
		"--log-level", "debug",
	})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if cfg.Listen != "0.0.0.0:9000" {
		t.Fatalf("Listen = %q, want %q", cfg.Listen, "0.0.0.0:9000")
	}
	if cfg.Transport != TransportHTTP {
		t.Fatalf("Transport = %q, want %q", cfg.Transport, TransportHTTP)
	}
	if cfg.OpenGrokAPIBaseURL != "http://localhost:8080/api" {
		t.Fatalf("OpenGrokAPIBaseURL = %q, want %q", cfg.OpenGrokAPIBaseURL, "http://localhost:8080/api")
	}
	if cfg.OpenGrokWebBaseURL != "http://localhost:8080/source" {
		t.Fatalf("OpenGrokWebBaseURL = %q, want %q", cfg.OpenGrokWebBaseURL, "http://localhost:8080/source")
	}
	if cfg.DefaultProject != "demo" {
		t.Fatalf("DefaultProject = %q, want %q", cfg.DefaultProject, "demo")
	}
	if cfg.ProjectRequired {
		t.Fatal("ProjectRequired = true, want false")
	}
	if cfg.ReadTimeout != 15*time.Second {
		t.Fatalf("ReadTimeout = %s, want %s", cfg.ReadTimeout, 15*time.Second)
	}
	if cfg.WriteTimeout != 20*time.Second {
		t.Fatalf("WriteTimeout = %s, want %s", cfg.WriteTimeout, 20*time.Second)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
}

func TestRegisterFlagsDoesNotExposeAuthTokenFlags(t *testing.T) {
	cfg := Default()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)

	if err := cfg.RegisterFlags(fs); err != nil {
		t.Fatalf("RegisterFlags() error = %v", err)
	}

	for _, name := range []string{"api-token", "basic-auth-token"} {
		if fs.Lookup(name) != nil {
			t.Fatalf("flag %q exists, want absent", name)
		}
	}
}

func TestFromEnvAppliesSupportedEnvVars(t *testing.T) {
	t.Setenv("OPENGROK_MCP_LISTEN", "0.0.0.0:9000")
	t.Setenv("OPENGROK_MCP_TRANSPORT", "http")
	t.Setenv("OPENGROK_MCP_TOOL_SURFACE", "compact")
	t.Setenv("OPENGROK_MCP_BASE_URL", "http://localhost:8080/api")
	t.Setenv("OPENGROK_MCP_WEB_BASE_URL", "http://localhost:8080/source")
	t.Setenv("OPENGROK_MCP_DEFAULT_PROJECT", "demo")
	t.Setenv("OPENGROK_MCP_LOG_LEVEL", "debug")
	t.Setenv("OPENGROK_MCP_PROJECT_REQUIRED", "false")
	t.Setenv("OPENGROK_MCP_DIAGNOSTICS", "true")
	t.Setenv("DEBUG", "1")
	t.Setenv("OPENGROK_MCP_PROJECTS", " platform, tools ,,infra ")
	t.Setenv("OPENGROK_MCP_PROBE_FILE", "platform/src/Engine.swift")

	cfg := FromEnv()

	if cfg.Listen != "0.0.0.0:9000" {
		t.Fatalf("Listen = %q, want %q", cfg.Listen, "0.0.0.0:9000")
	}
	if cfg.Transport != TransportHTTP {
		t.Fatalf("Transport = %q, want %q", cfg.Transport, TransportHTTP)
	}
	if cfg.ToolSurface != ToolSurfaceCompact {
		t.Fatalf("ToolSurface = %q, want %q", cfg.ToolSurface, ToolSurfaceCompact)
	}
	if cfg.OpenGrokAPIBaseURL != "http://localhost:8080/api" {
		t.Fatalf("OpenGrokAPIBaseURL = %q, want %q", cfg.OpenGrokAPIBaseURL, "http://localhost:8080/api")
	}
	if cfg.OpenGrokWebBaseURL != "http://localhost:8080/source" {
		t.Fatalf("OpenGrokWebBaseURL = %q, want %q", cfg.OpenGrokWebBaseURL, "http://localhost:8080/source")
	}
	if cfg.DefaultProject != "demo" {
		t.Fatalf("DefaultProject = %q, want %q", cfg.DefaultProject, "demo")
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
	if cfg.ProjectRequired {
		t.Fatal("ProjectRequired = true, want false")
	}
	if !cfg.Debug {
		t.Fatal("Debug = false, want true")
	}
	if !cfg.Diagnostics {
		t.Fatal("Diagnostics = false, want true")
	}
	wantProjects := []string{"platform", "tools", "infra"}
	if len(cfg.Projects) != len(wantProjects) {
		t.Fatalf("Projects = %#v, want %#v", cfg.Projects, wantProjects)
	}
	for i, want := range wantProjects {
		if cfg.Projects[i] != want {
			t.Fatalf("Projects[%d] = %q, want %q", i, cfg.Projects[i], want)
		}
	}
	if cfg.ProbeFile != "platform/src/Engine.swift" {
		t.Fatalf("ProbeFile = %q, want probe file", cfg.ProbeFile)
	}
}

func TestFromEnvAppliesAuthTokenEnvVars(t *testing.T) {
	t.Setenv("OPENGROK_MCP_API_TOKEN", "Bearer api-token-value")

	cfg := FromEnv()
	cfg.OpenGrokAPIBaseURL = "https://grok.example.com/source/api/v1"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if cfg.OpenGrokAuthHeader != "Bearer api-token-value" {
		t.Fatalf("OpenGrokAuthHeader = %q, want Bearer api-token-value", cfg.OpenGrokAuthHeader)
	}
}

func TestValidateRequiresBaseURLs(t *testing.T) {
	cfg := Default()

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want error")
	}

	cfg.OpenGrokAPIBaseURL = "http://localhost:8080/api"
	cfg.OpenGrokWebBaseURL = "http://localhost:8080/source"
	cfg.DefaultProject = "platform"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

func TestValidateDerivesBothAddressesFromAnyForm(t *testing.T) {
	for _, tt := range []struct{ address, web string }{
		{"https://host/source", "https://host/source"},
		{"https://host/source/", "https://host/source"},
		{"https://host/source/api/v1", "https://host/source"},
		{"https://host/source/api/v1/", "https://host/source"},
		{"https://host/source/?project=a#top", "https://host/source"},
		{" https://host/source\n", "https://host/source"},
		{"https://host", "https://host"},
		{"https://host/", "https://host"},
		{"https://host/api/v1", "https://host"},
	} {
		cfg := Default()
		cfg.OpenGrokAPIBaseURL = tt.address
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: Validate() error = %v", tt.address, err)
		}
		if cfg.OpenGrokWebBaseURL != tt.web || cfg.OpenGrokAPIBaseURL != tt.web+"/api/v1" {
			t.Errorf("%s: web = %q, API = %q", tt.address, cfg.OpenGrokWebBaseURL, cfg.OpenGrokAPIBaseURL)
		}
	}
}

func TestValidateKeepsSeparateAddresses(t *testing.T) {
	const api, web = "http://localhost:8080/custom/", "http://localhost:9090/source/"
	cfg := Default()
	cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL = api, web
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.OpenGrokAPIBaseURL != api || cfg.OpenGrokWebBaseURL != web {
		t.Fatalf("API = %q, web = %q, want both unchanged", cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL)
	}
}

func TestAPIAddressIsSafeToShow(t *testing.T) {
	for address, want := range map[string]string{
		"https://host/source/api/v1":               "https://host/source/api/v1",
		"https://user:s3cret@host/api/v1?t=s3cret": "https://host/api/v1",
		"https://host/user:s3cret@other/api/v1":    "host",
		"https://host/a%2Fb/api/v1":                "https://host/a%2Fb/api/v1",
	} {
		if got := (Config{OpenGrokAPIBaseURL: address}).APIAddress(); got != want {
			t.Errorf("APIAddress() = %q, want %q", got, want)
		}
	}
}

func TestValidateDerivesDefaultProjectFromSingleConfiguredProject(t *testing.T) {
	cfg := Default()
	cfg.OpenGrokAPIBaseURL = "https://grok.example.com/source/api/v1"
	cfg.Projects = []string{"platform"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if cfg.DefaultProject != "platform" {
		t.Fatalf("DefaultProject = %q, want platform", cfg.DefaultProject)
	}
}

func TestValidateAllowsMultiProjectEnvWithoutDefault(t *testing.T) {
	cfg := Default()
	cfg.OpenGrokAPIBaseURL = "https://grok.example.com/source/api/v1"
	cfg.Projects = []string{"alpha", "beta"}
	cfg.DefaultProject = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

func TestValidateRejectsInvalidConfig(t *testing.T) {
	valid := Default()
	valid.OpenGrokAPIBaseURL = "http://localhost:8080/api"
	valid.OpenGrokWebBaseURL = "http://localhost:8080/source"
	valid.DefaultProject = "platform"

	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{
			name: "empty Listen in HTTP mode",
			mutate: func(cfg *Config) {
				cfg.Transport = TransportHTTP
				cfg.Listen = ""
			},
		},
		{
			name: "unsupported transport",
			mutate: func(cfg *Config) {
				cfg.Transport = "websocket"
			},
		},
		{
			name: "unsupported tool surface",
			mutate: func(cfg *Config) {
				cfg.ToolSurface = "wide"
			},
		},
		{
			name: "empty OpenGrokAPIBaseURL",
			mutate: func(cfg *Config) {
				cfg.OpenGrokAPIBaseURL = ""
			},
		},
		{
			name: "PageSizeDefault below minimum",
			mutate: func(cfg *Config) {
				cfg.PageSizeDefault = 0
			},
		},
		{
			name: "PageSizeMax below PageSizeDefault",
			mutate: func(cfg *Config) {
				cfg.PageSizeDefault = 20
				cfg.PageSizeMax = 19
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)

			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want error")
			}
		})
	}
}

func TestValidateAllowsConfiguredAuthHeader(t *testing.T) {
	cfg := Default()
	cfg.OpenGrokAPIBaseURL = "http://localhost:8080/api"
	cfg.OpenGrokWebBaseURL = "http://localhost:8080/source"
	cfg.DefaultProject = "platform"
	cfg.OpenGrokAuthHeader = "Bearer api-token-value"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

func TestDefaultAutoExpandContext(t *testing.T) {
	cfg := Default()
	if !cfg.AutoExpandContext {
		t.Fatal("AutoExpandContext default = false, want true")
	}
	if cfg.ContextBefore != 5 {
		t.Fatalf("ContextBefore default = %d, want 5", cfg.ContextBefore)
	}
	if cfg.ContextAfter != 10 {
		t.Fatalf("ContextAfter default = %d, want 10", cfg.ContextAfter)
	}
	if cfg.MaxExpandedResults != 10 {
		t.Fatalf("MaxExpandedResults default = %d, want 10", cfg.MaxExpandedResults)
	}
	if cfg.MaxExpandedFiles != 5 {
		t.Fatalf("MaxExpandedFiles default = %d, want 5", cfg.MaxExpandedFiles)
	}
	if cfg.ContextFetchConcurrency != 3 {
		t.Fatalf("ContextFetchConcurrency default = %d, want 3", cfg.ContextFetchConcurrency)
	}
	if cfg.RetryMaxAttempts != 2 {
		t.Fatalf("RetryMaxAttempts default = %d, want 2", cfg.RetryMaxAttempts)
	}
	if cfg.RetryBaseDelay != 200*time.Millisecond {
		t.Fatalf("RetryBaseDelay default = %s, want %s", cfg.RetryBaseDelay, 200*time.Millisecond)
	}
}

func TestFromEnvAutoExpandContextFalse(t *testing.T) {
	t.Setenv("OPENGROK_MCP_AUTO_EXPAND_CONTEXT", "false")
	cfg := FromEnv()
	if cfg.AutoExpandContext {
		t.Fatal("AutoExpandContext = true, want false when env var is false")
	}
}

func TestFromEnvContextWindow(t *testing.T) {
	t.Setenv("OPENGROK_MCP_CONTEXT_BEFORE", "3")
	t.Setenv("OPENGROK_MCP_CONTEXT_AFTER", "7")
	cfg := FromEnv()
	if cfg.ContextBefore != 3 {
		t.Fatalf("ContextBefore = %d, want 3", cfg.ContextBefore)
	}
	if cfg.ContextAfter != 7 {
		t.Fatalf("ContextAfter = %d, want 7", cfg.ContextAfter)
	}
}

func TestFromEnvExpansionBudgets(t *testing.T) {
	t.Setenv("OPENGROK_MCP_MAX_EXPANDED_RESULTS", "7")
	t.Setenv("OPENGROK_MCP_MAX_EXPANDED_FILES", "3")
	t.Setenv("OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY", "2")

	cfg := FromEnv()

	if cfg.MaxExpandedResults != 7 {
		t.Fatalf("MaxExpandedResults = %d, want 7", cfg.MaxExpandedResults)
	}
	if cfg.MaxExpandedFiles != 3 {
		t.Fatalf("MaxExpandedFiles = %d, want 3", cfg.MaxExpandedFiles)
	}
	if cfg.ContextFetchConcurrency != 2 {
		t.Fatalf("ContextFetchConcurrency = %d, want 2", cfg.ContextFetchConcurrency)
	}
}

func TestFromEnvReplyLimits(t *testing.T) {
	if cfg := FromEnv(); cfg.MaxLineLength != 2000 || cfg.MaxReplyBytes != 500_000 {
		t.Errorf("defaults = %d, %d", cfg.MaxLineLength, cfg.MaxReplyBytes)
	}
	t.Setenv("OPENGROK_MCP_MAX_LINE_LENGTH", "500")
	t.Setenv("OPENGROK_MCP_MAX_REPLY_BYTES", "50000")
	if cfg := FromEnv(); cfg.MaxLineLength != 500 || cfg.MaxReplyBytes != 50_000 {
		t.Errorf("limits = %d, %d", cfg.MaxLineLength, cfg.MaxReplyBytes)
	}
}

func TestFromEnvRetryDefaults(t *testing.T) {
	cfg := FromEnv()
	if cfg.RetryMaxAttempts != 2 {
		t.Fatalf("RetryMaxAttempts = %d, want default 2", cfg.RetryMaxAttempts)
	}
	if cfg.RetryBaseDelay != 200*time.Millisecond {
		t.Fatalf("RetryBaseDelay = %s, want default 200ms", cfg.RetryBaseDelay)
	}
}

func TestFromEnvRetryOverrides(t *testing.T) {
	t.Setenv("OPENGROK_MCP_RETRY_MAX_ATTEMPTS", "5")
	t.Setenv("OPENGROK_MCP_RETRY_BASE_DELAY", "1s")
	cfg := FromEnv()
	if cfg.RetryMaxAttempts != 5 {
		t.Fatalf("RetryMaxAttempts = %d, want 5", cfg.RetryMaxAttempts)
	}
	if cfg.RetryBaseDelay != time.Second {
		t.Fatalf("RetryBaseDelay = %s, want 1s", cfg.RetryBaseDelay)
	}
}

func TestFromEnvDisablesMemoryCapability(t *testing.T) {
	t.Setenv("OPENGROK_MCP_MEMORY_ENABLED", "false")

	cfg := FromEnv()

	if cfg.Capabilities.Memory {
		t.Fatal("Memory = true, want disabled from OPENGROK_MCP_MEMORY_ENABLED")
	}
}

func TestValidateAllowsEmptyProjectsAndDefaultProjectForDeferredDiscovery(t *testing.T) {
	cfg := Default()
	cfg.OpenGrokAPIBaseURL = "https://grok.example.com/source/api/v1"
	cfg.Projects = nil
	cfg.DefaultProject = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil (deferred default-project check)", err)
	}
}

func TestValidateAllowsMultipleProjectsWithoutDefaultProject(t *testing.T) {
	cfg := Default()
	cfg.OpenGrokAPIBaseURL = "https://grok.example.com/source/api/v1"
	cfg.Projects = []string{"alpha", "beta"}
	cfg.DefaultProject = ""

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
}

func TestDefaultProjectScrapeEnabledIsTrue(t *testing.T) {
	cfg := Default()
	if !cfg.ProjectScrapeEnabled {
		t.Fatal("ProjectScrapeEnabled = false, want true")
	}
}

func TestFromEnvProjectScrapeDefaultsEnabled(t *testing.T) {
	cfg := FromEnv()
	if !cfg.ProjectScrapeEnabled {
		t.Fatal("ProjectScrapeEnabled = false, want true by default")
	}
}

func TestFromEnvDisableProjectScrape(t *testing.T) {
	t.Setenv("OPENGROK_MCP_DISABLE_PROJECT_SCRAPE", "true")
	cfg := FromEnv()
	if cfg.ProjectScrapeEnabled {
		t.Fatal("ProjectScrapeEnabled = true, want false")
	}
}

func TestFromEnvProjectScrapeLegacyAndDisablePrecedence(t *testing.T) {
	tests := []struct {
		name    string
		disable string
		legacy  string
		want    bool
	}{
		{name: "legacy false disables", legacy: "false", want: false},
		{name: "legacy true enables", legacy: "true", want: true},
		{name: "disable wins over legacy true", disable: "true", legacy: "true", want: false},
		{name: "disable false enables scrape", disable: "false", legacy: "false", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENGROK_MCP_DISABLE_PROJECT_SCRAPE", tt.disable)
			t.Setenv("OPENGROK_MCP_PROJECT_SCRAPE", tt.legacy)
			cfg := FromEnv()
			if cfg.ProjectScrapeEnabled != tt.want {
				t.Fatalf("ProjectScrapeEnabled = %t, want %t", cfg.ProjectScrapeEnabled, tt.want)
			}
		})
	}
}

func TestFromEnvProjectScrapeLegacyBoolConvention(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "true", value: "true", want: true},
		{name: "false", value: "false", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENGROK_MCP_PROJECT_SCRAPE", tt.value)
			cfg := FromEnv()
			if cfg.ProjectScrapeEnabled != tt.want {
				t.Fatalf("ProjectScrapeEnabled = %t, want %t", cfg.ProjectScrapeEnabled, tt.want)
			}
		})
	}
}

func TestFromEnvAgentProfileEconomyAndRich(t *testing.T) {
	t.Setenv("OPENGROK_MCP_BASE_URL", "https://grok.example.com/api/v1")
	t.Setenv("OPENGROK_MCP_AGENT_PROFILE", "economy")
	cfg := FromEnv()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error: %v", err)
	}
	if cfg.AgentProfile != AgentProfileEconomy {
		t.Fatalf("AgentProfile = %q, want economy", cfg.AgentProfile)
	}

	t.Setenv("OPENGROK_MCP_AGENT_PROFILE", "rich")
	cfg = FromEnv()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error: %v", err)
	}
	if cfg.AgentProfile != AgentProfileRich {
		t.Fatalf("AgentProfile = %q, want rich", cfg.AgentProfile)
	}
}

func TestFromEnvAgentProfileUnsetDefaultsEconomy(t *testing.T) {
	t.Setenv("OPENGROK_MCP_BASE_URL", "https://grok.example.com/api/v1")
	t.Setenv("OPENGROK_MCP_AGENT_PROFILE", "")
	cfg := FromEnv()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error: %v", err)
	}
	if cfg.AgentProfile != AgentProfileEconomy {
		t.Fatalf("AgentProfile = %q, want economy when unset", cfg.AgentProfile)
	}
}

func TestValidateRejectsInvalidAgentProfile(t *testing.T) {
	cfg := Default()
	cfg.AgentProfile = "turbo"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want invalid profile error")
	}
}

func TestNormalizeAgentProfile(t *testing.T) {
	got, err := NormalizeAgentProfile("")
	if err != nil || got != AgentProfileEconomy {
		t.Fatalf("empty profile = %q err=%v, want economy", got, err)
	}
	got, err = NormalizeAgentProfile("ECONOMY")
	if err != nil || got != AgentProfileEconomy {
		t.Fatalf("ECONOMY = %q err=%v, want economy", got, err)
	}
	if _, err := NormalizeAgentProfile("fast"); err == nil {
		t.Fatal("invalid profile should error")
	}
}

func TestFromEnvTLSSettings(t *testing.T) {
	if cfg := FromEnv(); cfg.CAFile != "" || cfg.AllowLegacyTLS || cfg.InsecureSkipTLSVerify {
		t.Fatalf("defaults = %q, %t, %t; want strict TLS", cfg.CAFile, cfg.AllowLegacyTLS, cfg.InsecureSkipTLSVerify)
	}
	t.Setenv("OPENGROK_MCP_CA_FILE", "/etc/ca.pem")
	t.Setenv("OPENGROK_MCP_ALLOW_LEGACY_TLS", "true")
	cfg := FromEnv()
	if cfg.CAFile != "/etc/ca.pem" || !cfg.AllowLegacyTLS {
		t.Errorf("CAFile = %q, AllowLegacyTLS = %t", cfg.CAFile, cfg.AllowLegacyTLS)
	}
	if cfg.InsecureSkipTLSVerify {
		t.Error("allowing old TLS turned verification off")
	}
}

func TestLoginPageURL(t *testing.T) {
	tests := map[string]struct{ transport, address, want string }{
		"HTTP mode":  {TransportHTTP, " https://mcp.example.com/grok ", ""},
		"stdio":      {TransportStdio, "https://mcp.example.com", "only with OPENGROK_MCP_TRANSPORT=http"},
		"a login":    {TransportHTTP, "https://jane:s3cret@mcp.example.com", "must not contain"},
		"endpoint":   {TransportHTTP, "https://mcp.example.com/grok/mcp/", ""},
		"no address": {TransportHTTP, "true", "not a valid address"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OPENGROK_MCP_LOGIN_PAGE_URL", test.address)
			cfg := FromEnv()
			cfg.Transport, cfg.OpenGrokAPIBaseURL = test.transport, "https://grok.example.com/source"
			err := cfg.Validate()
			if (err == nil) != (test.want == "") || err != nil && (!strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "s3cret")) {
				t.Errorf("Validate() error = %v, want %q", err, test.want)
			}
			if err == nil && cfg.LoginPageURL != "https://mcp.example.com/grok" {
				t.Errorf("LoginPageURL = %q", cfg.LoginPageURL)
			}
		})
	}
}
