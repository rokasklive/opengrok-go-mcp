// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
	"maps"
	"slices"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// BuildCapabilityReport constructs the agent-facing capability manifest from the
// running process configuration and probed capabilities.
func BuildCapabilityReport(cfg config.Config) config.CapabilityReport {
	var defaultProject *string
	if cfg.DefaultProject != "" {
		dp := cfg.DefaultProject
		defaultProject = &dp
	}
	report := config.CapabilityReport{
		InterfaceVersion: config.ErgonomicsInterfaceVersion,
		ToolSurface:      cfg.ToolSurface,
		AgentProfile:     cfg.AgentProfile,
		ProjectCatalog: config.ProjectCatalogMeta{
			Source:          catalogSourceLabel(cfg.ProjectSource),
			IsSnapshot:      true,
			ProjectCount:    len(cfg.Projects),
			DefaultProject:  defaultProject,
			ProjectRequired: cfg.DefaultProject == "",
		},
	}

	switch cfg.ToolSurface {
	case config.ToolSurfaceCompact:
		report.Tools = compactToolCapabilities(cfg)
	case config.ToolSurfaceGateway:
		report.Tools = []config.ToolCapability{
			{Name: "opengrok_discover", Operations: []string{"discover"}, Summary: "List gateway operations (experimental)."},
			{Name: "opengrok_call", Operations: []string{"call"}, Summary: "Dispatch a gateway operation by name (experimental)."},
		}
	default:
		report.Tools = fullToolCapabilities(cfg)
	}

	report.Gated = gatedCapabilities(cfg)
	return report
}

func catalogSourceLabel(source string) string {
	if source == "" {
		return config.ProjectSourceNone
	}
	return source
}

func compactToolCapabilities(cfg config.Config) []config.ToolCapability {
	out := []config.ToolCapability{}
	if ops := compactProjectsOperations(cfg); len(ops) > 0 {
		out = append(out, config.ToolCapability{
			Name:       "opengrok_projects",
			Operations: ops,
			Summary:    compactToolSummary("opengrok_projects", ops),
		})
	}
	if ops := compactSearchOperations(cfg); len(ops) > 0 {
		out = append(out, config.ToolCapability{
			Name:       "opengrok_search",
			Operations: ops,
			Summary:    compactToolSummary("opengrok_search", ops),
		})
	}
	if ops := compactSymbolsOperations(cfg); len(ops) > 0 {
		out = append(out, config.ToolCapability{
			Name:       "opengrok_symbols",
			Operations: ops,
			Summary:    compactToolSummary("opengrok_symbols", ops),
		})
	}
	if ops := compactReadOperations(cfg); len(ops) > 0 {
		out = append(out, config.ToolCapability{
			Name:       "opengrok_read",
			Operations: ops,
			Summary:    compactToolSummary("opengrok_read", ops),
		})
	}
	return out
}

func fullToolCapabilities(cfg config.Config) []config.ToolCapability {
	type toolSpec struct {
		name    string
		enabled bool
		summary string
	}
	specs := []toolSpec{
		{"list_projects", cfg.Capabilities.ListProjects, "List indexed OpenGrok projects."},
		{"search_code", cfg.Capabilities.SearchCode, "Full-text and path search."},
		{"search_and_read", cfg.Capabilities.SearchCode && cfg.Capabilities.GetFileContext, "Search with inlined file context."},
		{"search_symbol_definitions", cfg.Capabilities.SearchSymbolDefinitions, "Find symbol definitions."},
		{"search_symbol_references", cfg.Capabilities.SearchSymbolReferences, "Find symbol references."},
		{"find_symbol_and_references", cfg.Capabilities.SearchSymbolDefinitions && cfg.Capabilities.SearchSymbolReferences && cfg.Capabilities.GetFileContext, "Definition plus references in one call."},
		{"search_implementations", cfg.Capabilities.SearchSymbolReferences, "Best-effort implementation candidates."},
		{"search_cross_project_references", cfg.Capabilities.SearchSymbolReferences, "Cross-project symbol references."},
		{"list_symbols", cfg.Capabilities.ListSymbols, "List symbol definitions in scope."},
		{"list_files", cfg.Capabilities.ListFiles, "List files in a project path."},
		{"get_project_overview", cfg.Capabilities.ListFiles, "Project scale and language breakdown."},
		{"read_file", cfg.Capabilities.GetFileContext, "Read file content with pagination."},
		{"get_file_outline", cfg.Capabilities.FileOutline, "Names, kinds, signatures and lines of what a file defines."},
		{"get_file_history", cfg.Capabilities.FileHistory, "Commits that changed a file or directory."},
		{"get_file_context", cfg.Capabilities.GetFileContext, "Read a line window in a file."},
		{"memory_set", memoryToolsEnabled(cfg), "Store a value until the server stops."},
		{"memory_get", memoryToolsEnabled(cfg), "Read a stored value."},
		{"memory_list", memoryToolsEnabled(cfg), "List stored values."},
		{"memory_delete", memoryToolsEnabled(cfg), "Delete a stored value."},
		{"memory_clear", memoryToolsEnabled(cfg), "Delete all stored values."},
	}
	out := make([]config.ToolCapability, 0, len(specs))
	for _, spec := range specs {
		if !spec.enabled {
			continue
		}
		out = append(out, config.ToolCapability{
			Name:       spec.name,
			Operations: []string{spec.name},
			Summary:    spec.summary,
		})
	}
	return out
}

