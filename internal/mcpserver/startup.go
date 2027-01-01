// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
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

// maxListWait limits how long the first lists of tools wait for OpenGrok, from the start
// of the server. Some clients read them only once, so they should have what works. It is
// short, because a client can start many servers and wait for each.
const maxListWait = 300 * time.Millisecond

// ConnectFunc checks OpenGrok and returns the configuration with the resolved
// projects and capabilities. It returns an *Error to tell the agent what to fix.
type ConnectFunc func() (config.Config, error)

// LoginOffer is what the user can do to log in without a restart.
type LoginOffer struct {
	URL     string          // page for the user, or "" if there is none
	Done    <-chan struct{} // closed when the page is no longer needed
	Request string          // for the user, next to the link
	Advice  string          // for the agent
}

// Login lets the user enter or replace the OpenGrok login while the server runs.
type Login interface {
	Offer() LoginOffer
	// Rejection returns the reason if OpenGrok rejected the login in use.
	Rejection() *opengrok.AuthRejectedError
	// Changed reports whether the login was replaced since connect checked one.
	Changed() bool
	// Wait is how long a call may wait for the user.
	Wait() time.Duration
}

// NewStartingMCPServer returns a server that answers clients before OpenGrok
// does. It lists only the tools that work if connect succeeds within maxListWait, and
// otherwise every tool until it does. Until then each call returns the reason and starts another attempt,
// so OpenGrok can come back without a restart. If login is not nil, a call that
// needs a login offers it to the user.
func NewStartingMCPServer(cfg config.Config, backend Backend, version string, connect ConnectFunc, login Login) *mcp.Server {
	server, _ := newStartingMCPServer(cfg, backend, version, connect, login, func() {})
	server.AddReceivingMiddleware(replyLimitMiddleware(cfg.MaxReplyBytes))
	return server
}

// withAllTools is for a list of tools before OpenGrok was checked.
func withAllTools(cfg config.Config) config.Config {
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
	return cfg
}

// newStartingMCPServer calls changed each time after the tools were registered again.
func newStartingMCPServer(cfg config.Config, backend Backend, version string, connect ConnectFunc, login Login, changed func()) (*mcp.Server, *toolSet) {
	cfg = withAllTools(cfg)
	server, tools := newMCPServer(cfg, backend, version)

	gate := &startupGate{connect: connect, maxWait: maxConnectWait, address: cfg.APIAddress(), saved: cfg.Saved != nil, login: login}
	gate.apply = func(ready config.Config) {
		gate.calls.Lock() // another login can apply it again
		defer gate.calls.Unlock()
		tools.register(server, ready, backend)
		gate.removed = removeUnavailable(server, cfg, ready)
		changed()
	}
	// Added last, so it runs first: the coercer and validator are replaced by
	// apply and must not be read before that.
	server.AddReceivingMiddleware(gate.middleware)
	gate.mu.Lock()
	gate.start()
	gate.first, gate.listsBy = gate.attempt, time.Now().Add(maxListWait)
	gate.mu.Unlock()
	tools.settle = gate.settle
	return server, tools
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
	address string // of OpenGrok, for messages
	saved   bool   // the address is from the settings file
	login   Login  // nil if a setting has the login

	calls   sync.RWMutex    // held by calls, so that apply does not change what they use
	removed map[string]bool // set by apply
	asking  sync.Mutex      // held while a client shows the link
	first   <-chan struct{} // closed when the first attempt ends
	listsBy time.Time       // when lists stop waiting for it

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
	if g.ready && g.login != nil && g.login.Changed() {
		g.ready = false // it can see other projects
	}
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
	setting := "in OPENGROK_MCP_BASE_URL"
	if g.saved {
		setting = "that is saved for it"
	}
	return &Error{
		Code:       CodeUnreachable,
		Message:    fmt.Sprintf("OpenGrok at %s has not answered yet.", g.address),
		Suggestion: "Call the tool again. If this continues, ask the user to check the network or VPN and the address " + setting + ".",
	}
}

// reset makes the next call connect again.
func (g *startupGate) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ready, g.lastErr = false, nil
}

func (g *startupGate) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		run := func() (mcp.Result, error, error) { return g.run(ctx, method, req, next) }
		switch req := req.(type) {
		case *mcp.CallToolRequest:
			result, err, problem := run()
			if problem == nil {
				return result, err
			}
			return g.explain(ctx, req, problem, run)
		case *mcp.ReadResourceRequest:
			result, err, problem := run()
			if problem == nil {
				return result, err
			}
			body, _ := g.problemBody(problem)
			return nil, errors.New(body.ErrorCode + ": " + toolErrorText(body))
		}
		switch req.(type) {
		case *mcp.ListToolsRequest, *mcp.ListResourcesRequest, *mcp.ListResourceTemplatesRequest:
			g.settle(ctx)
		default:
			if method == "initialize" || method == "server/discover" { // they have the instructions
				g.settle(ctx)
			}
		}
		g.refresh()
		return next(ctx, method, req)
	}
}

