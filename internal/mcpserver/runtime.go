// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"io"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// Runtime is a complete MCP server for one saved OpenGrok server. The router
// passes requests to it, and no client is connected to it. So two OpenGrok
// servers share no state, and the tools do not know that there are several.
type Runtime struct {
	// Update is called with the entry in the settings file before each request.
	// It must not wait for OpenGrok or the credential store.
	Update func(config.SavedServer)
	// Close is called when the runtime is replaced, with the entry as it is now,
	// or an empty one if the server was removed.
	Close func(now config.SavedServer)
	// Retry makes the next call open the server again, because a setting such
	// as a missing file can be corrected without a change of the entry.
	Retry bool

	handler      mcp.MethodHandler
	session      *mcp.ServerSession
	instructions *atomic.Value
	settle       func(context.Context) // as in toolSet
}

// NewRuntime is like NewStartingMCPServer, for a saved server. It calls changed
// when a check has changed the tools.
func NewRuntime(cfg config.Config, backend Backend, version string, connect ConnectFunc, login Login, changed func()) *Runtime {
	r := &Runtime{}
	r.serve(newStartingMCPServer(cfg, backend, version, connect, login, changed))
	return r
}

func (r *Runtime) serve(server *mcp.Server, tools *toolSet) {
	r.instructions, r.settle = &tools.instructions, tools.settle
	server.AddReceivingMiddleware(func(all mcp.MethodHandler) mcp.MethodHandler {
		r.handler = all
		return all
	})
	session, err := server.Connect(context.Background(), &noClient{closed: make(chan struct{})}, nil)
	if err != nil {
		panic(err) // noClient returns no error
	}
	r.session = session
}

// close ends the session. Calls that run now can still finish, but Close can
// take their login.
func (r *Runtime) close(now config.SavedServer) {
	if r.Close != nil {
		r.Close(now)
	}
	_ = r.session.Close()
}

type clientSessionKey struct{}

// handle passes on a request that a client sent to the router.
func (r *Runtime) handle(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
	switch request := req.(type) {
	case *mcp.CallToolRequest:
		ctx = context.WithValue(ctx, clientSessionKey{}, request.Session)
		req = &mcp.CallToolRequest{Session: r.session, Params: request.Params, Extra: request.Extra, ID: request.ID}
	case *mcp.ReadResourceRequest:
		req = &mcp.ReadResourceRequest{Session: r.session, Params: request.Params, Extra: request.Extra, ID: request.ID}
	case *mcp.ListToolsRequest:
		req = &mcp.ListToolsRequest{Session: r.session, Params: request.Params, Extra: request.Extra, ID: request.ID}
	case *mcp.ListResourcesRequest:
		req = &mcp.ListResourcesRequest{Session: r.session, Params: request.Params, Extra: request.Extra, ID: request.ID}
	case *mcp.ListResourceTemplatesRequest:
		req = &mcp.ListResourceTemplatesRequest{Session: r.session, Params: request.Params, Extra: request.Extra, ID: request.ID}
	}
	return r.handler(ctx, method, req)
}

// noClient is a connection without a client. It drops the notifications that the
// SDK sends when the tools change.
type noClient struct {
	once   sync.Once
	closed chan struct{}
}

func (c *noClient) Connect(context.Context) (mcp.Connection, error) { return c, nil }

func (c *noClient) Read(ctx context.Context) (jsonrpc.Message, error) {
	select {
	case <-c.closed:
	case <-ctx.Done():
	}
	return nil, io.EOF
}

func (c *noClient) Write(context.Context, jsonrpc.Message) error { return nil }

func (c *noClient) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *noClient) SessionID() string { return "" }
