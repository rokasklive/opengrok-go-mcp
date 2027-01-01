// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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

func put(t *testing.T, server SavedServer) SavedServer {
	t.Helper()
	saved, _, _, err := PutServer(server, nil)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func servers(t *testing.T) []SavedServer {
	t.Helper()
	servers, err := LoadServers()
	if err != nil {
		t.Fatal(err)
	}
	return servers
}

func TestPutServer(t *testing.T) {
	home := tempHome(t)
	if got := servers(t); len(got) != 0 {
		t.Fatalf("without a file: %+v", got)
	}
	first := put(t, SavedServer{Address: "https://a.example/source", Login: "login-a", HTTPLogin: "shared-a"})
	if first.Name != "default" || first.ID == "" {
		t.Errorf("first = %+v", first)
	}
	// Without a name, the only server is replaced. Its logins stay with the address.
	same := put(t, SavedServer{Address: "https://a.example/source", DefaultProject: "tools"})
	if same.ID != first.ID || same.Login != "login-a" || same.HTTPLogin != "shared-a" || same.DefaultProject != "tools" {
		t.Errorf("same address: %+v", same)
	}
	moved, dropped, path, err := PutServer(SavedServer{Address: "https://b.example/source"}, nil)
	if err != nil || moved.Login != "" || moved.HTTPLogin != "" || fmt.Sprint(dropped) != "[login-a shared-a]" {
		t.Errorf("new address: %+v, dropped %v, %v", moved, dropped, err)
	}
	if want := filepath.Join(home, ".config", "opengrok-go-mcp", "config.json"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	if back := put(t, SavedServer{Address: "https://a.example/source"}); back.Login != "" {
		t.Errorf("the old login came back: %+v", back)
	}

	work := put(t, SavedServer{Name: "work", Address: "https://a.example/source"})
	if got := servers(t); len(got) != 2 || got[1] != work || work.ID == first.ID {
		t.Errorf("servers = %+v", got)
	}
	if _, _, _, err := PutServer(SavedServer{Address: "https://c.example"}, nil); err == nil || !strings.Contains(err.Error(), "default, work") {
		t.Errorf("no name with two servers: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
}

func TestServerNamesAndLimit(t *testing.T) {
	tempHome(t)
	for _, name := range []string{"Work", "a b", "ü", strings.Repeat("a", 33), "a/b"} {
		if _, _, _, err := PutServer(SavedServer{Name: name, Address: "https://a.example"}, nil); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	for i := range MaxServers {
		put(t, SavedServer{Name: fmt.Sprintf("s%d", i), Address: "https://a.example"})
	}
	if _, _, _, err := PutServer(SavedServer{Name: "more", Address: "https://a.example"}, nil); err == nil {
		t.Error("the limit was passed")
	}
	put(t, SavedServer{Name: "s3", Address: "https://b.example"}) // replacing one still works
}

func TestUnusableSettingsFile(t *testing.T) {
	tempHome(t)
	put(t, SavedServer{Address: "https://saved.example"})
	path, _ := SettingsPath()
	for _, content := range []string{
		"{", `{"servers":[{"name":"default"}]}`, `{"servers":[{"address":"https://a.example"}]}`,
		`{"servers":[{"name":"a","address":"https://a.example"},{"name":"a","address":"https://b.example"}]}`,
		`{"servers":[{"id":"1","name":"a","address":"https://a.example"},{"id":"1","name":"b","address":"https://b.example"}]}`,
		`{"servers":[{"name":"a","address":"https://jane:hunter2@a.example"}]}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadServers(); err == nil || !strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error = %v, want one that names the file", content, err)
		}
		if _, _, _, err := PutServer(SavedServer{Address: "https://b.example"}, nil); err == nil {
			t.Errorf("%s was replaced", content)
		}
	}
}

func TestForServerUsesOnlySharedVariables(t *testing.T) {
	tempHome(t)
	for name, value := range map[string]string{
		"OPENGROK_MCP_API_TOKEN": "Bearer other", "OPENGROK_MCP_WEB_BASE_URL": "https://web.example", "OPENGROK_MCP_PROJECTS": "x,y",
		"OPENGROK_MCP_DEFAULT_PROJECT": "x", "OPENGROK_MCP_PROBE_FILE": "x/y", "OPENGROK_MCP_CA_FILE": "/env.pem",
		"OPENGROK_MCP_ALLOW_LEGACY_TLS": "true", "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY": "maybe", "OPENGROK_MCP_CACHE_ENABLED": "true",
	} {
		t.Setenv(name, value)
	}
	shared := FromEnv()
	server := SavedServer{Name: "work", Address: "https://saved.example/source/", DefaultProject: "tools", CAFile: "/ca.pem"}
	cfg, err := shared.ForServer(server, NewSaved("1", "work"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenGrokAPIBaseURL != "https://saved.example/source/api/v1" || cfg.OpenGrokWebBaseURL != "https://saved.example/source" ||
		cfg.OpenGrokAuthHeader != "" || cfg.Projects != nil || cfg.ProbeFile != "" || cfg.DefaultProject != "tools" ||
		cfg.CAFile != "/ca.pem" || cfg.AllowLegacyTLS || cfg.InsecureSkipTLSVerify || !cfg.CacheEnabled || cfg.SettingsFile == "" {
		t.Errorf("cfg = %+v", cfg)
	}
	if got := strings.Join(cfg.AppliedEnv, " "); got != "OPENGROK_MCP_CACHE_ENABLED" {
		t.Errorf("applied = %s", got)
	}
	if got := shared.IgnoredForSaved(); len(got) != 7 || strings.Contains(strings.Join(got, " "), "other") {
		t.Errorf("ignored = %v", got)
	}

	separate, err := shared.ForServer(SavedServer{Address: "https://api.example/v1", WebAddress: "https://web2.example/source"}, NewSaved("2", "b"))
	if err != nil || separate.OpenGrokAPIBaseURL != "https://api.example/v1" || separate.OpenGrokWebBaseURL != "https://web2.example/source" {
		t.Errorf("separate = %s %s, %v", separate.OpenGrokAPIBaseURL, separate.OpenGrokWebBaseURL, err)
	}
	if cfg.CursorScope() == separate.CursorScope() || cfg.CursorScope() == "" {
		t.Error("two servers share cursors")
	}
}

// Several processes write at once, each for a server of its own.
func TestProcessesDoNotLoseChanges(t *testing.T) {
	if name := os.Getenv("SETTINGS_TEST_WRITER"); name != "" {
		for i := range 25 {
			if _, _, _, err := PutServer(SavedServer{Name: name, Address: fmt.Sprintf("https://%s.example/%d", name, i)}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	tempHome(t)
	var writers []*exec.Cmd
	for i := range 4 {
		writer := exec.Command(os.Args[0], "-test.run=^TestProcessesDoNotLoseChanges$")
		writer.Env = append(os.Environ(), fmt.Sprintf("SETTINGS_TEST_WRITER=w%d", i))
		if err := writer.Start(); err != nil {
			t.Fatal(err)
		}
		writers = append(writers, writer)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, writer := range writers {
			if err := writer.Wait(); err != nil {
				t.Error(err)
			}
		}
	}()
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
			servers(t) // never half a file
		}
	}
	got := servers(t)
	if len(got) != 4 {
		t.Fatalf("servers = %+v", got)
	}
	for _, server := range got {
		if !strings.HasSuffix(server.Address, "/24") {
			t.Errorf("%s has %s", server.Name, server.Address)
		}
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "token") {
		t.Error("unexpected field")
	}
}

func TestServerNamesAndLoginsAreSafe(t *testing.T) {
	const address = "https://a.example"
	for name, servers := range map[string][]SavedServer{
		"a name that looks like a flag": {{ID: "1", Name: "--http", Address: address}},
		"a copied login":                {{ID: "1", Name: "a", Address: address, Login: "L"}, {ID: "2", Name: "b", Address: address, Login: "L"}},
	} {
		if checkServers(servers) == nil {
			t.Errorf("%s is allowed", name)
		}
	}
	if err := checkServers([]SavedServer{{ID: "1", Name: "a", Address: address}, {ID: "2", Name: "b-2", Address: address}}); err != nil {
		t.Errorf("two servers without a login: %v", err)
	}
}
