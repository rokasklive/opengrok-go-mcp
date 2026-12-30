// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

const (
	// CodeConfigInvalid marks a setting that only a restart can correct.
	CodeConfigInvalid = "CONFIG_INVALID"
	// CodeUnreachable marks an OpenGrok that did not answer, or answered 5xx.
	CodeUnreachable = "OPENGROK_UNREACHABLE"
	// CodeAPINotFound marks an address that answers, but not as the OpenGrok API.
	CodeAPINotFound = "OPENGROK_API_NOT_FOUND"
	// CodeAuthRequired marks a 401 or 403 that is not a rejected login; see
	// codeAuthRejected for that.
	CodeAuthRequired = "AUTH_REQUIRED"

	codeToolUnavailable = "TOOL_UNAVAILABLE"
)

// maxConnectWait limits how long a call waits for OpenGrok. It is shorter than
// the default HTTP write timeout, so that the error still reaches the client.
const maxConnectWait = 5 * time.Second

// ConnectFunc checks OpenGrok and returns the configuration with the resolved
// projects and capabilities. It returns an *Error to tell the agent what to fix.
type ConnectFunc func() (config.Config, error)

// NewStartingMCPServer returns a server that answers clients before OpenGrok
// does. It lists every tool at first, and only those that work once connect
// succeeds. Until then each call returns the reason and starts another attempt,
// so OpenGrok can come back without a restart.
func NewStartingMCPServer(cfg config.Config, backend Backend, version string, connect ConnectFunc) *mcp.Server {
	cfg.Capabilities = config.Capabilities{
		ListProjects:            true,
		SearchCode:              true,
		SearchSymbolDefinitions: true,
		SearchSymbolReferences:  true,
		GetFileContext:          true,
		ListSymbols:             true,
		FileHistory:             true,
		FileOutline:             true,
		ListFiles:               true,
		Memory:                  cfg.Capabilities.Memory,
	}
	server, tools := newMCPServer(cfg, backend, version)

	gate := &startupGate{connect: connect, maxWait: maxConnectWait, address: cfg.APIAddress()}
	gate.apply = func(ready config.Config) {
		tools.register(server, ready, backend)
		gate.removed = removeUnavailable(server, cfg, ready)
	}
	// Added last, so it runs first: the coercer and validator are replaced by
	// apply and must not be read before that.
	server.AddReceivingMiddleware(gate.middleware)
	gate.mu.Lock()
	gate.start()
	gate.mu.Unlock()
	return server
}

// removeUnavailable drops the tools and resources that OpenGrok turned out not
// to support, and returns the names of those tools.
func removeUnavailable(server *mcp.Server, before, after config.Config) map[string]bool {
	removed := map[string]bool{}
	for _, tool := range BuildCapabilityReport(before).Tools {
		removed[tool.Name] = true
	}
	for _, tool := range BuildCapabilityReport(after).Tools {
		delete(removed, tool.Name)
	}
	for name := range removed {
		server.RemoveTools(name)
	}
	if !after.Capabilities.ListProjects {
		server.RemoveResources(projectsResourceURI)
		server.RemoveResourceTemplates(projectResourceTemplate)
	}
	if !after.Capabilities.GetFileContext {
		server.RemoveResourceTemplates(fileResourceTemplate)
	}
	return removed
}

// startupGate holds calls back until connect has succeeded once.
type startupGate struct {
	connect ConnectFunc
	apply   func(config.Config)
	maxWait time.Duration
	address string          // of OpenGrok, for messages
	removed map[string]bool // set by apply, read only once ready

	mu      sync.Mutex
	ready   bool
	lastErr error
	attempt chan struct{} // closed when the running attempt ends; nil if none runs
}

// start runs one attempt in the background. The caller holds mu.
func (g *startupGate) start() {
	done := make(chan struct{})
	g.attempt = done
	go func() {
		cfg, err := g.connect()
		if err == nil {
			g.apply(cfg)
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.ready, g.lastErr, g.attempt = err == nil, err, nil
		close(done)
	}()
}

// wait returns nil once OpenGrok can be used, and otherwise the reason it
// cannot. Calls made at the same time share one attempt.
func (g *startupGate) wait(ctx context.Context) error {
	g.mu.Lock()
	if g.ready {
		g.mu.Unlock()
		return nil
	}
	if g.attempt == nil {
		g.start()
	}
	done := g.attempt
	g.mu.Unlock()

	timer := time.NewTimer(g.maxWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready {
		return nil
	}
	if g.lastErr != nil {
		return g.lastErr
	}
	return &Error{
		Code:    CodeUnreachable,
		Message: fmt.Sprintf("OpenGrok at %s has not answered yet.", g.address),
		Suggestion: "Call the tool again. If this continues, ask the user to check the network or VPN " +
			"and the address in OPENGROK_MCP_BASE_URL.",
	}
}

func (g *startupGate) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch req := req.(type) {
		case *mcp.CallToolRequest:
			if err := g.wait(ctx); err != nil {
				return structuredToolErrorResult(err)
			}
			if req.Params != nil && g.removed[req.Params.Name] {
				return structuredToolErrorBodyResult(toolUnavailableBody(req.Params.Name))
			}
		case *mcp.ReadResourceRequest:
			if err := g.wait(ctx); err != nil {
				body := mapToolError(err)
				return nil, errors.New(body.ErrorCode + ": " + toolErrorText(body))
			}
		}
		return next(ctx, method, req)
	}
}

func toolUnavailableBody(name string) ToolErrorBody {
	return ToolErrorBody{
		ErrorCode: codeToolUnavailable,
		Message:   fmt.Sprintf("%s is not available: this OpenGrok server failed the check for it.", name),
		Suggestion: "Use another tool. The resource opengrok://capabilities lists what works and how to enable the rest. " +
			"After a change, the user must restart the OpenGrok MCP server.",
	}
}
