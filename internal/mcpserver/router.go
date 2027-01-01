// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

const (
	codeServerRequired = "SERVER_REQUIRED"
	codeUnknownServer  = "UNKNOWN_SERVER"

	serverField           = "server"
	capabilitiesReference = "opengrok://capabilities"
)

// router serves the servers in the settings file. It reads the file with every
// request, so a change counts without a restart. With one saved server the
// client sees the server of that one. With several, each call names one.
type router struct {
	cfg  config.Config
	open OpenFunc
	// all lists every tool, for the time before a server is known and for
	// several servers. It also has the memory bank of the process.
	all    *Runtime
	client *mcp.Server
	// first offers a page to add a server while none is saved, or is nil.
	first *startupGate
	// manage opens the page for the saved servers in the browser, or is nil.
	manage func() error

	mu      sync.Mutex
	servers []config.SavedServer
	// several stays set until the process ends, also if only one server is
	// left. A client with an old list of tools could otherwise reach the wrong
	// server unnoticed.
	several  bool
	runtimes map[string]*savedRuntime // by ID; opened when first used
	shape    string                   // what clients were last told about
}

type savedRuntime struct {
	*Runtime
	saved *config.Saved
	entry config.SavedServer
}

// OpenFunc connects to a saved server. The runtime calls changed when its tools change.
type OpenFunc func(entry config.SavedServer, saved *config.Saved, changed func()) *Runtime

// NewRouter returns a server for the saved servers. cfg has the settings that
// they share, and open connects to one of them. first offers the page that adds
// the first server, and manage opens the page for all of them in the browser.
// Both are nil if the user may be at another computer.
func NewRouter(cfg config.Config, version string, open OpenFunc, first Login, manage func() error) *mcp.Server {
	cfg = withAllTools(cfg)
	r := &router{
		cfg: cfg, open: open, manage: manage, all: &Runtime{}, runtimes: map[string]*savedRuntime{},
		client: mcp.NewServer(&mcp.Implementation{Name: "opengrok-go-mcp", Version: version}, nil),
	}
	if first != nil {
		r.first = &startupGate{login: first}
	}
	r.all.serve(newMCPServer(cfg, nil, version))
	r.notify()
	r.client.AddReceivingMiddleware(replyLimitMiddleware(cfg.MaxReplyBytes), r.middleware)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.sync(); err != nil {
		log.Printf("opengrok-go-mcp: %v", err)
	}
	return r.client
}

// notify tells clients that the lists changed. The SDK does that when a tool or
// resource is added. Nobody sees these two, since the router answers for them.
func (r *router) notify() {
	r.client.AddTool(&mcp.Tool{Name: "unused", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return nil, errors.New("unused")
		})
	r.client.AddResource(&mcp.Resource{URI: "opengrok://unused", Name: "unused"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return nil, errors.New("unused")
		})
}

// sync reads the settings file. The caller holds mu.
func (r *router) sync() error {
	servers, err := config.LoadServers()
	if err != nil {
		return err
	}
	r.servers, r.several = servers, r.several || len(servers) > 1
	kept := map[string]*savedRuntime{}
	for _, entry := range servers {
		runtime := r.runtimes[entry.ID]
		if runtime == nil || runtime.Retry || !sameConnection(runtime.entry, entry) {
			continue
		}
		runtime.saved.Update(entry.Name, r.several)
		if runtime.Update != nil { // each time, because its login page changes the login too
			runtime.Update(entry)
		}
		runtime.entry = entry
		kept[entry.ID] = runtime
	}
	for id, runtime := range r.runtimes {
		if kept[id] == nil {
			var now config.SavedServer
			if i := slices.IndexFunc(servers, func(s config.SavedServer) bool { return s.ID == id }); i >= 0 {
				now = servers[i]
			}
			runtime.close(now)
		}
	}
	r.runtimes = kept

	shape := "none"
	switch {
	case r.several:
		shape = "several " + config.ServerNames(servers)
	case len(servers) == 1:
		shape = "one " + servers[0].ID
		r.runtime(servers[0]) // its tools are the tools of this server
	}
	if r.shape != "" && r.shape != shape {
		r.notify()
	}
	r.shape = shape
	return nil
}

// sameConnection reports whether only the name or the login differs.
func sameConnection(a, b config.SavedServer) bool {
	a.Name, a.Login, a.HTTPLogin = b.Name, b.Login, b.HTTPLogin
	return a == b
}

