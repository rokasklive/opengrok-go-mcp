// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// settingsFile is what the setup command writes and every server reads. It is a
// list so that several servers can be added later without a new format; for now
// only the first entry is used. It has no field for a login on purpose.
type settingsFile struct {
	Servers []SavedServer `json:"servers"`
}

// SavedServer holds the settings that belong to one OpenGrok address.
type SavedServer struct {
	Name                  string `json:"name"`
	Address               string `json:"address"`
	WebAddress            string `json:"web_address,omitempty"`
	DefaultProject        string `json:"default_project,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	AllowLegacyTLS        bool   `json:"allow_legacy_tls,omitempty"`
	InsecureSkipTLSVerify bool   `json:"insecure_skip_tls_verify,omitempty"`
}

// SettingsPath returns the same path on every system. MCP clients start servers
// with few environment variables: HOME is among them, XDG_CONFIG_HOME is not, so
// with os.UserConfigDir the server could miss the file that setup wrote.
func SettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opengrok-go-mcp", "config.json"), nil
}

func readSettings(path string) (settingsFile, error) {
	var file settingsFile
	data, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, fmt.Errorf("it is not valid JSON: %w", err)
	}
	if len(file.Servers) == 0 || strings.TrimSpace(file.Servers[0].Address) == "" {
		return file, errors.New("it contains no server address")
	}
	return file, nil
}

// SaveServer replaces the saved settings and returns the path of the file.
func SaveServer(server SavedServer) (string, error) {
	path, err := SettingsPath()
	if err != nil {
		return "", err
	}
	if existing, err := readSettings(path); err == nil && len(existing.Servers) > 1 {
		return "", fmt.Errorf("%s contains several servers, which this version cannot edit", path)
	}
	data, err := json.MarshalIndent(settingsFile{Servers: []SavedServer{server}}, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(data, '\n'), 0o600)
}

// ApplySettingsFile fills in the saved settings that no variable or flag sets.
// If one sets the address, the file is not even read: the saved project and
// certificate settings belong to the saved address.
func (c *Config) ApplySettingsFile() error {
	if strings.TrimSpace(c.OpenGrokAPIBaseURL) != "" {
		return nil
	}
	path, err := SettingsPath()
	if err != nil {
		return nil // no home directory, so no file
	}
	file, err := readSettings(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the settings file %s cannot be used: %w; correct it, or run \"opengrok-go-mcp setup <address>\" again", path, err)
	}

	server := file.Servers[0]
	c.SettingsFile = path
	c.OpenGrokAPIBaseURL = server.Address
	// Validate would name the variables, and cutting the query could hide the @.
	if err := rejectLogin("the address saved in "+path, server.Address); err != nil {
		return err
	}
	if c.OpenGrokWebBaseURL == "" {
		if err := rejectLogin("the web address saved in "+path, server.WebAddress); err != nil {
			return err
		}
	}
	if server.WebAddress == "" {
		_, c.OpenGrokAPIBaseURL = splitBaseURL(strings.TrimSpace(server.Address))
	}
	if c.OpenGrokWebBaseURL == "" {
		c.OpenGrokWebBaseURL = server.WebAddress
	}
	if c.DefaultProject == "" {
		c.DefaultProject = server.DefaultProject
	}
	if c.CAFile == "" {
		c.CAFile = server.CAFile
	}
	if !slices.Contains(c.AppliedEnv, "OPENGROK_MCP_ALLOW_LEGACY_TLS") {
		c.AllowLegacyTLS = server.AllowLegacyTLS
	}
	if !slices.Contains(c.AppliedEnv, "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY") {
		c.InsecureSkipTLSVerify = server.InsecureSkipTLSVerify
	}
	return nil
}
