// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// toolTitles are the names that clients show to people.
var toolTitles = map[string]string{
	"opengrok_projects": "OpenGrok projects",
	"opengrok_search":   "Search code",
	"opengrok_symbols":  "Find symbols",
	"opengrok_read":     "Read files and history",

	"opengrok_discover": "List OpenGrok operations",
	"opengrok_call":     "Call an OpenGrok operation",

	"list_projects":                   "List projects",
	"search_code":                     "Search code",
	"search_and_read":                 "Search and read code",
	"search_symbol_definitions":       "Find symbol definitions",
	"search_symbol_references":        "Find symbol references",
	"find_symbol_and_references":      "Find a symbol and its references",
	"get_file_context":                "Read lines around a line",
	"read_file":                       "Read a file",
	"get_file_outline":                "Outline a file",
	"get_file_history":                "Show commits",
	"list_symbols":                    "List symbols",
	"list_files":                      "List files",
	"get_project_overview":            "Show a project overview",
	"search_implementations":          "Find candidate implementations",
	"search_cross_project_references": "Find references in several projects",
	"memory_set":                      "Store a memory entry",
	"memory_get":                      "Read a memory entry",
	"memory_list":                     "List memory entries",
	"memory_delete":                   "Delete a memory entry",
	"memory_clear":                    "Clear the memory",
}

// maxNamedProjectBytes keeps the instructions under 1,000 characters.
const maxNamedProjectBytes = 200

// serverInstructions tells an agent when to use this server and in which order. Some
// clients load only this and the names of the tools at the start of a session, so it
// names the tools of the surface, and only those that are enabled.
func serverInstructions(cfg config.Config) string {
	parts := []string{
		"OpenGrok searches an index of source code on a server. Use it for code that is not in the local checkout, " +
			"such as another repository, and for searches across repositories. For files in the checkout, use local tools.",
	}
	listProjects, search, symbols, read := "", "", "", ""
	c := cfg.Capabilities
	switch cfg.ToolSurface {
	case config.ToolSurfaceGateway:
		parts = append(parts, "Call opengrok_discover once for the operations, then opengrok_call to run them.")
		listProjects, search, symbols, read = "projects.list", "search.code", "search.definitions", "file.read"
	case config.ToolSurfaceCompact:
		listProjects, search, symbols, read = "opengrok_projects", "opengrok_search", "opengrok_symbols", "opengrok_read"
	default:
		listProjects, search, symbols, read = "list_projects", "search_code", "search_symbol_definitions", "read_file"
	}

	defaultProject := strconv.Quote(cfg.DefaultProject)
	if len(defaultProject) > maxNamedProjectBytes {
		defaultProject = "the configured default"
	}
	var steps []string
	switch {
	case cfg.DefaultProject != "" && c.ListProjects:
		steps = append(steps, fmt.Sprintf("Without project, calls use %s. For other code, name its project. If you do not know it, find it with %s.", defaultProject, listProjects))
	case cfg.DefaultProject != "":
		steps = append(steps, fmt.Sprintf("Without project, calls use %s.", defaultProject))
	case c.ListProjects:
		steps = append(steps, fmt.Sprintf("If you know the project, from the user or an earlier result, skip this step. Otherwise find it with %s. Do not guess it from the name of the local repository.", listProjects))
	}
	switch {
	case c.SearchCode && c.SearchSymbolDefinitions:
		steps = append(steps, fmt.Sprintf("Search for one distinctive identifier with %s, or find where a symbol is defined with %s.", search, symbols))
	case c.SearchCode:
		steps = append(steps, fmt.Sprintf("Search for one distinctive identifier with %s.", search))
	case c.SearchSymbolDefinitions:
		steps = append(steps, fmt.Sprintf("Find where a symbol is defined with %s.", symbols))
	}
	if c.GetFileContext {
		steps = append(steps, fmt.Sprintf("Read the lines around a hit with %s.", read))
	}
	steps = append(steps, "Cite what you use as [path:line](citation.url).")
	for i, step := range steps {
		steps[i] = fmt.Sprintf("%d. %s", i+1, step)
	}
	parts = append(parts, strings.Join(steps, "\n"),
		"It is text search plus ctags symbols, not a call graph, and the indexed copy can be older than the code.")
	return strings.Join(parts, "\n")
}

// severalInstructions are the instructions for a process with several servers.
func severalInstructions(cfg config.Config, servers []config.SavedServer) string {
	defaults, general := defaultProjects(servers), serverInstructions(cfg)
	if defaults != "" {
		general = strings.Replace(general, "1. If you know the project, from", "1. If a default is meant, or you know the project from", 1)
	}
	return fmt.Sprintf("Saved OpenGrok servers: %s. Every call to OpenGrok needs server. Use the one that the user names, and ask if that is unclear. "+
		"Do not try one after the other.%s\n%s", cmp.Or(config.ServerNames(servers), "none"), defaults, general)
}

// maxDefaultProjectsBytes keeps the instructions short with many servers.
const maxDefaultProjectsBytes = 300

// defaultProjects names the default project that is saved for each server. A call
// can use another one: if OpenGrok has only one project, or after a later change.
func defaultProjects(servers []config.SavedServer) string {
	render := func(named []string, left int) string {
		text := ""
		if len(named) > 0 {
			text = " Without project, calls use the saved default: " + strings.Join(named, ", ") + ". Check project in the result."
		}
		if left > 0 {
			text += fmt.Sprintf(" Servers with a default project that is not shown here: %d.", left)
		}
		return text
	}
	var named []string
	left := 0
	for _, server := range servers {
		if server.DefaultProject == "" {
			continue
		}
		more := append(slices.Clone(named), server.Name+" "+strconv.Quote(server.DefaultProject))
		if len(render(more, len(servers))) > maxDefaultProjectsBytes {
			left++
			continue
		}
		named = more
	}
	return render(named, left)
}

// instructionsMiddleware adds the current instructions when a client connects. They
// are no server option, because the tools can change once OpenGrok has answered.
func instructionsMiddleware(instructions *atomic.Value) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			text, _ := instructions.Load().(string)
			switch result := result.(type) {
			case *mcp.InitializeResult:
				if result != nil {
					result.Instructions = text
				}
			case *mcp.DiscoverResult:
				if result != nil {
					result.Instructions = text
				}
			}
			return result, err
		}
	}
}