// runtime returns the runtime of a server. The caller holds mu.
func (r *router) runtime(entry config.SavedServer) *savedRuntime {
	if runtime := r.runtimes[entry.ID]; runtime != nil {
		return runtime
	}
	saved := config.NewSaved(entry.ID, entry.Name)
	saved.Update(entry.Name, r.several)
	runtime := &savedRuntime{saved: saved, entry: entry, Runtime: r.open(entry, saved, func() {
		if !saved.Several() { // with several, the list does not depend on one of them
			r.notify()
		}
	})}
	r.runtimes[entry.ID] = runtime
	return runtime
}

// only returns the runtime whose lists clients see as they are, or nil if there
// is not exactly one server. The caller holds mu.
func (r *router) only() *savedRuntime {
	if r.several || len(r.servers) != 1 {
		return nil
	}
	return r.runtime(r.servers[0])
}

// pick returns the runtime for a call that names a server, or none. If the call
// cannot run, it returns the reason.
func (r *router) pick(name string, named bool) (runtime *savedRuntime, several bool, problem *ToolErrorBody) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.sync(); err != nil {
		return nil, false, &ToolErrorBody{
			ErrorCode: CodeConfigInvalid,
			Message:   fmt.Sprintf("The saved OpenGrok servers cannot be used: %v.", err),
			Suggestion: "Ask the user to correct that file, or to delete it and save the servers again with the command " +
				"\"opengrok-go-mcp setup <address>\". Then call the tool again; no restart is needed.",
		}
	}
	if len(r.servers) == 0 {
		return nil, false, &ToolErrorBody{
			ErrorCode: codeNoServer,
			Message:   "No OpenGrok server is configured: OPENGROK_MCP_BASE_URL is not set, and no server is saved.",
			Suggestion: "Ask the user to save the address of OpenGrok (such as https://opengrok.example.com/source) with the command " +
				"\"opengrok-go-mcp setup <address>\", which opens a page if a login is needed. Then call the tool again; no restart is needed. " +
				"Or the user can set OPENGROK_MCP_BASE_URL in the MCP client's configuration and restart the OpenGrok MCP server.",
		}
	}
	names := config.ServerNames(r.servers)
	details := map[string]any{"servers": strings.Split(names, ", ")}
	if !named {
		if runtime := r.only(); runtime != nil {
			return runtime, false, nil
		}
		suggestion := "Add the server that the user named. If that is unclear, ask the user, and do not guess: a result from the wrong server looks right. " +
			"If the tool has no field server, your list of tools is old, and the user must reconnect the OpenGrok MCP server."
		if r.cfg.ToolSurface == config.ToolSurfaceGateway {
			suggestion = "It goes next to operation, not into payload. " + suggestion
		}
		return nil, true, &ToolErrorBody{
			ErrorCode: codeServerRequired, Details: details, Suggestion: suggestion,
			Message: fmt.Sprintf("Each call needs the field server, because this MCP server has several OpenGrok servers, or had until now. Servers: %s.", names),
		}
	}
	asked := strings.ToLower(strings.TrimSpace(name))
	i, err := config.FindServer(r.servers, asked)
	if asked == "" || err != nil || i < 0 { // FindServer takes no name for the only server
		page := "the command \"opengrok-go-mcp servers\""
		if r.manage != nil {
			page = "the tool " + serversTool
		}
		return nil, r.several, &ToolErrorBody{
			ErrorCode: codeUnknownServer, Details: details,
			Message: fmt.Sprintf("No OpenGrok server with the name %s is saved. Servers: %s.", strconv.Quote(name), names),
			Suggestion: "Use one of these names. If it is unclear which one the user means, ask, and do not guess. " +
				"The user can add a server on the page that " + page + " opens, or with the command \"opengrok-go-mcp setup <address> --name <name>\"; no restart is needed.",
		}
	}
	return r.runtime(r.servers[i]), r.several, nil
}

// isLocalTool reports whether a tool never calls OpenGrok.
func isLocalTool(name string) bool { return strings.HasPrefix(name, "memory_") }

const (
	discoverTool = "opengrok_discover"
	serversTool  = "opengrok_servers"
)

func serversPageTool() *mcp.Tool {
	no := false
	return &mcp.Tool{
		Name:        serversTool,
		Description: "Open a page in the user's browser to add, change or remove OpenGrok servers, or to log in or out. Only if the user asks.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no},
	}
}

