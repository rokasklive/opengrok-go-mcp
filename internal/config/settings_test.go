// SPDX-License-Identifier: Apache-2.0

package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENGROK_MCP_BASE_URL", "")
	return home
}

// load does what the server does at startup.
func load(t *testing.T, args ...string) (Config, error) {
	t.Helper()
	cfg := FromEnv()
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	if err := cfg.RegisterFlags(flags); err != nil {
		t.Fatal(err)
	}
	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}
	cfg.DropEnvReplacedBy(flags)
	if err := cfg.ApplySettingsFile(); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

func save(t *testing.T, server SavedServer) string {
	t.Helper()
	path, err := SaveServer(server)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSavedSettingsAreUsedWithoutVariables(t *testing.T) {
	home := tempHome(t)
	path := save(t, SavedServer{
		Name: "default", Address: "https://saved.example/source", DefaultProject: "platform",
		CAFile: "/ca.pem", AllowLegacyTLS: true, InsecureSkipTLSVerify: true,
	})
	if want := filepath.Join(home, ".config", "opengrok-go-mcp", "config.json"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}

	cfg, err := load(t)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenGrokAPIBaseURL != "https://saved.example/source/api/v1" || cfg.OpenGrokWebBaseURL != "https://saved.example/source" ||
		cfg.DefaultProject != "platform" || cfg.CAFile != "/ca.pem" || !cfg.AllowLegacyTLS || !cfg.InsecureSkipTLSVerify ||
		cfg.SettingsFile != path {
		t.Errorf("settings not applied: %+v", cfg)
	}
}

func TestAddressFromVariableOrFlagIgnoresTheFile(t *testing.T) {
	tempHome(t)
	path := save(t, SavedServer{
		Address: "https://saved.example/source", DefaultProject: "platform", CAFile: "/ca.pem", InsecureSkipTLSVerify: true,
	})
	check := func(t *testing.T, cfg Config, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.OpenGrokWebBaseURL != "https://other.example/source" || cfg.DefaultProject != "" || cfg.CAFile != "" ||
			cfg.InsecureSkipTLSVerify || cfg.SettingsFile != "" {
			t.Errorf("saved settings leaked into another address: %+v", cfg)
		}
	}
	t.Run("flag", func(t *testing.T) {
		cfg, err := load(t, "-base-url", "https://other.example/source")
		check(t, cfg, err)
	})
	t.Setenv("OPENGROK_MCP_BASE_URL", "https://other.example/source")
	t.Run("variable", func(t *testing.T) {
		cfg, err := load(t)
		check(t, cfg, err)
	})
	t.Run("variable, broken file", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := load(t)
		check(t, cfg, err)
	})
}

func TestOtherVariablesOverrideSavedSettings(t *testing.T) {
	tempHome(t)
	save(t, SavedServer{
		Address: "https://saved.example/source", DefaultProject: "platform", CAFile: "/ca.pem",
		AllowLegacyTLS: true, InsecureSkipTLSVerify: true,
	})
	t.Setenv("OPENGROK_MCP_CA_FILE", "/env.pem")
	t.Setenv("OPENGROK_MCP_ALLOW_LEGACY_TLS", "false")
	t.Setenv("OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY", "false")
	t.Setenv("OPENGROK_MCP_WEB_BASE_URL", "https://web.example")
	cfg, err := load(t, "-default-project", "tools")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenGrokAPIBaseURL != "https://saved.example/source/api/v1" || cfg.OpenGrokWebBaseURL != "https://web.example" ||
		cfg.DefaultProject != "tools" || cfg.CAFile != "/env.pem" || cfg.AllowLegacyTLS || cfg.InsecureSkipTLSVerify {
		t.Errorf("want variables and flags to win, got %+v", cfg)
	}
}

func TestSeparateAPIAddressIsUsedAsSaved(t *testing.T) {
	tempHome(t)
	save(t, SavedServer{Address: "https://api.example/v1", WebAddress: "https://web.example/source"})
	cfg, err := load(t)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenGrokAPIBaseURL != "https://api.example/v1" || cfg.OpenGrokWebBaseURL != "https://web.example/source" {
		t.Errorf("api = %s, web = %s", cfg.OpenGrokAPIBaseURL, cfg.OpenGrokWebBaseURL)
	}
}

func TestUnusableSettingsFile(t *testing.T) {
	tempHome(t)
	if _, err := load(t); err == nil || !strings.Contains(err.Error(), "OPENGROK_MCP_BASE_URL is not set") {
		t.Errorf("no file: error = %v", err)
	}
	path := save(t, SavedServer{Address: "https://saved.example"})
	for _, content := range []string{"{", "{}", `{"servers":[]}`, `{"servers":[{"name":"default"}]}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := load(t); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: error = %v, want one that names the file", content, err)
		}
	}
}

func TestSaveServerKeepsAFileWithSeveralServers(t *testing.T) {
	tempHome(t)
	path := save(t, SavedServer{Address: "https://saved.example"})
	several := `{"servers":[{"name":"a","address":"https://a.example","new_field":1},{"name":"b","address":"https://b.example"}]}`
	if err := os.WriteFile(path, []byte(several), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveServer(SavedServer{Address: "https://c.example"}); err == nil {
		t.Error("want an error")
	}
	if data, _ := os.ReadFile(path); string(data) != several {
		t.Errorf("file changed: %s", data)
	}
	if cfg, err := load(t); err != nil || cfg.OpenGrokWebBaseURL != "https://a.example" {
		t.Errorf("want the first server, got %q, %v", cfg.OpenGrokWebBaseURL, err)
	}
}
