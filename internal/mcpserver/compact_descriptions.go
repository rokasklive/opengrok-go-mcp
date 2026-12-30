// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

const compactEconomyHint = compactAgentProfileHint

const staleCitationHint = "If STALE_SEARCH_HIT appears, read the file to verify the current line before citing it"

const (
	natureClaimID         = "opengrok-nature"
	defaultProjectClaimID = "default-project"
)

var compactOperationBlurbs = map[string]map[string]string{
	"opengrok_projects": {
		"list":     "operation=list returns indexed projects (paginated; pass next_cursor) and index_updated_at, when OpenGrok last updated its index (the whole server, not each project)",
		"files":    "operation=files lists files under an optional path in a project (paginated; pass next_cursor)",
		"overview": "operation=overview returns language breakdown, file/directory counts, and top-level entries — use for \"what languages does project X use?\"",
	},
	"opengrok_search": {
		"code": "operation=code searches text, file paths (mode=path), or commit messages (mode=history). " +
			"Fields such as defs:, path: or date:[20260101 TO 20261231] (last change of the file) work only without mode, or with mode=full_text. " +
			"Provide query and use page_size to limit results per page",
		"read": "operation=read searches and returns file context around matches in one call. " +
			"Provide query and optionally use max_results to cap matches below page_size. " + staleCitationHint,
	},
	"opengrok_symbols": {
		"definitions":     "operation=definitions finds symbol definitions; symbol required",
		"references":      "operation=references finds symbol references; symbol required",
		"find":            "operation=find returns the first definition with surrounding context plus references in one call, and where other definitions are; symbol required. " + staleCitationHint,
		"implementations": "operation=implementations finds candidate implementations (best-effort — OpenGrok has no semantic implementation map); symbol required",
		"cross_project":   "operation=cross_project finds references across projects, grouped by project; symbol required",
		"list":            "operation=list lists the name, kind and line of definitions in a path; optional path_prefix, kind (page-local — heed warning; differs by language: a Go method is a func), file_type; set include_snippets=false for broad sweeps",
	},
	"opengrok_read": {
		"file":    "operation=file returns full file content (paginated via next_cursor when truncated; total_lines always returned); file_path required",
		"outline": "operation=outline lists what a file defines (name, kind, signature, line) — use it before reading a long file, to read only the lines you need; optional kind; file_path required",
		"history": "operation=history lists the commits that changed a file or directory, or the whole project without file_path, newest first (paginated; pass next_cursor); to search commit messages use opengrok_search with mode=history",
		"context": "operation=context returns a line window around line_number (tune with before/after); file_path and line_number required",
	},
}

func compactProjectsDescription(cfg config.Config) string {
	return joinDescriptionParts(
		compactProjectsLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_projects", compactProjectsOperations(cfg)), ". "),
		compactClaimSlot("Supported", defaultProjectClaimID),
		compactProjectsExample(cfg),
		compactDefaultProjectSlot(cfg),
		compactCapabilitiesSlot(),
	)
}

func compactSearchDescription(cfg config.Config) string {
	return joinDescriptionParts(
		compactSearchLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_search", compactSearchOperations(cfg)), ". "),
		compactClaimSlot("Supported syntax", "phrase", "auto-quote", "regex", "field-defs", "field-refs", "field-path"),
		compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph"),
		compactExamplesSlot("phrase", "regex", "field-defs"),
		compactDefaultProjectSlot(cfg),
		compactEconomyHint,
		`Narrow with path_prefix (restrict TO a path) or path_exclude (drop paths, e.g. test vendor/ *_test.go)`,
		`For symbol definitions/references use opengrok_symbols, not this tool`,
		`Surface citation.markdown (a ready [path:line](url) link) for hits you cite, so the user gets a clickable source`,
		compactCapabilitiesSlot(),
	)
}

func compactSymbolsDescription(cfg config.Config) string {
	return joinDescriptionParts(
		compactSymbolsLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_symbols", compactSymbolsOperations(cfg)), ". "),
		compactClaimSlot("Supported syntax", "field-defs", "field-refs"),
		compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph"),
		compactExamplesSlot("field-defs"),
		compactDefaultProjectSlot(cfg),
		compactEconomyHint,
		`Pass a bare symbol name (PaymentProcessor), not quoted`,
		`Surface citation.markdown (a ready [path:line](url) link) when citing a definition or reference`,
		compactCapabilitiesSlot(),
	)
}