// surfaceOperations names all operations of the tool surface as a client calls them.
func surfaceOperations(cfg config.Config) []string {
	var names []string
	switch cfg.ToolSurface {
	case config.ToolSurfaceCompact:
		for _, tool := range compactToolCapabilities(cfg) {
			for _, operation := range tool.Operations {
				names = append(names, tool.Name+" operation="+operation)
			}
		}
	case config.ToolSurfaceGateway:
		names = slices.Sorted(maps.Keys(buildGatewayRegistry(nil, cfg)))
	default:
		for _, tool := range fullToolCapabilities(cfg) {
			names = append(names, tool.Name)
		}
	}
	return names
}

// operationsWithout returns the operations that are missing if only off is turned off.
func operationsWithout(cfg config.Config, off func(*config.Capabilities)) []string {
	if off == nil {
		return nil
	}
	cfg.Capabilities = config.Capabilities{
		ListProjects: true, SearchCode: true, SearchSymbolDefinitions: true, SearchSymbolReferences: true, ListSymbols: true,
		GetFileContext: true, ListFiles: true, FileOutline: true, FileHistory: true,
	}
	all := surfaceOperations(cfg)
	off(&cfg.Capabilities)
	left := surfaceOperations(cfg)
	return slices.DeleteFunc(all, func(name string) bool { return slices.Contains(left, name) })
}

