// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

func registerFullTools(server *mcp.Server, tools *toolSet, service *Service, cfg config.Config) {
	if cfg.Capabilities.ListProjects {
		addTool(server, tools, &mcp.Tool{
			Name:        "list_projects",
			Description: "List indexed OpenGrok projects. Results are paginated (50 per page); pass next_cursor to retrieve subsequent pages. total_projects is always returned so agents know the full count. With up to 10 projects, newest_commit_at is the newest commit in the indexed copy of each; later changes are not in it.",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input ListProjectsInput) (*mcp.CallToolResult, ListProjectsOutput, error) {
			output, err := service.ListProjects(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.SearchCode {
		addTool(server, tools, &mcp.Tool{
			Name: "search_code",
			Description: joinDescriptionParts(
				"Search reference/base code in OpenGrok (Apache Lucene backend). Omit project unless the user explicitly names an OpenGrok project; do not infer project from the local repository name. Use mode full_text, path, history, definition, or reference; for file-name searches use mode=path (whole names, so cache* for cache_x.go).",
				compactClaimSlot("Nature", natureClaimID),
				`QUERY SYNTAX — wrap multi-word queries in quotes for exact-phrase matching. Unquoted extends PaymentProcessor tokenises into independent terms and returns 1000+ noisy hits; quoted "extends PaymentProcessor" returns ~7 exact hits. This server AUTO-QUOTES bare multi-word queries and text copied from code, such as fmt.Errorf(, by default and notes it in the response warning; pass tokenized:true to search the words as independent terms instead. Use path_exclude to drop matches under a path (e.g. path_exclude=test) and path_prefix to restrict to a path.`,
				compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph"),
				`Inline Lucene fields also work in the query string, in full_text mode only: -path:legacy (exclude), +path:domain (require), defs:ClassName (files that define it), refs:ClassName (files that use it; both return all lines with the name), hist:bugfix (files with such a commit message), date:[20230101 TO 20261231] (file time on the server, not the commit date). GOTCHAS: other modes search fields as text, which the response warning flags; to find commits by date use get_file_history if available, or mode=history with words of the date, such as May AND 2026. A commit found with mode=history links to its file; for a link to the change, use get_file_history on that file if available. Wildcards (* ?) cannot be used inside quoted phrases (this silently matches nothing).`,
				`Use returned file_path/project with read_file instead of fetching display_url/raw_url yourself. When answering about a specific file or class, cite the selected result as [path:line](citation.url) so the user gets a clickable source.`,
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[SearchCodeInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input SearchCodeInput) (*mcp.CallToolResult, SearchOutput, error) {
			output, err := service.SearchCode(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.SearchCode && cfg.Capabilities.GetFileContext {
		addTool(server, tools, &mcp.Tool{
			Name: "search_and_read",
			Description: joinDescriptionParts(
				"Search OpenGrok and read the file content around each match in a single call, reducing round trips. Each line of content starts with its number and |. Lines that matches share come once: same_content_as_line names the result that has them. Uses the same query interface as search_code.",
				staleCitationHint+".",
				compactClaimSlot("Nature", natureClaimID),
				`QUERY SYNTAX — wrap multi-word queries in quotes ("extends PaymentProcessor", not bare multi-word); bare multi-word queries and text copied from code, such as fmt.Errorf(, are auto-quoted by default (usually the most precise match; set tokenized:true only to match words as independent terms instead). Inline Lucene fields work in full_text mode only: -path:legacy, +path:domain, defs:ClassName, date:[20230101 TO 20261231] (file time on the server, not the commit date). Use path_exclude to drop matches under a path. Wildcards cannot be used inside quoted phrases.`,
				compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph"),
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[SearchAndReadInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input SearchAndReadInput) (*mcp.CallToolResult, SearchAndReadOutput, error) {
			output, err := service.SearchAndRead(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.SearchSymbolDefinitions {
		addTool(server, tools, &mcp.Tool{
			Name: "search_symbol_definitions",
			Description: joinDescriptionParts(
				"Search symbol definitions in reference/base OpenGrok code. Pass a bare symbol name (e.g. PaymentProcessor), not quoted. Wildcards work: New*. Omit project unless the user explicitly names an OpenGrok project; do not infer project from the local repository name. Use returned file_path/project with read_file to read the matched file; do not use WebFetch for display_url/raw_url because browser URLs may require auth. When answering about a class/interface, cite the definition as [path:line](citation.url).",
				compactClaimSlot("Nature", natureClaimID),
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[SymbolSearchInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input SymbolSearchInput) (*mcp.CallToolResult, SearchOutput, error) {
			output, err := service.SearchSymbolDefinitions(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.SearchSymbolReferences {
		addTool(server, tools, &mcp.Tool{
			Name: "search_symbol_references",
			Description: joinDescriptionParts(
				"Search symbol references in reference/base OpenGrok code. Pass a bare symbol name (e.g. PaymentProcessor), not quoted. Wildcards work: New*. Omit project unless the user explicitly names an OpenGrok project; do not infer project from the local repository name. Use returned file_path/project with read_file to read the matched file; avoid calling this for broad symbols unless you need many references. If discussing a specific reference, cite it as [path:line](citation.url).",
				referenceKindHint+".",
				compactClaimSlot("Nature", natureClaimID),
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[SymbolSearchInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input SymbolSearchInput) (*mcp.CallToolResult, SearchOutput, error) {
			output, err := service.SearchSymbolReferences(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.SearchSymbolDefinitions && cfg.Capabilities.SearchSymbolReferences && cfg.Capabilities.GetFileContext {
		addTool(server, tools, &mcp.Tool{
			Name: "find_symbol_and_references",
			Description: joinDescriptionParts(
				"Find a symbol's definition (a type before a method or field of the same name) and its paginated references in a single call, and where other definitions are. Pass a bare symbol name such as PaymentProcessor.",
				referenceKindHint+".",
				staleCitationHint+".",
				compactClaimSlot("Nature", natureClaimID),
				compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph"),
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[FindSymbolAndReferencesInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input FindSymbolAndReferencesInput) (*mcp.CallToolResult, FindSymbolAndReferencesOutput, error) {
			output, err := service.FindSymbolAndReferences(ctx, input)
			return nil, output, err
		})
	}
	if cfg.Capabilities.GetFileContext {
		readFile := func(ctx context.Context, req *mcp.CallToolRequest, input FileContextInput) (*mcp.CallToolResult, FileContextOutput, error) {
			output, err := service.GetFileContext(ctx, input)
			return nil, output, err
		}
		addTool(server, tools, &mcp.Tool{
			Name: "get_file_context",
			Description: joinDescriptionParts(
				"Read a line window around a specific line in an OpenGrok file. Pass line_number (e.g. from a search result) to center the window and before/after to size it; if you omit line_number the whole file is returned, but prefer read_file for that. Each line of content starts with its number and |, as in 12|text; line_numbers=false leaves that out. Omit project unless the user explicitly names an OpenGrok project; do not infer project from the local repository name. When answering the user about this file, cite it as [path:line](citation.url).",
				compactEconomyHint,
			),
			Annotations: readOnlyToolAnnotations,
		}, readFile)
		addTool(server, tools, &mcp.Tool{
			Name: "read_file",
			Description: joinDescriptionParts(
				"Read a file from OpenGrok, or its lines from start_line to end_line. Each line of content starts with its number and |, as in 12|text; line_numbers=false leaves that out. Returns up to 500 lines per call; if truncated is true, pass next_cursor to read the next section. total_lines is always returned. Use project and file_path from search results; omit project otherwise unless the user explicitly names one. Do not use WebFetch on display_url/raw_url; this tool sends configured auth and falls back to /raw. For a targeted line window use get_file_context with line_number. When summarizing a class or file, cite it as [path:line](citation.url) in the final answer.",
				compactEconomyHint,
			),
			Annotations: readOnlyToolAnnotations,
		}, readFile)
	}

	if cfg.Capabilities.FileOutline {
		addTool(server, tools, &mcp.Tool{
			Name:        "get_file_outline",
			Description: "List what one file defines: the name, kind, signature, receiver and line of each class, function, field and so on, in source order. A signature has no return type, and ends with … if it goes on in the next line. Use it before reading a long file, then read the lines you need. Kinds come from ctags and differ by language: a Go method is a func. Function parameters are left out unless kind=argument.",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input FileOutlineInput) (*mcp.CallToolResult, FileOutlineOutput, error) {
			output, err := service.GetFileOutline(ctx, input)
			return nil, output, err
		})
	}

	if cfg.Capabilities.FileHistory {
		addTool(server, tools, &mcp.Tool{
			Name:        "get_file_history",
			Description: "List the commits that changed one file or directory, or the whole project if file_path is omitted, newest first: revision, date, author, message and, for a file, the url of the change, otherwise up to 10 of the files it changed there. Use it to learn what changed, when and by whom. To search commit messages across a project, use a code search with mode=history. For the commit behind a single line, read the file with include_annotations=true.",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input FileHistoryInput) (*mcp.CallToolResult, FileHistoryOutput, error) {
			output, err := service.GetFileHistory(ctx, input)
			return nil, output, err
		})
	}

	if cfg.Capabilities.ListSymbols {
		addTool(server, tools, &mcp.Tool{
			Name: "list_symbols",
			Description: joinDescriptionParts(
				`List symbol definitions in OpenGrok, optionally filtered by ctags kind (class, interface, function, method, etc.) and scoped to a path. Use this for structural, architect-oriented queries: "what classes exist in this package?", "find all interfaces under src/api/". Types declared inside functions can be missing, because ctags leaves them out. Combine path_prefix and kind for precise structural inventory. For broad sweeps across a large codebase, set include_snippets=false to reduce token cost — a LARGE_SYMBOL_LIST entry in warnings tells you if the result set is large and how many additional calls full enumeration would require. Results are lean — use read_file or get_file_context to drill into a specific symbol. Omit project unless the user explicitly names one.`,
				compactClaimSlot("Nature", natureClaimID),
				`When kind is set, total_hits is pre-filter scope; heed kind_filter_active and total_hits_scope in the response.`,
				compactEconomyHint,
			),
			InputSchema: inputSchemaForType[ListSymbolsInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input ListSymbolsInput) (*mcp.CallToolResult, ListSymbolsOutput, error) {
			output, err := service.ListSymbols(ctx, input)
			return nil, output, err
		})
	}

	if cfg.Capabilities.ListFiles {
		addTool(server, tools, &mcp.Tool{
			Name:        "list_files",
			Description: "List files in an OpenGrok project directory. Results are paginated; use page_size to control page size and next_cursor for subsequent pages.",
			InputSchema: inputSchemaForType[ListFilesInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input ListFilesInput) (*mcp.CallToolResult, ListFilesOutput, error) {
			output, err := service.ListFiles(ctx, input)
			return nil, output, err
		})
	}

	if cfg.Capabilities.ListFiles {
		addTool(server, tools, &mcp.Tool{
			Name:        "get_project_overview",
			Description: "Get a high-level overview of an OpenGrok project: total file/directory counts, a per-language breakdown (files, lines, and percent per language), top-level directory and file entries, and newest_commit_at, the newest commit in the indexed copy; later changes are not in it. In a large project the counts may be minimums; a warning then says so. Use this to answer questions like \"what languages does this project use?\".",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input ProjectOverviewInput) (*mcp.CallToolResult, ProjectOverviewOutput, error) {
			output, err := service.GetProjectOverview(ctx, input)
			return nil, output, err
		})
	}

	if cfg.Capabilities.SearchSymbolReferences {
		addTool(server, tools, &mcp.Tool{
			Name: "search_implementations",
			Description: joinDescriptionParts(
				"Search candidate implementations and usages of a symbol. Pass a bare symbol name (e.g. PaymentProcessor), not quoted. Delegates to symbol-reference search.",
				referenceKindHint+".",
				compactClaimSlot("Nature", natureClaimID),
				compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph"),
			),
			InputSchema: inputSchemaForType[ImplementationSearchInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input ImplementationSearchInput) (*mcp.CallToolResult, SearchOutput, error) {
			output, err := service.SearchImplementations(ctx, input)
			return nil, output, err
		})

		addTool(server, tools, &mcp.Tool{
			Name:        "search_cross_project_references",
			Description: "Search for references to a symbol across multiple projects, grouped by project for cross-project analysis. Pass a bare symbol name (e.g. PaymentProcessor), not quoted. " + referenceKindHint + ".",
			InputSchema: inputSchemaForType[CrossProjectReferencesInput](cfg),
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input CrossProjectReferencesInput) (*mcp.CallToolResult, CrossProjectReferencesOutput, error) {
			output, err := service.SearchCrossProjectReferences(ctx, input)
			return nil, output, err
		})
	}

	if memoryToolsEnabled(cfg) {
		addTool(server, tools, &mcp.Tool{
			Name:        "memory_set",
			Description: "Store a key-value pair in the server's memory bank. Values persist for the lifetime of the server process.",
		}, func(ctx context.Context, req *mcp.CallToolRequest, input MemorySetInput) (*mcp.CallToolResult, MemorySetOutput, error) {
			output, err := service.MemorySet(ctx, input)
			return nil, output, err
		})

		addTool(server, tools, &mcp.Tool{
			Name:        "memory_get",
			Description: "Retrieve a value from the memory bank by key.",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input MemoryGetInput) (*mcp.CallToolResult, MemoryGetOutput, error) {
			output, err := service.MemoryGet(ctx, input)
			return nil, output, err
		})

		addTool(server, tools, &mcp.Tool{
			Name:        "memory_list",
			Description: "List all entries in the memory bank.",
			Annotations: readOnlyToolAnnotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input MemoryListInput) (*mcp.CallToolResult, MemoryListOutput, error) {
			output, err := service.MemoryList(ctx, input)
			return nil, output, err
		})

		addTool(server, tools, &mcp.Tool{
			Name:        "memory_delete",
			Description: "Delete a key from the memory bank.",
		}, func(ctx context.Context, req *mcp.CallToolRequest, input MemoryDeleteInput) (*mcp.CallToolResult, MemoryDeleteOutput, error) {
			output, err := service.MemoryDelete(ctx, input)
			return nil, output, err
		})

		addTool(server, tools, &mcp.Tool{
			Name:        "memory_clear",
			Description: "Clear all entries from the memory bank.",
		}, func(ctx context.Context, req *mcp.CallToolRequest, input MemoryClearInput) (*mcp.CallToolResult, MemoryClearOutput, error) {
			output, err := service.MemoryClear(ctx, input)
			return nil, output, err
		})
	}
}

func memoryToolsEnabled(cfg config.Config) bool {
	return cfg.Capabilities.Memory && cfg.Transport != config.TransportHTTP
}