func compactReadDescription(cfg config.Config) string {
	content := ""
	if cfg.Capabilities.GetFileContext {
		content = joinDescriptionParts(
			"Use project + file_path (and line_number for context) from a prior search/symbol result",
			"No offset/limit params: page a truncated file (truncated=true) with cursor from next_cursor; for a slice use operation=context with line_number + before/after",
			"Do not WebFetch display_url/raw_url — this tool sends configured auth and falls back to /raw",
			"Surface citation.markdown (a ready [path:line](url) link) as a clickable citation when you answer about the file",
		)
	}
	return joinDescriptionParts(
		compactReadLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_read", compactReadOperations(cfg)), ". "),
		compactClaimSlot("Supported", defaultProjectClaimID),
		compactReadExample(cfg),
		compactDefaultProjectSlot(cfg),
		compactEconomyHint,
		content,
		compactCapabilitiesSlot(),
	)
}

func compactClaimSlot(title string, claimIDs ...string) string {
	parts := make([]string, 0, len(claimIDs))
	for _, claimID := range claimIDs {
		claim := mustClaim(claimID)
		parts = append(parts, claim.AgentClaimText+" (claim_id="+claim.ID+")")
	}
	if len(parts) == 0 {
		return ""
	}
	return title + ": " + strings.Join(parts, " ")
}

func compactExamplesSlot(claimIDs ...string) string {
	parts := make([]string, 0, len(claimIDs))
	for _, claimID := range claimIDs {
		claim := mustClaim(claimID)
		if claim.Example == "" {
			continue
		}
		parts = append(parts, claim.Example+" (claim_id="+claim.ID+")")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Example: " + strings.Join(parts, "; ")
}

// compactProjectsExample renders a copy-pasteable example call that is valid for
// the opengrok_projects schema. It must reference an operation the tool actually
// enables — the default-project claim's example is search-shaped and would name a
// nonexistent operation/field here.
func compactProjectsExample(cfg config.Config) string {
	ops := compactProjectsOperations(cfg)
	switch {
	case operationEnabled(ops, "list"):
		return `Example: {"operation":"list"}`
	case operationEnabled(ops, "overview"):
		project := cfg.DefaultProject
		if project == "" {
			project = "<project>"
		}
		return `Example: {"operation":"overview","project":"` + project + `"}`
	case len(ops) > 0:
		return `Example: {"operation":"` + ops[0] + `"}`
	default:
		return ""
	}
}

// compactReadExample renders a copy-pasteable example call valid for the
// opengrok_read schema; omitting project demonstrates default-project resolution.
func compactReadExample(cfg config.Config) string {
	operations := compactReadOperations(cfg)
	if len(operations) == 0 {
		return ""
	}
	return `Example: {"operation":"` + operations[0] + `","file_path":"src/Engine.swift"}`
}

func operationEnabled(operations []string, operation string) bool {
	for _, op := range operations {
		if op == operation {
			return true
		}
	}
	return false
}

func compactDefaultProjectSlot(cfg config.Config) string {
	if cfg.DefaultProject == "" {
		return "Default project: none configured; pass project explicitly when required"
	}
	return `Default project: omitting project uses "` + cfg.DefaultProject + `" (claim_id=` + defaultProjectClaimID + `)`
}

func compactCapabilitiesSlot() string {
	return "More: the resource opengrok://capabilities lists the enabled operations, and why others are off"
}

func mustClaim(id string) Claim {
	claim, ok := ClaimByID(id)
	if !ok {
		panic("unknown claim ID in compact description: " + id)
	}
	return claim
}

func operationBlurbsForTool(tool string, operations []string) []string {
	blurbs := compactOperationBlurbs[tool]
	out := make([]string, 0, len(operations))
	for _, op := range operations {
		if text, ok := blurbs[op]; ok {
			out = append(out, text)
		}
	}
	return out
}

func joinDescriptionParts(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.HasSuffix(part, ".") {
			part += "."
		}
		out = append(out, part)
	}
	return strings.Join(out, " ")
}
