// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRealOpenGrokResponses checks tool results on responses captured from a
// real OpenGrok, for code in testdata/sample.
//
// A case with an issue number is a known bug: it must fail until the issue is
// fixed, and the fix removes the number.
func TestRealOpenGrokResponses(t *testing.T) {
	ctx := context.Background()
	h, err := Start(ctx, evalServer(t), "testdata", HarnessOptions{ToolSurface: surfaceFull})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopHarness(t, h) })

	tests := []struct {
		name  string
		issue int
		tool  string
		args  map[string]any
		check func(out map[string]any) error
	}{
		{
			name: "snippet is the source text",
			tool: "search_code",
			args: map[string]any{"query": "refunds"},
			check: func(out map[string]any) error {
				return equal("snippets", column(out, "results", "snippet"), "/** Processes payments & refunds. */")
			},
		},
		{
			name: "phrase has its line",
			tool: "search_code",
			args: map[string]any{"query": "extends PaymentProcessor"},
			check: func(out map[string]any) error {
				return equal("lines", column(out, "results", "line_number"), "4")
			},
		},
		{
			name: "phrase that OpenGrok does not locate has its lines",
			tool: "search_code",
			args: map[string]any{"query": `"if err != nil {"`},
			check: func(out map[string]any) error {
				return equal("lines", column(out, "results", "line_number"), "26")
			},
		},
		{
			name: "definitions include every candidate",
			tool: "search_symbol_definitions",
			args: map[string]any{"symbol": "Error"},
			check: func(out map[string]any) error {
				return equal("lines", column(out, "results", "line_number"), "8", "13")
			},
		},
		{
			name: "functions are listed by kind",
			tool: "list_symbols",
			args: map[string]any{"path_prefix": "src/query.go", "kind": "func"},
			check: func(out map[string]any) error {
				if err := equal("names", column(out, "symbols", "name"), "Error", "Parse", "Run", "Reset"); err != nil {
					return err
				}
				return equal("lines", column(out, "symbols", "line_number"), "13", "17", "24", "35")
			},
		},
		{
			name: "project list has the index time",
			tool: "list_projects",
			args: map[string]any{"project": nil},
			check: func(out map[string]any) error {
				return equal("index_updated_at", []string{fmt.Sprint(out["index_updated_at"])}, "2026-01-03T10:00:00Z")
			},
		},
		{
			name: "history has the commits of a file",
			tool: "get_file_history",
			args: map[string]any{"file_path": "src/query.go"},
			check: func(out map[string]any) error {
				if err := equal("messages", column(out, "commits", "message"),
					"Limit query results\n\nCo-Authored-By: Ada Example", "Add the billing platform"); err != nil {
					return err
				}
				return equal("authors", column(out, "commits", "author"), "Bo Example", "Ada Example")
			},
		},
		{
			name: "annotations are grouped by revision",
			tool: "get_file_context",
			args: map[string]any{"file_path": "src/query.go", "line_number": 20, "before": 5, "after": 5, "include_annotations": true},
			check: func(out map[string]any) error {
				if err := equal("lines", column(out, "annotations", "lines"), "15-21", "22-25"); err != nil {
					return err
				}
				if err := equal("dates", column(out, "annotations", "date"), "2026-01-01", "2026-01-02"); err != nil {
					return err
				}
				return equal("summaries", column(out, "annotations", "summary"), "Add the billing platform", "Limit query results")
			},
		},
		{
			name: "outline lists what a file defines",
			tool: "get_file_outline",
			args: map[string]any{"file_path": "src/Engine.java"},
			check: func(out map[string]any) error {
				return equal("names", column(out, "definitions", "name"), "com.example.platform", "Engine", "config", "Engine", "run")
			},
		},
		{
			name: "find reports other definitions",
			tool: "find_symbol_and_references",
			args: map[string]any{"symbol": "Error"},
			check: func(out map[string]any) error {
				if err := equal("other lines", column(out, "other_definitions", "line_number"), "13"); err != nil {
					return err
				}
				return equal("warnings", column(out, "warnings", "code"), "AMBIGUOUS_SYMBOL")
			},
		},
		{
			name: "root listing has project-relative paths",
			tool: "list_files",
			check: func(out map[string]any) error {
				if text := fmt.Sprint(out); strings.Contains(text, "@") || !strings.Contains(text, "Ada Example") {
					return fmt.Errorf("listing = %s, want the author of the last commit without an email address", text)
				}
				return equal("paths", column(out, "files", "path"), "docs", "src", "README.md")
			},
		},
		{
			name: "subdirectory listing has its files",
			tool: "list_files",
			args: map[string]any{"path": "src"},
			check: func(out map[string]any) error {
				return equal("paths", column(out, "files", "path"),
					"src/Engine.java", "src/EngineFactory.java", "src/PaymentProcessor.java",
					"src/PaymentService.java", "src/RefundProcessor.java", "src/query.go", "src/query_test.go")
			},
		},
		{
			name: "listing accepts slashes around the path",
			tool: "list_files",
			args: map[string]any{"path": "/src/", "page_size": 1},
			check: func(out map[string]any) error {
				return equal("paths", column(out, "files", "path"), "src/Engine.java")
			},
		},
		{
			name: "overview has the top entries",
			tool: "get_project_overview",
			check: func(out map[string]any) error {
				if err := equal("top_dirs", column(out, "top_dirs", "path"), "docs", "src"); err != nil {
					return err
				}
				return equal("top_files", column(out, "top_files", "path"), "README.md")
			},
		},
		{
			name: "overview counts the whole project",
			tool: "get_project_overview",
			check: func(out map[string]any) error {
				return equal("totals", []string{fmt.Sprint(out["total_files"]), fmt.Sprint(out["total_dirs"]), fmt.Sprint(out["truncated"])}, "9", "2", "false")
			},
		},
		{
			name: "overview has every language",
			tool: "get_project_overview",
			check: func(out map[string]any) error {
				return equal("languages", column(out, "languages", "language"), "Java", "Go", "Markdown")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"project": "platform"}
			for name, value := range tt.args {
				args[name] = value
				if value == nil {
					delete(args, name)
				}
			}
			result, err := h.Session().CallTool(ctx, &mcp.CallToolParams{Name: tt.tool, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError {
				t.Fatalf("%s failed: %s", tt.tool, contentText(result))
			}

			err = tt.check(structured(result))
			switch {
			case tt.issue == 0 && err != nil:
				t.Error(err)
			case tt.issue != 0 && err == nil:
				t.Errorf("issue #%d looks fixed: remove its number from this case", tt.issue)
			case tt.issue != 0:
				t.Skipf("known bug, issue #%d: %v", tt.issue, err)
			}
		})
	}
}

// column returns one field of every item in a list, as text.
func column(out map[string]any, list, field string) []string {
	items, _ := out[list].([]any)
	values := []string{}
	for _, item := range items {
		row, _ := item.(map[string]any)
		values = append(values, strings.TrimSpace(fmt.Sprint(row[field])))
	}
	return values
}

func equal(what string, got []string, want ...string) error {
	if !slices.Equal(got, want) {
		return fmt.Errorf("%s = %q, want %q", what, got, want)
	}
	return nil
}