// openServersPage does not return the link: whoever has it can change the
// servers, and the agent reads texts that others wrote.
func (r *router) openServersPage() (mcp.Result, error) {
	if err := r.manage(); err != nil {
		log.Printf("the page for the servers could not be opened: %v", err)
		return structuredToolErrorBodyResult(ToolErrorBody{
			ErrorCode:  CodeConfigInvalid,
			Message:    "The page for the saved OpenGrok servers could not be opened in a browser on the computer where the OpenGrok MCP server runs.",
			Suggestion: "Ask the user to run the command \"opengrok-go-mcp servers\" there. It opens the same page, or shows its link.",
		})
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
		Text: "The page for the saved OpenGrok servers is open in the browser on the computer where the OpenGrok MCP server runs. Tell the user to make the changes there. " +
			"They count from the next call, without a restart.",
	}}}, nil
}

func (r *router) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch req := req.(type) {
		case *mcp.CallToolRequest:
			if req.Params != nil {
				return r.callTool(ctx, method, req)
			}
		case *mcp.ReadResourceRequest:
			if req.Params != nil {
				return r.readResource(ctx, method, req)
			}
		case *mcp.ListToolsRequest, *mcp.ListResourcesRequest, *mcp.ListResourceTemplatesRequest:
			source, servers := r.lists()
			result, err := source.handle(ctx, method, req)
			if err == nil && servers != nil {
				result, err = forSeveral(result, servers)
			}
			if list, ok := result.(*mcp.ListToolsResult); ok && err == nil && r.manage != nil && list.NextCursor == "" {
				longer := *list
				longer.Tools = append(slices.Clone(list.Tools), serversPageTool())
				return &longer, nil
			}
			return result, err
		}
		result, err := next(ctx, method, req)
		switch result := result.(type) {
		case *mcp.InitializeResult:
			if result != nil {
				result.Instructions = r.instructions(ctx)
			}
		case *mcp.DiscoverResult:
			if result != nil {
				result.Instructions = r.instructions(ctx)
			}
		}
		return result, err
	}
}

// lists returns where the lists of tools and resources come from, and the
// servers if clients have to choose one. After an error in the file, the lists
// stay as they are, and calls say what is wrong.
func (r *router) lists() (*Runtime, []config.SavedServer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.sync()
	if runtime := r.only(); runtime != nil {
		return runtime.Runtime, nil
	}
	if !r.several {
		return r.all, nil
	}
	return r.all, append([]config.SavedServer{}, r.servers...)
}

func (r *router) instructions(ctx context.Context) string {
	source, servers := r.lists()
	if servers == nil {
		if source.settle != nil {
			source.settle(ctx)
		}
		text, _ := source.instructions.Load().(string)
		return text
	}
	text := severalInstructions(r.cfg, servers)
	if r.manage != nil {
		text += "\nTo add, change or remove an OpenGrok server, call " + serversTool + " if the user asks for it. It opens a page in their browser."
	}
	return text
}

func (r *router) callTool(ctx context.Context, method string, req *mcp.CallToolRequest) (mcp.Result, error) {
	if r.manage != nil && req.Params.Name == serversTool {
		return r.openServersPage()
	}
	result, err, problem := r.tryTool(ctx, method, req)
	if problem == nil {
		return result, err
	}
	if r.first != nil && problem.ErrorCode == codeNoServer {
		if offer := r.first.login.Offer(); offer.URL != "" {
			problem.ErrorCode, problem.Suggestion = CodeConfigInvalid, offer.Advice
			problem.Details = map[string]any{"add_server_url": offer.URL}
			return r.first.ask(ctx, req, *problem, &offer, serverRequestID, func() (mcp.Result, error, *ToolErrorBody) {
				result, err, problem := r.tryTool(ctx, method, req)
				return result, err, public(problem)
			})
		}
	}
	return structuredToolErrorBodyResult(*public(problem))
}

// codeNoServer is CONFIG_INVALID for clients. Only the router tells it apart.
const codeNoServer = "no server"

func public(problem *ToolErrorBody) *ToolErrorBody {
	if problem != nil && problem.ErrorCode == codeNoServer {
		problem.ErrorCode = CodeConfigInvalid
	}
	return problem
}

