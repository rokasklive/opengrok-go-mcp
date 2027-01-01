// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

type gatewayOperation struct {
	Manifest GatewayOperation
	Call     func(context.Context, json.RawMessage) (any, error)
}

// gatewayAlternative is an operation that does what one that is off would do.
type gatewayAlternative struct {
	operation string
	text      string
}

// gatewayOperationAlternatives maps an operation that a server can have off to
// one that can do the same. The alternative is named only when it is enabled.
var gatewayOperationAlternatives = map[string]gatewayAlternative{
	"files.list": {
		operation: "search.code",
		text:      "Use search.code with mode=path to find files.",
	},
}

func buildGatewayRegistry(service *Service, cfg config.Config) map[string]gatewayOperation {
	registry := make(map[string]gatewayOperation)

	if cfg.Capabilities.ListProjects {
		registry["projects.list"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "projects.list",
				Description: "List indexed OpenGrok projects. With up to 10 projects, newest_commit_at is the newest commit in the indexed copy of each; later changes are not in it.",
			},
			Call: gatewayCall(service.ListProjects),
		}
	}

	if cfg.Capabilities.SearchCode {
		registry["search.code"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "search.code",
				Description: joinDescriptionParts("Search code in OpenGrok (full-text, path, history, definition, or reference). mode=path matches whole names, so cache* for cache_x.go.", "Inline fields such as -path:legacy, defs:ClassName or date:[20260101 TO 20261231] (file time on the server, not the commit date) work in full_text mode only.", "A commit found with mode=history links to its file; for a link to the change, use file.history on that file if available.", compactClaimSlot("Nature", natureClaimID), compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph")),
			},
			Call: gatewayCall(service.SearchCode),
		}
	}

	if cfg.Capabilities.SearchSymbolDefinitions {
		registry["search.definitions"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "search.definitions",
				Description: joinDescriptionParts("Search symbol definitions in OpenGrok.", compactClaimSlot("Nature", natureClaimID)),
			},
			Call: gatewayCall(service.SearchSymbolDefinitions),
		}
	}

	if cfg.Capabilities.SearchSymbolReferences {
		registry["search.references"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "search.references",
				Description: joinDescriptionParts("Search symbol references in OpenGrok.", referenceKindHint+".", compactClaimSlot("Nature", natureClaimID)),
			},
			Call: gatewayCall(service.SearchSymbolReferences),
		}
	}

	if cfg.Capabilities.ListSymbols {
		registry["symbols.list"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "symbols.list",
				Description: joinDescriptionParts("List symbol definitions in OpenGrok, optionally filtered by kind and path. Kinds differ by language: a Go method is a func. Types declared inside functions can be missing, because ctags leaves them out.", compactClaimSlot("Nature", natureClaimID)),
			},
			Call: gatewayCall(service.ListSymbols),
		}
	}

	if cfg.Capabilities.ListFiles {
		registry["files.list"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "files.list",
				Description: "List files in an OpenGrok project directory.",
			},
			Call: gatewayCall(service.ListFiles),
		}

		registry["project.overview"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "project.overview",
				Description: "Get project overview with file and directory counts, and newest_commit_at, the newest commit in the indexed copy; later changes are not in it.",
			},
			Call: gatewayCall(service.GetProjectOverview),
		}
	}

	if cfg.Capabilities.SearchSymbolReferences {
		registry["search.implementations"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "search.implementations",
				Description: joinDescriptionParts("Search candidate implementations and usages of a symbol.", referenceKindHint+".", compactClaimSlot("Nature", natureClaimID), compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph")),
			},
			Call: gatewayCall(service.SearchImplementations),
		}

		registry["search.cross_project_references"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "search.cross_project_references",
				Description: "Search symbol references across multiple projects. " + referenceKindHint + ".",
			},
			Call: gatewayCall(service.SearchCrossProjectReferences),
		}
	}

	if cfg.Capabilities.GetFileContext {
		registry["file.read"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "file.read",
				Description: "Read a file from OpenGrok, or its lines from start_line to end_line, up to 500 per call; if truncated is true, pass next_cursor as cursor. Each line of content starts with its number and |, as in 12|text; line_numbers=false leaves that out.",
			},
			Call: gatewayCall(service.GetFileContext),
		}

		registry["file.context"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "file.context",
				Description: "Read a line window around line_number in a file, sized with before and after. Each line of content starts with its number and |, as in 12|text; line_numbers=false leaves that out.",
			},
			Call: gatewayCall(service.GetFileContext),
		}
	}

	if cfg.Capabilities.FileOutline {
		registry["file.outline"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "file.outline",
				Description: "List what one file defines: the name, kind, signature, receiver and line of each class, function, field and so on, in source order. A signature has no return type, and ends with … if it goes on in the next line. Use it before reading a long file, then read the lines you need. Kinds come from ctags and differ by language: a Go method is a func. Function parameters are left out unless kind=argument.",
			},
			Call: gatewayCall(service.GetFileOutline),
		}
	}

	if cfg.Capabilities.FileHistory {
		registry["file.history"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "file.history",
				Description: "List the commits that changed one file or directory, or the whole project if file_path is omitted, newest first: revision, date, author, message and, for a file, the url of the change, otherwise up to 10 of the files it changed there. Use it to learn what changed, when and by whom. To search commit messages across a project, use a code search with mode=history. For the commit behind a single line, read the file with include_annotations=true.",
			},
			Call: gatewayCall(service.GetFileHistory),
		}
	}

	if cfg.Capabilities.SearchCode && cfg.Capabilities.GetFileContext {
		registry["compound.search_and_read"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "compound.search_and_read",
				Description: joinDescriptionParts("Search OpenGrok and read the file content around each match in a single call. Each line of content starts with its number and |. Lines that matches share come once: same_content_as_line names the result that has them.", "Inline fields such as -path:legacy, defs:ClassName or date:[20260101 TO 20261231] (file time on the server, not the commit date) work in full_text mode only.", staleCitationHint+".", compactClaimSlot("Nature", natureClaimID), compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph")),
			},
			Call: gatewayCall(service.SearchAndRead),
		}
	}

	if cfg.Capabilities.SearchSymbolDefinitions && cfg.Capabilities.SearchSymbolReferences && cfg.Capabilities.GetFileContext {
		registry["compound.find_symbol_and_references"] = gatewayOperation{
			Manifest: GatewayOperation{
				Name:        "compound.find_symbol_and_references",
				Description: joinDescriptionParts("Find a symbol's definition (a type before a method or field of the same name) and its paginated references in a single call, and where other definitions are.", referenceKindHint+".", staleCitationHint+".", compactClaimSlot("Nature", natureClaimID), compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph")),
			},
			Call: gatewayCall(service.FindSymbolAndReferences),
		}
	}

	return registry
}

