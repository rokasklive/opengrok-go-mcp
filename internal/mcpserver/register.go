// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// NewMCPServer returns a server for a configuration whose capabilities are
// already known. NewStartingMCPServer finds them out while it runs.
func NewMCPServer(cfg config.Config, backend Backend, version string) *mcp.Server {
	server, _ := newMCPServer(cfg, backend, version)
	return server
}

func newMCPServer(cfg config.Config, backend Backend, version string) (*mcp.Server, *toolSet) {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "opengrok-go-mcp",
		Version: version,
	}, nil)

	tools := &toolSet{}
	tools.register(server, cfg, backend)

	// Coerce string-encoded booleans (e.g. include_links:"true") before the SDK
	// validates tool arguments, tolerating clients that serialize scalars as
	// strings.
	server.AddReceivingMiddleware(tools.coercer.middleware(), tools.validator.middleware())

	return server, tools
}

// toolSet is what the middleware knows about the registered tools.
type toolSet struct {
	coercer   scalarCoercer
	validator compactValidator
}

// register adds the tools and resources for cfg, replacing those with the same
// name.
func (t *toolSet) register(server *mcp.Server, cfg config.Config, backend Backend) {
	t.coercer = scalarCoercer{}
	t.validator = compactValidator{}
	service := NewService(cfg, backend)

	switch cfg.ToolSurface {
	case config.ToolSurfaceCompact:
		registerCompactTools(server, &t.coercer, &t.validator, service, cfg)
	case config.ToolSurfaceGateway:
		registerGatewayTools(server, &t.coercer, service, cfg)
	default:
		registerFullTools(server, &t.coercer, service, cfg)
	}
	registerResources(server, service, cfg)
}