// tryTool runs a call, or returns the reason that no server can run it.
func (r *router) tryTool(ctx context.Context, method string, req *mcp.CallToolRequest) (result mcp.Result, err error, problem *ToolErrorBody) {
	if isLocalTool(req.Params.Name) {
		result, err = r.all.handle(ctx, method, req)
		return result, err, nil
	}
	name, named, arguments := takeServer(req.Params.Arguments)
	if named {
		params := *req.Params
		params.Arguments = arguments
		req = &mcp.CallToolRequest{Session: req.Session, Params: &params, Extra: req.Extra, ID: req.ID}
	}
	if req.Params.Name == discoverTool {
		if source, servers := r.lists(); servers != nil {
			result, err = source.handle(ctx, method, req) // the operations are the same for each server
			return result, err, nil
		}
	}
	runtime, several, problem := r.pick(name, named)
	if problem != nil {
		return nil, nil, problem
	}
	result, err = runtime.handle(ctx, method, req)
	if call, ok := result.(*mcp.CallToolResult); ok && call != nil && err == nil && several {
		result, err = addServer(call, runtime.saved)
	}
	return result, err, nil
}

// takeServer removes the field server from the arguments of a call.
func takeServer(arguments json.RawMessage) (name string, named bool, rest json.RawMessage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(arguments, &fields) != nil {
		return "", false, arguments // the tool says what is wrong
	}
	value, named := fields[serverField]
	if !named || string(value) == "null" {
		return "", false, arguments
	}
	if json.Unmarshal(value, &name) != nil {
		name = string(value) + " (not a text)" // no name has a space
	}
	delete(fields, serverField)
	rest, err := json.Marshal(fields)
	if err != nil {
		return "", false, arguments
	}
	return name, true, rest
}

// addServer puts the name of the server at the top of a result.
func addServer(result *mcp.CallToolResult, saved *config.Saved) (mcp.Result, error) {
	if result.InputRequests != nil {
		return result, nil // a question to the user, not a result
	}
	named := *result
	name := saved.Name()
	if result.StructuredContent != nil {
		structured, ok := result.StructuredContent.(json.RawMessage)
		if !ok {
			var err error
			if structured, err = json.Marshal(result.StructuredContent); err != nil {
				return nil, fmt.Errorf("marshal result: %w", err)
			}
		}
		structured = withServer(structured, name)
		if result.IsError {
			structured = bytes.ReplaceAll(structured, []byte(capabilitiesReference), []byte(saved.ResourceRoot()+"capabilities"))
		}
		named.StructuredContent = structured
	}
	named.Content = make([]mcp.Content, 0, len(result.Content))
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			changed := *text
			if result.IsError {
				changed.Text = "Server " + name + ": " + strings.ReplaceAll(text.Text, capabilitiesReference, saved.ResourceRoot()+"capabilities")
			} else {
				changed.Text = string(withServer([]byte(text.Text), name))
			}
			content = &changed
		}
		named.Content = append(named.Content, content)
	}
	return &named, nil
}

// withServer adds the field server at the start of a JSON object, and keeps the
// rest byte for byte.
func withServer(object []byte, name string) []byte {
	rest, ok := bytes.CutPrefix(object, []byte("{"))
	if !ok {
		return object
	}
	start := `{"` + serverField + `":` + strconv.Quote(name) // a name has no special characters
	if !bytes.HasPrefix(bytes.TrimSpace(rest), []byte("}")) {
		start += ","
	}
	return append([]byte(start), rest...)
}

func (r *router) readResource(ctx context.Context, method string, req *mcp.ReadResourceRequest) (mcp.Result, error) {
	asked := req.Params.URI
	name, rest, named := "", "", false
	if rest, named = strings.CutPrefix(asked, config.ServerResourceRoot); named {
		name, rest, _ = strings.Cut(rest, "/")
		params := *req.Params
		params.URI = "opengrok://" + rest
		req = &mcp.ReadResourceRequest{Session: req.Session, Params: &params, Extra: req.Extra, ID: req.ID}
	}
	runtime, several, problem := r.pick(name, named)
	if problem != nil {
		if problem.ErrorCode == codeServerRequired {
			path, _ := strings.CutPrefix(asked, "opengrok://")
			problem.Suggestion = fmt.Sprintf("Read %s<server>/%s with the server that the user named. If that is unclear, ask the user.", config.ServerResourceRoot, path)
		}
		problem = public(problem)
		return nil, errors.New(problem.ErrorCode + ": " + toolErrorText(*problem))
	}
	result, err := runtime.handle(ctx, method, req)
	if err != nil {
		if several {
			err = fmt.Errorf("server %s: %w", runtime.saved.Name(), err)
		}
		return nil, err
	}
	read, ok := result.(*mcp.ReadResourceResult)
	if !ok || read == nil || !named {
		return result, nil
	}
	renamed := *read
	renamed.Contents = nil
	for _, contents := range read.Contents {
		changed := *contents
		if changed.URI == req.Params.URI {
			changed.URI = asked
		}
		renamed.Contents = append(renamed.Contents, &changed)
	}
	return &renamed, nil
}