// gatewayCall decodes the payload of an operation and checks its fields, like the
// arguments of a tool.
func gatewayCall[In, Out any](call func(context.Context, In) (Out, error)) func(context.Context, json.RawMessage) (any, error) {
	op := validationForType(reflect.TypeFor[In]())
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		if len(raw) == 0 {
			raw = json.RawMessage("{}")
		}
		var args map[string]json.RawMessage
		var body ToolErrorBody
		invalid := json.Unmarshal(raw, &args) != nil
		if invalid {
			body = invalidFieldTypeBody("payload", "object", jsonTypeName(raw))
		} else {
			body, invalid = op.validate("", args, nil)
		}
		if invalid {
			return nil, &Error{Code: body.ErrorCode, Message: body.Message, Suggestion: body.Suggestion, Details: body.Details}
		}
		var input In
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
		return call(ctx, input)
	}
}

func registerGatewayTools(server *mcp.Server, tools *toolSet, service *Service, cfg config.Config) {
	registry := buildGatewayRegistry(service, cfg)

	addTool(server, tools, &mcp.Tool{
		Name:        "opengrok_discover",
		Description: "List available gateway operations for OpenGrok. Returns the full operation manifest with names and descriptions.",
		Annotations: readOnlyToolAnnotations,
	}, func(ctx context.Context, req *mcp.CallToolRequest, input GatewayDiscoverInput) (*mcp.CallToolResult, GatewayDiscoverOutput, error) {
		operations := make([]GatewayOperation, 0, len(registry))
		names := make([]string, 0, len(registry))
		for name := range registry {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			operations = append(operations, registry[name].Manifest)
		}
		return nil, GatewayDiscoverOutput{Operations: operations}, nil
	})

	addTool(server, tools, &mcp.Tool{
		Name:        "opengrok_call",
		Description: "Call an OpenGrok gateway operation. Use opengrok_discover to list available operations and their payload schemas.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"operation": map[string]any{"type": "string"},
				"payload":   map[string]any{}, // any valid JSON
			},
			"required": []any{"operation"},
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input GatewayCallInput) (*mcp.CallToolResult, GatewayCallOutput, error) {
		op, ok := registry[input.Operation]
		if !ok {
			enabledOps := make([]string, 0, len(registry))
			for name := range registry {
				enabledOps = append(enabledOps, name)
			}
			sort.Strings(enabledOps)
			message := fmt.Sprintf("unknown operation %q; enabled operations: %v. The resource opengrok://capabilities says why others are off.", input.Operation, enabledOps)
			if alternative, ok := gatewayOperationAlternatives[input.Operation]; ok {
				if _, enabled := registry[alternative.operation]; enabled {
					message += " " + alternative.text
				}
			}
			return nil, GatewayCallOutput{}, &Error{
				Code:    codeUnknownOperation,
				Message: message,
			}
		}
		result, err := op.Call(ctx, input.Payload)
		if err != nil {
			return nil, GatewayCallOutput{}, err
		}
		return nil, GatewayCallOutput{
			Operation: input.Operation,
			Result:    result,
		}, nil
	})
}
