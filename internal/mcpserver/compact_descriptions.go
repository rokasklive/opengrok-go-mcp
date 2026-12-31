// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

const compactEconomyHint = compactAgentProfileHint

const staleCitationHint = "If STALE_SEARCH_HIT appears, read the file to verify the current line before citing it"

// referenceKindHint tells the definition of a symbol from its uses.
const referenceKindHint = "References include the definition: a hit with a kind other than argument, such as func, defines the symbol"

// commitLinkHint says where the change of a commit is, which a search cannot link to.
const commitLinkHint = "mode=history links to the file; the history of that file links to the change"

const (
	natureClaimID         = "opengrok-nature"
	defaultProjectClaimID = "default-project"
)

var compactOperationBlurbs = map[string]map[string]string{
	"opengrok_projects": {
		"list":     "operation=list returns indexed projects (paginated; pass next_cursor), index_updated_at, when OpenGrok last updated its index, and, for up to 10 projects, newest_commit_at, the newest commit in the indexed copy of each",
		"files":    "operation=files lists files under an optional path in a project (paginated; pass next_cursor)",
		"overview": "operation=overview returns language breakdown, file/directory counts, and top-level entries — use for \"what languages does project X use?\", and newest_commit_at",
	},
	"opengrok_search": {
		"code": "operation=code searches text, file paths (mode=path: whole names, so cache* for cache_x.go; a directory finds its files), or commit messages (mode=history, one result per commit). " +
			"Fields such as defs:, path: or date:[20260101 TO 20261231] (file time, not commit date) need mode=full_text or none",
		"read": "operation=read searches and returns the numbered lines around matches in one call. Lines that matches share come once: same_content_as_line names the result that has them. " +
			staleCitationHint,
	},
	"opengrok_symbols": {
		"definitions":     "operation=definitions finds symbol definitions; symbol required",
		"references":      "operation=references finds symbol references; symbol required",
		"find":            "operation=find returns the definition (a type before others) with context plus references in one call, and where other definitions are; symbol required. " + staleCitationHint,
		"implementations": "operation=implementations finds candidate implementations (best-effort — OpenGrok has no semantic implementation map); symbol required",
		"cross_project":   "operation=cross_project finds references across projects, grouped by project; symbol required",
		"list":            "operation=list lists the name, kind and line of definitions in a path; optional path_prefix, kind (page-local — heed warnings), file_type; types declared inside functions can be missing; include_snippets=false for broad sweeps",
	},
	"opengrok_read": {
		"file":    "operation=file returns a file, or its lines from start_line to end_line, up to 500 per call; file_path required",
		"outline": "operation=outline lists what a file defines (name, kind, signature without return type, receiver, line) — use it before a long file; optional kind; file_path required",
		"history": "operation=history lists the commits that changed a file or directory, or the whole project without file_path, newest first, with a url of the change for a file, else up to 10 of its files (paginated; pass next_cursor); to search messages use opengrok_search with mode=history",
		"context": "operation=context returns a line window around line_number (tune with before/after); file_path and line_number required",
	},
}

func compactProjectsDescription(cfg config.Config) string {
	return joinDescriptionParts(
		compactProjectsLead(cfg),
		strings.Join(operationBlurbsForTool("opengrok_projects", compactProjectsOperations(cfg)), ". "),
		compactClaimSlot("Supported", defaultProjectClaimID),
		compactProjectsExample(cfg),
		compactDefaultProjectSlot(cfg),
		compactCapabilitiesSlot(),
	)
}

func compactSearchDescription(cfg config.Config) string {
	commits := ""
	if cfg.Capabilities.FileHistory {
		commits = commitLinkHint
	}
	return joinDescriptionParts(
		compactSearchLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_search", compactSearchOperations(cfg)), ". "),
		commits,
		compactClaimSlot("Supported syntax", "phrase", "auto-quote", "regex", "field-defs", "field-refs", "field-path"),
		compactClaimSlot("Unsupported and pitfalls", "bare-regex", "wildcard-in-phrase", "inheritance", "call-graph"),
		compactExamplesSlot("phrase", "regex", "field-defs"),
		compactDefaultProjectSlot(cfg),
		compactEconomyHint,
		`Narrow with path_prefix (restrict TO a path) or path_exclude (drop paths, e.g. test vendor/ *_test.go)`,
		`For symbol definitions/references use opengrok_symbols, not this tool`,
		`Cite hits as [path:line](citation.url), so the user gets a clickable source`,
		compactCapabilitiesSlot(),
	)
}

func compactSymbolsDescription(cfg config.Config) string {
	references := ""
	if cfg.Capabilities.SearchSymbolReferences {
		references = referenceKindHint
	}
	return joinDescriptionParts(
		compactSymbolsLead(cfg),
		compactClaimSlot("Nature", natureClaimID),
		strings.Join(operationBlurbsForTool("opengrok_symbols", compactSymbolsOperations(cfg)), ". "),
		references,
		compactClaimSlot("Unsupported and pitfalls", "inheritance", "call-graph"),
		compactDefaultProjectSlot(cfg),
		`symbol is a bare name without defs: or refs:. Example: PaymentProcessor. Wildcards work: New*`,
		`Cite as [path:line](citation.url); operation=list has display_url instead, with include_links=true`,
		compactCapabilitiesSlot(),
	)
}

func compactReadDescription(cfg config.Config) string {
	content := ""
	if cfg.Capabilities.GetFileContext {
		content = joinDescriptionParts(
			"Use project + file_path (and line_number for context) from a prior search/symbol result",
			"Each line of content starts with its number and |, as in 12|text; cite that number",
			"For a part of a file, use operation=file with start_line and end_line, or operation=context (there is no offset/limit); if truncated=true, pass next_cursor as cursor",
			"Do not WebFetch display_url/raw_url — this tool sends configured auth and falls back to /raw",
			"Cite the file as [path:line](citation.url)",
		)
	}
	return joinDescriptionParts(
		compactReadLead(cfg),
		strings.Join(operationBlurbsForTool("opengrok_read", compactReadOperations(cfg)), ". "),
		compactClaimSlot("Supported", defaultProjectClaimID),
		compactReadExample(cfg),
		compactDefaultProjectSlot(cfg),
		content,
		compactCapabilitiesSlot(),
	)
}

func compactClaimSlot(title string, claimIDs ...string) string {
	parts := make([]string, 0, len(claimIDs))
	for _, claimID := range claimIDs {
		claim := mustClaim(claimID)
		parts = append(parts, claim.AgentClaimText)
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
		parts = append(parts, claim.Example)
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

const noDefaultProject = "Default project: none configured; pass project explicitly when required"

func compactDefaultProjectSlot(cfg config.Config) string {
	if cfg.DefaultProject == "" {
		return noDefaultProject
	}
	return `Default project: omitting project uses "` + cfg.DefaultProject + `"`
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
