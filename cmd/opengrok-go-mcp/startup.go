// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/cache"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/mcpserver"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func serveStdio(server *mcp.Server) error {
	return server.Run(context.Background(), &mcp.StdioTransport{})
}

// newServer returns a server that checks OpenGrok in the background, and the
// login that the user can change while it runs, or nil if a variable sets it.
func newServer(cfg config.Config, httpClient *http.Client) (*mcp.Server, *userLogin) {
	client := opengrok.NewClient(cfg.OpenGrokAPIBaseURL, httpClient, opengrokOptions(cfg)...)

	var backend mcpserver.Backend = client
	var cacheStats string
	clearCache := func() {}
	if cfg.CacheEnabled {
		responses := cache.New(cfg.CacheTTL)
		clearCache = responses.Clear
		backend = mcpserver.NewCachingBackend(backend, responses, cfg.CacheMaxSize)
		cacheStats = fmt.Sprintf(" enabled ttl=%s max_size=%d", cfg.CacheTTL, cfg.CacheMaxSize)
	}

	check := func() (config.Config, error) { return connect(cfg, client, backend) }
	var entered *userLogin
	var login mcpserver.Login // stays nil without entered, which a typed nil would not
	if cfg.OpenGrokAuthHeader == "" {
		entered = newUserLogin(cfg, httpClient, client, clearCache)
		check = func() (config.Config, error) { return entered.connect(backend) }
		login = entered
	}

	server := mcpserver.NewStartingMCPServer(cfg, backend, version, func() (config.Config, error) {
		resolved, err := check()
		if err != nil {
			log.Printf("opengrok-go-mcp: %v; the next tool call tries again", err)
			var problem *mcpserver.Error
			if cfg.SettingsFile != "" && errors.As(err, &problem) {
				problem.Suggestion += fmt.Sprintf(" The address, and settings that no variable or flag sets, come from %s. "+
					"To change them, the user can run \"opengrok-go-mcp setup <address>\" again.", cfg.SettingsFile)
			}
			return resolved, err
		}
		logStartupDiagnostics(resolved, cacheStats)
		return resolved, nil
	}, login)
	return server, entered
}

// newInvalidConfigServer returns a server whose tools all report cause.
func newInvalidConfigServer(cfg config.Config, cause error) *mcp.Server {
	switch cfg.ToolSurface {
	case config.ToolSurfaceFull, config.ToolSurfaceGateway:
	default:
		cfg.ToolSurface = config.ToolSurfaceCompact // the invalid setting may be this one
	}
	return mcpserver.NewStartingMCPServer(cfg, nil, version, func() (config.Config, error) {
		problem := configProblem(cause)
		if cfg.SettingsFile != "" { // the cause names the file
			problem.Suggestion = strings.Replace(problem.Suggestion, "in the MCP client's configuration",
				"in the settings file, by running \"opengrok-go-mcp setup <address>\" again, or in the MCP client's configuration if it is set there", 1)
		}
		return cfg, problem
	}, nil)
}

// connect resolves the projects and capabilities of OpenGrok. cfg is a copy, so
// a failed attempt leaves nothing behind for the next one.
func connect(cfg config.Config, client *opengrok.Client, backend mcpserver.Backend) (config.Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ReadTimeout)
	defer cancel()

	if err := resolveProjectAllowlist(ctx, &cfg, client, log.Printf); err != nil {
		return cfg, configProblem(err)
	}
	// The client was constructed before discovery; apply the resolved default
	// project so result-path attribution matches the resolved snapshot.
	client.SetDefaultProject(cfg.DefaultProject)

	caps, err := probeCapabilities(ctx, backend, client, cfg, log.Printf)
	if err != nil {
		return cfg, connectionProblem(cfg, err)
	}
	cfg.Capabilities = caps
	cfg.CapabilityReport = mcpserver.BuildCapabilityReport(cfg)
	return cfg, nil
}

func configProblem(err error) *mcpserver.Error {
	cause := strings.TrimPrefix(err.Error(), "validate config: ")
	return &mcpserver.Error{
		Code:    mcpserver.CodeConfigInvalid,
		Message: fmt.Sprintf("The OpenGrok MCP server has a wrong setting: %s.", cause),
		Suggestion: "Tell the user which setting to correct in the MCP client's configuration, and that the " +
			"OpenGrok MCP server must be restarted afterwards. Do not retry OpenGrok tools before then.",
	}
}