// settle waits until the first attempt ends, or until lists must be sent without it.
func (g *startupGate) settle(ctx context.Context) {
	timer := time.NewTimer(time.Until(g.listsBy))
	defer timer.Stop()
	select {
	case <-g.first:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// refresh checks again if the login was replaced, since the lists depend on it.
// Clients are told when they change.
func (g *startupGate) refresh() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready && g.login != nil && g.login.Changed() {
		g.ready = false
		g.start()
	}
}

// run passes the request on once OpenGrok can be used. Otherwise, or if the
// request shows that the login does not work any more, it returns the problem.
func (g *startupGate) run(ctx context.Context, method string, req mcp.Request, next mcp.MethodHandler) (result mcp.Result, err, problem error) {
	if err := g.wait(ctx); err != nil {
		return nil, nil, err
	}
	g.calls.RLock()
	defer g.calls.RUnlock()
	if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil && g.removed[call.Params.Name] {
		result, err = structuredToolErrorBodyResult(toolUnavailableBody(call.Params.Name))
		return result, err, nil
	}
	result, err = next(ctx, method, req)
	if g.login != nil {
		if rejection := g.login.Rejection(); rejection != nil {
			g.reset()
			return nil, nil, rejection
		}
		if wasRejected(result) { // but the user has logged in again since
			result, err = next(ctx, method, req)
		}
	}
	return result, err, nil
}

func wasRejected(result mcp.Result) bool {
	call, ok := result.(*mcp.CallToolResult)
	if !ok || call == nil {
		return false
	}
	body, ok := call.StructuredContent.(ToolErrorBody)
	return ok && body.ErrorCode == codeAuthRejected
}

// problemBody describes the problem, with the way to log in if that helps.
func (g *startupGate) problemBody(problem error) (ToolErrorBody, *LoginOffer) {
	body := mapToolError(problem)
	if g.login == nil || body.ErrorCode != CodeAuthRequired && body.ErrorCode != codeAuthRejected {
		return body, nil
	}
	offer := g.login.Offer()
	if body.ErrorCode == codeAuthRejected {
		body.Message = fmt.Sprintf("OpenGrok at %s rejected the login (HTTP 401). No more requests are sent with it, to avoid locking the account.", g.address)
	}
	body.Suggestion = offer.Advice
	if offer.URL != "" {
		if body.Details == nil {
			body.Details = map[string]any{}
		}
		body.Details["login_url"] = offer.URL
	}
	return body, &offer
}

// explain answers a call that cannot run. If the client can show the user a
// link, it does that first and runs the call after the login.
func (g *startupGate) explain(ctx context.Context, req *mcp.CallToolRequest, problem error, run func() (mcp.Result, error, error)) (mcp.Result, error) {
	body, offer := g.problemBody(problem)
	if offer == nil || offer.URL == "" {
		return structuredToolErrorBodyResult(body)
	}
	return g.ask(ctx, req, body, offer, loginRequestID, func() (mcp.Result, error, *ToolErrorBody) {
		result, err, problem := run()
		if problem == nil {
			return result, err, nil
		}
		body, _ := g.problemBody(problem)
		return nil, nil, &body
	})
}

// ask has the client show the link of offer, if it can, and runs the call once
// the user is done. Otherwise it returns body.
func (g *startupGate) ask(ctx context.Context, req *mcp.CallToolRequest, body ToolErrorBody, offer *LoginOffer, id string,
	run func() (mcp.Result, error, *ToolErrorBody)) (mcp.Result, error) {
	// One limit for the answer of the client and the login after it.
	waiting, cancel := context.WithTimeout(ctx, g.login.Wait())
	defer cancel()
	ask, action := g.askUser(waiting, req, offer, id)
	if ask != nil {
		return ask, nil
	}
	switch action {
	case "accept":
		select {
		case <-waiting.Done():
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// The login can take longer than the client waits for an answer.
		case <-offer.Done:
			result, err, problem := run()
			if problem == nil {
				return result, err
			}
			body = *problem
		}
	case "decline":
		body.Suggestion = "The user declined. Do not call OpenGrok tools again unless the user asks for it."
		delete(body.Details, "login_url")
		delete(body.Details, "add_server_url")
	}
	return structuredToolErrorBodyResult(body)
}

const (
	loginRequestID  = "opengrok_login"
	serverRequestID = "opengrok_first_server"
)

// askUser has the client show the link, and returns what the user chose, or ""
// if the client cannot do that. Clients with protocol 2026-07-28 or later get a
// result with the request, and call the tool again with the answer.
func (g *startupGate) askUser(ctx context.Context, req *mcp.CallToolRequest, offer *LoginOffer, id string) (ask *mcp.CallToolResult, action string) {
	if req.Params != nil {
		if answer, ok := req.Params.InputResponses[id].(*mcp.ElicitResult); ok {
			return nil, answer.Action
		}
	}
	session := req.Session
	if outer, ok := ctx.Value(clientSessionKey{}).(*mcp.ServerSession); ok {
		session = outer
	}
	// Newer clients send them with each request.
	client := (&mcp.CallToolRequest{Session: session, Params: req.Params}).ClientCapabilities()
	if client == nil || client.Elicitation == nil || client.Elicitation.URL == nil {
		return nil, ""
	}
	request := &mcp.ElicitParams{Mode: "url", Message: offer.Request, URL: offer.URL, ElicitationID: rand.Text()}
	if req.Params != nil && req.Params.GetMeta()[mcp.MetaKeyProtocolVersion] != nil {
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{id: request}}, ""
	}
	if !g.asking.TryLock() {
		return nil, "accept" // another call shows the link, so only wait
	}
	defer g.asking.Unlock()
	answer, err := session.Elicit(ctx, request)
	if err != nil {
		return nil, ""
	}
	return nil, answer.Action
}

func toolUnavailableBody(name string) ToolErrorBody {
	return ToolErrorBody{
		ErrorCode: codeToolUnavailable,
		Message:   fmt.Sprintf("%s is not available: this OpenGrok server failed the check for it.", name),
		Suggestion: "Use another tool. The resource opengrok://capabilities lists what works and how to enable the rest. " +
			"After a change, the user must restart the OpenGrok MCP server.",
	}
}
