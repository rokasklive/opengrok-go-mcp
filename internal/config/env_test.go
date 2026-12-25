// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"flag"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInvalidEnvironmentValuesAreReported(t *testing.T) {
	const (
		boolean  = "true or false"
		zero     = "a whole number, 0 or more"
		one      = "a whole number, 1 or more"
		duration = "with a unit, such as 200ms"
	)
	tests := []struct{ name, value, form string }{
		{"OPENGROK_MCP_MEMORY_ENABLED", "yes", boolean},
		{"OPENGROK_MCP_PROJECT_REQUIRED", "definitely", boolean},
		{"OPENGROK_MCP_DIAGNOSTICS", "on", boolean},
		{"OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY", "yes", boolean},
		{"OPENGROK_MCP_ALLOW_LEGACY_TLS", "yes", boolean},
		{"OPENGROK_MCP_DISABLE_PROJECT_SCRAPE", "yes", boolean},
		{"OPENGROK_MCP_PROJECT_SCRAPE", "off", boolean},
		{"OPENGROK_MCP_AUTO_EXPAND_CONTEXT", "off", boolean},
		{"OPENGROK_MCP_CACHE_ENABLED", "yes", boolean},
		{"OPENGROK_MCP_CONTEXT_BEFORE", "-1", zero},
		{"OPENGROK_MCP_CONTEXT_AFTER", "1.5", zero},
		{"OPENGROK_MCP_MAX_EXPANDED_RESULTS", "many", zero},
		{"OPENGROK_MCP_MAX_EXPANDED_FILES", "many", zero},
		{"OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY", "lots", one},
		{"OPENGROK_MCP_RETRY_MAX_ATTEMPTS", "0", one},
		{"OPENGROK_MCP_CACHE_MAX_SIZE", "0", one},
		{"OPENGROK_MCP_RETRY_BASE_DELAY", "200", duration},
		{"OPENGROK_MCP_CACHE_TTL", "-5m", duration},
	}
	for _, tier := range []string{"MINIMAL", "DEFAULT", "MAXIMAL"} {
		for _, field := range []string{"BEFORE", "AFTER", "RESULTS", "FILES"} {
			tests = append(tests, struct{ name, value, form string }{"OPENGROK_MCP_BUDGET_" + tier + "_" + field, "-1", zero})
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.name, tt.value)
			cfg := FromEnv()
			cfg.OpenGrokAPIBaseURL = "https://host/source"
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.name+" must be ") || !strings.Contains(err.Error(), tt.form) {
				t.Fatalf("Validate() error = %v, want the name and %q", err, tt.form)
			}
			if slices.Contains(cfg.AppliedEnv, tt.name) {
				t.Error("listed as applied")
			}
		})
	}
}

func TestInvalidEnvironmentValuesAreReportedTogetherWithoutTheirValues(t *testing.T) {
	t.Setenv("OPENGROK_MCP_CACHE_TTL", "s3cret")
	t.Setenv("OPENGROK_MCP_CACHE_ENABLED", "s3cret")
	cfg := FromEnv()
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "_CACHE_TTL") || !strings.Contains(err.Error(), "_CACHE_ENABLED") {
		t.Fatalf("Validate() error = %v, want both variables", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error repeats a value: %v", err)
	}
}

func TestAppliedEnvironmentVariablesAreListed(t *testing.T) {
	want := []string{"OPENGROK_MCP_BASE_URL", "OPENGROK_MCP_BUDGET_MAXIMAL_FILES", "OPENGROK_MCP_CACHE_TTL", "OPENGROK_MCP_API_TOKEN"}
	for i, value := range []string{"https://host/source", "7", " 1m ", "Bearer token"} {
		t.Setenv(want[i], value)
	}
	t.Setenv("OPENGROK_MCP_CONTEXT_BEFORE", " ") // blank means not set

	cfg := FromEnv()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.AppliedEnv, want) {
		t.Errorf("AppliedEnv = %q, want %q", cfg.AppliedEnv, want)
	}
	if cfg.CacheTTL != time.Minute || cfg.BudgetTiers.Maximal.MaxExpandedFiles != 7 || cfg.ContextBefore != 5 {
		t.Errorf("values not applied: %+v", cfg)
	}
}

func TestInvalidDebugOnlyWarns(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	t.Setenv("DEBUG", "app:*")

	cfg := FromEnv()
	cfg.OpenGrokAPIBaseURL = "https://host/source"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if cfg.Debug || slices.Contains(cfg.AppliedEnv, "DEBUG") || !strings.Contains(logs.String(), "DEBUG must be true or false") {
		t.Fatalf("Debug = %t, AppliedEnv = %q, log = %q", cfg.Debug, cfg.AppliedEnv, logs.String())
	}
}

func TestFlagReplacesEnvironmentVariable(t *testing.T) {
	t.Setenv("OPENGROK_MCP_BASE_URL", "https://host/source")
	t.Setenv("OPENGROK_MCP_LISTEN", "127.0.0.1:1")
	t.Setenv("OPENGROK_MCP_PROJECT_REQUIRED", "yes")

	cfg := FromEnv()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := cfg.RegisterFlags(fs); err != nil {
		t.Fatal(err)
	}
	if err := fs.Parse([]string{"--listen=127.0.0.1:2", "--project-required=false"}); err != nil {
		t.Fatal(err)
	}
	cfg.DropEnvReplacedBy(fs)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if cfg.ProjectRequired || cfg.Listen != "127.0.0.1:2" || !slices.Equal(cfg.AppliedEnv, []string{"OPENGROK_MCP_BASE_URL"}) {
		t.Fatalf("ProjectRequired = %t, Listen = %q, AppliedEnv = %q", cfg.ProjectRequired, cfg.Listen, cfg.AppliedEnv)
	}
}