const retryWithoutRestart = " Then call the tool again; a restart is needed only after changing a setting."

// connectionProblem tells the agent why OpenGrok cannot be used. It builds the
// text from known parts, because an error from the HTTP client can quote an
// address with a login in it.
func connectionProblem(cfg config.Config, err error) error {
	server := "OpenGrok at " + cfg.APIAddress()

	var status *opengrok.StatusError
	switch {
	case errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden):
		problem := &mcpserver.Error{
			Code:    mcpserver.CodeAuthRequired,
			Message: fmt.Sprintf("%s requires a login (HTTP %d), and none is configured.", server, status.Code),
			Suggestion: "Ask the user to set OPENGROK_MCP_API_TOKEN to \"Bearer <token>\" or \"Basic <user>:<password>\" " +
				"in the MCP client's configuration and restart the OpenGrok MCP server.",
		}
		if cfg.OpenGrokAuthHeader != "" {
			problem.Message = fmt.Sprintf("%s does not allow the configured login to search (HTTP %d).", server, status.Code)
			problem.Suggestion = "Ask the user to get search access for that login, or to set OPENGROK_MCP_API_TOKEN to another one " +
				"and restart the OpenGrok MCP server."
		}
		return problem
	case status != nil && status.Code >= http.StatusInternalServerError:
		return &mcpserver.Error{
			Code:       mcpserver.CodeUnreachable,
			Message:    fmt.Sprintf("%s is not working: it answered HTTP %d.", server, status.Code),
			Suggestion: "Ask the user to check the OpenGrok server, or the proxy in front of it." + retryWithoutRestart,
		}
	}

	if reason := connectionFailure(cfg, err); status == nil && reason != "" {
		remedy := cmp.Or(tlsRemedy(cfg, err),
			"Ask the user to check the network or VPN, and the address in OPENGROK_MCP_BASE_URL.")
		return &mcpserver.Error{
			Code:       mcpserver.CodeUnreachable,
			Message:    fmt.Sprintf("%s cannot be reached: %s.", server, reason),
			Suggestion: remedy + retryWithoutRestart,
		}
	}

	answer := "something other than JSON"
	login := " If the address is right, this may be a sign-in page: OPENGROK_MCP_API_TOKEN must then be set."
	if status != nil {
		answer, login = fmt.Sprintf("HTTP %d", status.Code), ""
	}
	return &mcpserver.Error{
		Code:    mcpserver.CodeAPINotFound,
		Message: fmt.Sprintf("There is no OpenGrok API at %s: a test search returned %s.", cfg.APIAddress(), answer),
		Suggestion: "Ask the user to correct OPENGROK_MCP_BASE_URL and restart the OpenGrok MCP server. " +
			"It is the address of the OpenGrok start page (such as https://opengrok.example.com/source). " +
			"If OPENGROK_MCP_WEB_BASE_URL is set too, add /api/v1 to it." + login,
	}
}

const detailsInLog = "the log of the MCP server has the details"

// connectionFailure names the network error in err, or returns "" if OpenGrok
// did answer.
func connectionFailure(cfg config.Config, err error) string {
	var urlErr *url.Error
	var netErr net.Error
	timedOut := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout()
	if !timedOut && !errors.As(err, &urlErr) {
		return ""
	}

	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var opErr *net.OpError
	switch {
	case errors.As(err, &dnsErr):
		return fmt.Sprintf("looking up %s failed (%s)", dnsErr.Name, dnsErr.Err)
	case errors.As(err, &certErr):
		return certErr.Error()
	case isOldTLSError(err):
		return "the two could not agree on a TLS version or cipher"
	case timedOut:
		return fmt.Sprintf("no answer within %s", cfg.ReadTimeout)
	case isDropped(err):
		return "it closed the connection without answering"
	case errors.As(err, &opErr):
		return opErr.Error()
	case errors.Is(err, http.ErrSchemeMismatch):
		return "it answered with HTTP, so the address must start with http://, not https://"
	default:
		return "the connection failed; " + detailsInLog
	}
}
