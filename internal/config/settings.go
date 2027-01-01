// SPDX-License-Identifier: Apache-2.0

package config

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// MaxServers limits what one agent has to choose from, and how many connections
// one process keeps.
const MaxServers = 10

// settingsFile is what the setup command writes and every server reads. It has
// no field for a login on purpose.
type settingsFile struct {
	Servers []SavedServer `json:"servers"`
}

// SavedServer holds the settings that belong to one OpenGrok address.
type SavedServer struct {
	// ID stays the same when the name changes.
	ID                    string `json:"id,omitempty"`
	Name                  string `json:"name"`
	Address               string `json:"address"`
	WebAddress            string `json:"web_address,omitempty"`
	DefaultProject        string `json:"default_project,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	AllowLegacyTLS        bool   `json:"allow_legacy_tls,omitempty"`
	InsecureSkipTLSVerify bool   `json:"insecure_skip_tls_verify,omitempty"`
	// Login is the random name of the login in the credential store, not the
	// login. Each login has a new name, so running servers notice every change.
	Login     string `json:"login,omitempty"`
	HTTPLogin string `json:"http_login,omitempty"` // for HTTP mode, whose login is shared
}

// Addresses returns the API and web addresses. A login belongs to the pair.
func (s SavedServer) Addresses() (api, web string) {
	if s.WebAddress != "" {
		return strings.TrimRight(strings.TrimSpace(s.Address), "/"), strings.TrimRight(strings.TrimSpace(s.WebAddress), "/")
	}
	web, api = splitBaseURL(strings.TrimSpace(s.Address))
	return api, web
}

// SameAddress reports whether a login for one of the two may be sent to the other.
func (s SavedServer) SameAddress(other SavedServer) bool {
	api, web := s.Addresses()
	otherAPI, otherWeb := other.Addresses()
	return NormalizeAddress(api) == NormalizeAddress(otherAPI) && NormalizeAddress(web) == NormalizeAddress(otherWeb)
}

// NormalizeAddress returns the same text for two ways to write one address.
func NormalizeAddress(address string) string {
	parsed, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil {
		return address
	}
	parsed.Scheme, parsed.Host = strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host)
	if port := map[string]string{"http": ":80", "https": ":443"}[parsed.Scheme]; port != "" {
		parsed.Host = strings.TrimSuffix(parsed.Host, port)
	}
	return parsed.String()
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

var serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// CheckServerName returns an error if name cannot be the name of a saved server.
func CheckServerName(name string) error {
	if !serverName.MatchString(name) {
		return fmt.Errorf("the name of a server has 1 to 32 characters of a-z, 0-9 and -, and does not start with -, so not %q", name)
	}
	return nil
}

func checkServers(servers []SavedServer) error {
	if len(servers) > MaxServers {
		return fmt.Errorf("it has %d servers, and the limit is %d", len(servers), MaxServers)
	}
	names, ids, logins := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, server := range servers {
		if err := CheckServerName(server.Name); err != nil {
			return err
		}
		if names[server.Name] || ids[server.ID] {
			return fmt.Errorf("two servers have the name %q or the same id", server.Name)
		}
		names[server.Name], ids[server.ID] = true, true
		for _, login := range []string{server.Login, server.HTTPLogin} { // a login belongs to one server
			if login != "" && logins[login] {
				return fmt.Errorf("the server %q has the login of another one. Remove the field login or http_login from it, and log in again", server.Name)
			}
			logins[login] = true
		}
		if strings.TrimSpace(server.Address) == "" {
			return fmt.Errorf("the server %q has no address", server.Name)
		}
		for _, address := range []string{server.Address, server.WebAddress} {
			if strings.Contains(address, "@") {
				return fmt.Errorf("the address of the server %q must not contain \"@\". Remove a login from it; the login page asks for one. Write an \"@\" in a path as %%40", server.Name)
			}
		}
	}
	return nil
}

// LoadServers returns the saved servers. No file means none.
func LoadServers() ([]SavedServer, error) {
	path, err := SettingsPath()
	if err != nil {
		return nil, nil // no home directory, so no file
	}
	return readServers(path)
}

func readServers(path string) ([]SavedServer, error) {
	var data []byte
	err := retry(func() (err error) {
		data, err = os.ReadFile(path)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var file settingsFile
	if err == nil {
		if err = json.Unmarshal(data, &file); err != nil {
			err = fmt.Errorf("it is not valid JSON: %w", err)
		}
	}
	for i := range file.Servers {
		if file.Servers[i].ID == "" { // written by hand
			file.Servers[i].ID = file.Servers[i].Name
		}
	}
	if err == nil {
		err = checkServers(file.Servers)
	}
	if err != nil {
		return nil, fmt.Errorf("the settings file %s cannot be used: %w", path, err)
	}
	return file.Servers, nil
}

// retry repeats an operation that Windows refuses while another process has the
// file open.
func retry(operation func() error) error {
	var err error
	for range 5 {
		if err = operation(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// UpdateServers replaces the saved servers with what change returns, and returns
// the path of the file. Several processes can do that at the same time.
func UpdateServers(change func([]SavedServer) ([]SavedServer, error)) (string, error) {
	path, err := SettingsPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return "", fmt.Errorf("the settings file %s cannot be locked: %w", path, err)
	}
	defer unlock()

	servers, err := readServers(path)
	if err != nil {
		return "", err
	}
	if servers, err = change(servers); err != nil {
		return "", err
	}
	for i := range servers {
		if servers[i].ID == "" {
			servers[i].ID = rand.Text()
		}
	}
	if err := checkServers(servers); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(settingsFile{Servers: servers}, "", "  ")
	if err != nil {
		return "", err
	}
	return path, replaceFile(path, append(data, '\n'))
}

// replaceFile never leaves half a file for another process to read.
func replaceFile(path string, data []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // keep the link
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(file.Name()) // fails after the rename
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return retry(func() error { return os.Rename(file.Name(), path) })
}

// PutServer adds a server, or replaces the one with the same name. Without a
// name it replaces the only one. It keeps the logins if the address is the same
// and server has no other. dropped has the names of logins that are not used any more.
// If expected is not nil, the server must still be like that, and an empty one
// means that there is none. Then server can also give it a new name.
func PutServer(server SavedServer, expected *SavedServer) (saved SavedServer, dropped []string, path string, err error) {
	return putServer(server, expected, false)
}

// PutFirstServer adds a server only if none is saved.
func PutFirstServer(server SavedServer) (saved SavedServer, path string, err error) {
	saved, _, path, err = putServer(server, &SavedServer{}, true)
	return saved, path, err
}

func putServer(server SavedServer, expected *SavedServer, first bool) (saved SavedServer, dropped []string, path string, err error) {
	path, err = UpdateServers(func(servers []SavedServer) ([]SavedServer, error) {
		if first && len(servers) > 0 {
			return nil, ErrChanged
		}
		i, err := FindServer(servers, server.Name)
		if expected != nil && expected.ID != "" {
			i, err = slices.IndexFunc(servers, func(s SavedServer) bool { return s.ID == expected.ID }), nil
		}
		if err != nil {
			return nil, err
		}
		if old := (SavedServer{}); expected != nil {
			if i >= 0 {
				old = servers[i]
			}
			if old != *expected {
				return nil, ErrChanged
			}
		}
		if i < 0 {
			server.ID = ""
			if server.Name == "" {
				server.Name = "default"
			}
			if len(servers) == MaxServers {
				return nil, fmt.Errorf("%d servers are saved, and that is the limit. Remove one first", MaxServers)
			}
			saved = server
			saved.ID = rand.Text()
			return append(servers, saved), nil
		}
		old := servers[i]
		server.ID, server.Name = old.ID, cmp.Or(server.Name, old.Name)
		if server.SameAddress(old) {
			server.HTTPLogin = old.HTTPLogin
			if server.Login == "" {
				server.Login = old.Login
			}
		}
		for _, login := range [][2]string{{old.Login, server.Login}, {old.HTTPLogin, server.HTTPLogin}} {
			if login[0] != "" && login[0] != login[1] {
				dropped = append(dropped, login[0])
			}
		}
		saved, servers[i] = server, server
		return servers, nil
	})
	return saved, dropped, path, err
}

// RemoveServer removes a server that is still like expected.
func RemoveServer(expected SavedServer) error {
	_, err := UpdateServers(func(servers []SavedServer) ([]SavedServer, error) {
		i := slices.Index(servers, expected)
		if i < 0 {
			return nil, ErrChanged
		}
		return slices.Delete(servers, i, i+1), nil
	})
	return err
}

// ErrChanged means that a server was edited, removed or got another login.
var ErrChanged = errors.New("the settings of this server changed")

// LoginName returns the name of the login that a server uses, or "".
func (s SavedServer) LoginName(shared bool) string {
	if shared {
		return s.HTTPLogin
	}
	return s.Login
}

// Unchanged returns nil if the login of expected may still be replaced: the
// server exists, with the same address and login.
func Unchanged(servers []SavedServer, expected SavedServer, shared bool) (int, error) {
	i := slices.IndexFunc(servers, func(s SavedServer) bool { return s.ID == expected.ID })
	if i < 0 || !servers[i].SameAddress(expected) || servers[i].LoginName(shared) != expected.LoginName(shared) {
		return 0, ErrChanged
	}
	return i, nil
}

// SetLogin gives a server another login, or none, unless it changed.
func SetLogin(expected SavedServer, shared bool, name string) error {
	_, err := UpdateServers(func(servers []SavedServer) ([]SavedServer, error) {
		i, err := Unchanged(servers, expected, shared)
		if err != nil {
			return nil, err
		}
		if shared {
			servers[i].HTTPLogin = name
		} else {
			servers[i].Login = name
		}
		return servers, nil
	})
	return err
}

// FindServer returns the index of the server with this name, or -1. Without a
// name it is the only one.
func FindServer(servers []SavedServer, name string) (int, error) {
	if name == "" && len(servers) > 1 {
		return 0, fmt.Errorf("several servers are saved, so a name is needed: %s", ServerNames(servers))
	}
	if name == "" {
		return len(servers) - 1, nil
	}
	return slices.IndexFunc(servers, func(s SavedServer) bool { return s.Name == name }), nil
}

// ServerNames lists the names for a message.
func ServerNames(servers []SavedServer) string {
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		names = append(names, server.Name)
	}
	return strings.Join(names, ", ")
}

// Saved is the saved server that a configuration is for. Its name can change
// while the server runs.
type Saved struct {
	ID      string
	name    atomic.Pointer[string]
	several atomic.Bool
}

// NewSaved returns the state of a server that is the only one so far.
func NewSaved(id, name string) *Saved {
	s := &Saved{ID: id}
	s.name.Store(&name)
	return s
}

func (s *Saved) Name() string { return *s.name.Load() }

// Update sets the name, and whether calls have to name a server.
func (s *Saved) Update(name string, several bool) {
	s.name.Store(&name)
	s.several.Store(several)
}

// Several reports whether calls have to name a server.
func (s *Saved) Several() bool { return s.several.Load() }

// ResourceRoot is the start of every resource address of the server.
func (s *Saved) ResourceRoot() string {
	if s == nil || !s.Several() {
		return "opengrok://"
	}
	return ServerResourceRoot + s.Name() + "/"
}

// ServerResourceRoot is before the name of the server, if there are several.
const ServerResourceRoot = "opengrok://server/"

// CursorScope ties cursors to one saved server and its address. It is empty for
// an address from a variable or flag.
func (c Config) CursorScope() string {
	if c.Saved == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(c.Saved.ID + "\n" + c.OpenGrokAPIBaseURL + "\n" + c.OpenGrokWebBaseURL))
	return hex.EncodeToString(sum[:8])
}

// addressVariables belong to the address in OPENGROK_MCP_BASE_URL, so they are
// never used for a saved server.
var addressVariables = []string{
	"OPENGROK_MCP_WEB_BASE_URL", "OPENGROK_MCP_PROJECTS", "OPENGROK_MCP_DEFAULT_PROJECT", "OPENGROK_MCP_PROBE_FILE",
	"OPENGROK_MCP_CA_FILE", "OPENGROK_MCP_ALLOW_LEGACY_TLS", "OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY",
}

// IgnoredForSaved names the variables and flags that are set but have no effect
// on saved servers.
func (c Config) IgnoredForSaved() []string {
	var ignored []string
	for _, name := range addressVariables {
		if slices.Contains(c.AppliedEnv, name) {
			ignored = append(ignored, name)
		}
	}
	for _, name := range []string{"OPENGROK_MCP_API_TOKEN", "OPENGROK_MCP_BASIC_AUTH_TOKEN"} {
		if _, set := osLookupNonEmpty(name); set {
			ignored = append(ignored, name)
		}
	}
	if c.OpenGrokWebBaseURL != "" && !slices.Contains(ignored, "OPENGROK_MCP_WEB_BASE_URL") {
		ignored = append(ignored, "--web-base-url")
	}
	if c.DefaultProject != "" && !slices.Contains(ignored, "OPENGROK_MCP_DEFAULT_PROJECT") {
		ignored = append(ignored, "--default-project")
	}
	return ignored
}

// ForSaved returns the settings that apply to every saved server. Those that
// belong to one address are left out, and the variable with a login is not read.
func (c Config) ForSaved() Config {
	c.SettingsFile, _ = SettingsPath()
	c.OpenGrokAPIBaseURL, c.OpenGrokWebBaseURL, c.OpenGrokAuthHeader = "", "", ""
	c.Projects, c.ProbeFile, c.DefaultProject = nil, "", ""
	c.CAFile, c.AllowLegacyTLS, c.InsecureSkipTLSVerify = "", false, false

	forAddress := func(text string) bool {
		return slices.ContainsFunc(addressVariables, func(name string) bool { return text == name || strings.HasPrefix(text, name+" ") })
	}
	c.AppliedEnv = slices.DeleteFunc(slices.Clone(c.AppliedEnv), forAddress)
	c.invalidEnv = slices.DeleteFunc(slices.Clone(c.invalidEnv), forAddress)
	return c
}

// ForServer returns the validated configuration of a saved server.
func (c Config) ForServer(server SavedServer, saved *Saved) (Config, error) {
	c = c.ForSaved()
	c.Saved = saved
	c.OpenGrokAPIBaseURL, c.OpenGrokWebBaseURL = server.Addresses()
	c.DefaultProject = server.DefaultProject
	c.CAFile, c.AllowLegacyTLS, c.InsecureSkipTLSVerify = server.CAFile, server.AllowLegacyTLS, server.InsecureSkipTLSVerify
	return c, c.Validate()
}