// forSeveral changes a list so that clients choose a server.
func forSeveral(result mcp.Result, servers []config.SavedServer) (mcp.Result, error) {
	switch result := result.(type) {
	case *mcp.ListToolsResult:
		changed := *result
		changed.Tools = make([]*mcp.Tool, 0, len(result.Tools))
		for _, tool := range result.Tools {
			named, err := toolWithServer(tool, servers)
			if err != nil {
				return nil, err
			}
			changed.Tools = append(changed.Tools, named)
		}
		return &changed, nil
	case *mcp.ListResourcesResult:
		changed := *result
		changed.Resources = []*mcp.Resource{}
		for _, server := range servers {
			for _, resource := range result.Resources {
				named := *resource
				named.URI = config.ServerResourceRoot + server.Name + "/" + strings.TrimPrefix(resource.URI, "opengrok://")
				named.Name = server.Name + " " + resource.Name
				named.Title = resource.Title + " of " + server.Name
				changed.Resources = append(changed.Resources, &named)
			}
		}
		return &changed, nil
	case *mcp.ListResourceTemplatesResult:
		changed := *result
		changed.ResourceTemplates = []*mcp.ResourceTemplate{}
		for _, template := range result.ResourceTemplates {
			named := *template
			named.URITemplate = config.ServerResourceRoot + "{server}/" + strings.TrimPrefix(template.URITemplate, "opengrok://")
			changed.ResourceTemplates = append(changed.ResourceTemplates, &named)
		}
		return &changed, nil
	}
	return result, nil
}

// toolWithServer adds the field server to the schemas of a copy of tool.
func toolWithServer(tool *mcp.Tool, servers []config.SavedServer) (*mcp.Tool, error) {
	if isLocalTool(tool.Name) || tool.Name == discoverTool {
		return tool, nil
	}
	named := *tool
	named.Description = strings.NewReplacer(
		capabilitiesReference, config.ServerResourceRoot+"{server}/capabilities",
		noDefaultProject, "Default project: see the instructions, or pass project",
	).Replace(tool.Description)

	input, err := schemaCopy(tool.InputSchema)
	if err != nil {
		return nil, err
	}
	addProperty(input, map[string]any{
		"type":        "string",
		"description": fmt.Sprintf("OpenGrok server that the user means: %s.", cmp.Or(config.ServerNames(servers), "none is saved now")),
	})
	properties, _ := input["properties"].(map[string]any)
	if operation, _ := properties["operation"].(map[string]any); operation != nil && input["oneOf"] != nil { // the enum names them
		operation["description"] = "A server can lack some."
	}
	requireServer(input)
	branches, _ := input["oneOf"].([]any)
	for _, branch := range branches {
		if branch, ok := branch.(map[string]any); ok {
			addProperty(branch, map[string]any{"type": "string"}) // each refuses fields that it does not have
			requireServer(branch)
		}
	}
	named.InputSchema = input

	if tool.OutputSchema != nil {
		output, err := schemaCopy(tool.OutputSchema)
		if err != nil {
			return nil, err
		}
		addProperty(output, map[string]any{"type": "string"})
		named.OutputSchema = output
	}
	return &named, nil
}

func requireServer(schema map[string]any) {
	required, _ := schema["required"].([]any)
	schema["required"] = append([]any{serverField}, required...)
}

func addProperty(schema, property map[string]any) {
	properties, _ := schema["properties"].(map[string]any)
	if properties == nil {
		properties = map[string]any{}
	}
	properties[serverField] = property
	schema["properties"] = properties
}

func schemaCopy(schema any) (map[string]any, error) {
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("copy schema: %w", err)
	}
	var copied map[string]any
	if err := json.Unmarshal(data, &copied); err != nil {
		return nil, fmt.Errorf("copy schema: %w", err)
	}
	return copied, nil
}