func gatedCapabilities(cfg config.Config) []config.GatedCapability {
	type gate struct {
		name        string
		probe       string // its name in Refused
		enabled     bool
		off         func(*config.Capabilities) // turns off what needs it
		reason      string
		remediation string
	}
	gates := []gate{
		{
			name:        "SearchCode",
			probe:       "search_code",
			enabled:     cfg.Capabilities.SearchCode,
			off:         func(c *config.Capabilities) { c.SearchCode = false },
			reason:      "PROBE_FAILED",
			remediation: "Verify OpenGrok search access. If probes return 401/403, set OPENGROK_MCP_API_TOKEN and restart.",
		},
		{
			name:        "SearchSymbolDefinitions",
			probe:       "search_symbol_definitions",
			enabled:     cfg.Capabilities.SearchSymbolDefinitions,
			off:         func(c *config.Capabilities) { c.SearchSymbolDefinitions, c.ListSymbols = false, false },
			reason:      "PROBE_FAILED",
			remediation: "Verify definition search is enabled on OpenGrok. Set OPENGROK_MCP_API_TOKEN if auth is required and restart.",
		},
		{
			name:        "SearchSymbolReferences",
			probe:       "search_symbol_references",
			enabled:     cfg.Capabilities.SearchSymbolReferences,
			off:         func(c *config.Capabilities) { c.SearchSymbolReferences = false },
			reason:      "PROBE_FAILED",
			remediation: "Verify reference search is enabled on OpenGrok. Set OPENGROK_MCP_API_TOKEN if auth is required and restart.",
		},
		{
			name:        "GetFileContext",
			probe:       "get_file_context",
			enabled:     cfg.Capabilities.GetFileContext,
			off:         func(c *config.Capabilities) { c.GetFileContext = false },
			reason:      "PROBE_FAILED",
			remediation: "Set OPENGROK_MCP_PROBE_FILE to a readable project/path and restart, or fix raw-file access.",
		},
		{
			name:        "FileOutline",
			probe:       "get_file_outline",
			enabled:     cfg.Capabilities.FileOutline,
			off:         func(c *config.Capabilities) { c.FileOutline = false },
			reason:      "PROBE_FAILED",
			remediation: "Verify access to OpenGrok /file/defs. Set OPENGROK_MCP_API_TOKEN if auth is required, or OPENGROK_MCP_PROBE_FILE to an indexed project/path if the checked file no longer exists, and restart.",
		},
		{
			name:        "FileHistory",
			probe:       "get_file_history",
			enabled:     cfg.Capabilities.FileHistory,
			off:         func(c *config.Capabilities) { c.FileHistory = false },
			reason:      "PROBE_FAILED",
			remediation: "Verify access to OpenGrok /history. Set OPENGROK_MCP_API_TOKEN if auth is required, or OPENGROK_MCP_PROBE_FILE to an indexed project/path if the checked file no longer exists, and restart.",
		},
		{
			name:        "ListFiles",
			probe:       "list_files",
			enabled:     cfg.Capabilities.ListFiles,
			off:         func(c *config.Capabilities) { c.ListFiles = false },
			reason:      "PROBE_FAILED",
			remediation: "Verify OpenGrok /list access for the configured project. Set OPENGROK_MCP_API_TOKEN if auth is required and restart.",
		},
	}
	// These work in part without the check, so they are only listed if the login is the reason.
	for _, partial := range [][2]string{{"ProjectList", "list_projects"}, {"ServerSideSort", "server_side_sort"}} {
		gates = append(gates, gate{name: partial[0], probe: partial[1], enabled: !slices.Contains(cfg.Capabilities.Refused, partial[1])})
	}
	out := make([]config.GatedCapability, 0)
	for _, g := range gates {
		if g.enabled {
			continue
		}
		switch {
		case !slices.Contains(cfg.Capabilities.Refused, g.probe):
		case cfg.OpenGrokAuthHeader == "":
			g.reason = "LOGIN_REQUIRED"
			g.remediation = "OpenGrok did not allow this without a login. The user can run \"opengrok-go-mcp login <address>\" (with --http for a server in HTTP mode), or set OPENGROK_MCP_API_TOKEN in the configuration of this MCP server. Then restart the MCP server."
		default:
			g.reason = "LOGIN_REFUSED"
			g.remediation = "OpenGrok refused the current login for this check, or for one before it. The login probably lacks a permission if other requests work. Restart the MCP server after the login or its permissions have changed."
		}
		if cfg.Saved != nil && g.reason != "LOGIN_REFUSED" { // variables with a login or a file do not count
			cause := "This check failed."
			if g.reason == "LOGIN_REQUIRED" {
				cause = "OpenGrok did not allow this without a login."
			}
			command := "opengrok-go-mcp login "
			if cfg.Transport == config.TransportHTTP {
				command += "--http "
			}
			g.remediation = fmt.Sprintf("%s The user can log in with the command \"%s%s\"; no restart is needed for that. "+
				"If a login does not help, OpenGrok does not offer it, or the checked file does not exist any more. Restart the MCP server to check again.", cause, command, cfg.Saved.Name())
			if cfg.OpenGrokAuthHeader != "" { // logged in, and the login was not refused
				g.remediation = "This check failed, but not because of the login. OpenGrok does not offer it, or the checked file does not exist any more. Restart the MCP server to check again."
			}
		}
		if g.name == "ListFiles" && cfg.Capabilities.SearchCode {
			g.remediation += " Until then there is no file list or project overview, but a search with mode=path finds files."
		}
		out = append(out, config.GatedCapability{
			Capability:  g.name,
			Operations:  operationsWithout(cfg, g.off),
			ReasonCode:  g.reason,
			Remediation: g.remediation,
		})
	}
	return out
}
