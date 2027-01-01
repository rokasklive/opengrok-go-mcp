// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/login"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
)

// savedServers opens the servers from the settings file for the router.
type savedServers struct {
	shared config.Config

	mu     sync.Mutex
	logins map[string]*userLogin // by ID
}

// newSavedServers returns a server for the settings file, and the handler of the
// login pages.
func newSavedServers(cfg config.Config) (*mcp.Server, http.Handler) {
	s := &savedServers{shared: cfg, logins: map[string]*userLogin{}}
	if cfg.Transport == config.TransportStdio {
		return mcpserver.NewRouter(cfg, version, s.open, &firstServer{}, new(serversPage).open), s
	}
	return mcpserver.NewRouter(cfg, version, s.open, nil, nil), s // others can reach an HTTP server
}

func (s *savedServers) open(entry config.SavedServer, saved *config.Saved, changed func()) *mcpserver.Runtime {
	log.Printf("startup config: server=%s", entry.Name)
	cfg, err := s.shared.ForServer(entry, saved)
	var httpClient *http.Client
	if err == nil {
		httpClient, err = newHTTPClient(cfg)
	}
	if err != nil {
		log.Printf("opengrok-go-mcp: server %s: %v", entry.Name, err)
		runtime := mcpserver.NewRuntime(cfg, nil, version, func() (config.Config, error) {
			cfg.Saved, cfg.Transport = saved, s.shared.Transport // also if the settings are wrong
			return cfg, inSavedTerms(cfg, configProblem(err))
		}, nil, changed)
		runtime.Retry = true
		return runtime
	}
	parts := newServerParts(cfg, httpClient)
	parts.login.entry = entry
	parts.login.useStore(entry.LoginName(parts.login.shared()))
	s.mu.Lock()
	if old := s.logins[entry.ID]; old != nil {
		parts.login.takeOver(old)
	}
	s.logins[entry.ID] = parts.login
	s.mu.Unlock()
	runtime := mcpserver.NewRuntime(cfg, parts.backend, version, parts.connect, parts.login, changed)
	runtime.Update, runtime.Close = parts.login.update, parts.login.retire
	return runtime
}

func (s *savedServers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	pages := make([]*login.Page, 0, len(s.logins))
	for _, user := range s.logins {
		if user.page != nil {
			pages = append(pages, user.page)
		}
	}
	s.mu.Unlock()
	login.ServePages(w, r, pages)
}

// setupCommand returns the command that changes a saved server.
func setupCommand(name string) string {
	return fmt.Sprintf("\"opengrok-go-mcp setup <address> --name %s\"", name)
}

const callAgain = " Then call the tool again; no restart is needed."

// inSavedTerms changes a message about variables, which do not count for a
// saved server.
func inSavedTerms(cfg config.Config, err error) error {
	saved := cfg.Saved
	var problem *mcpserver.Error
	if !errors.As(err, &problem) {
		return err
	}
	changed := *problem
	changed.Message = strings.NewReplacer(
		"The OpenGrok MCP server has a wrong setting", "The saved OpenGrok server "+saved.Name()+" has a wrong setting",
	).Replace(inSetupTerms(problem.Message))
	where := " with the command " + setupCommand(saved.Name()) + "."
	settings := strings.TrimSuffix(inSetupTerms(problem.Suggestion), retryWithoutRestart)
	logIn := "the command \"opengrok-go-mcp login " + saved.Name() + "\" saves one."
	if cfg.Transport == config.TransportStdio {
		logIn = "they can log in on the same page."
		where = " on the page that the tool opengrok_servers opens."
		settings = onThePage.Replace(settings)
	}
	switch problem.Code {
	case mcpserver.CodeConfigInvalid:
		changed.Suggestion = "Ask the user to correct it" + where + callAgain
	case mcpserver.CodeAPINotFound:
		changed.Suggestion = "Ask the user to check the address. It is that of the OpenGrok start page (such as https://opengrok.example.com/source). " +
			"They can test and save another one" + where + callAgain +
			" If the address is right, a sign-in page may be in front of OpenGrok. If OpenGrok accepts a login or token there, " + logIn
	default:
		changed.Suggestion = settings + " They can change the address and these settings" + where + callAgain
	}
	return &changed
}
