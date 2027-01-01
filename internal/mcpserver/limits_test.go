// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// generated is a file with a line of more than a million characters, as in #189.
func generated() (*fakeBackend, string) {
	line := strings.Repeat("<a>", 300_000) + "needle = 1;" + strings.Repeat("<b>", 300_000)
	return &fakeBackend{
		fileContent: "first\n" + line + "\nlast\n",
		searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.js", LineNumber: 2, Snippet: &line, MatchStart: 900_000, MatchEnd: 900_006},
		}},
		definitions: map[string][]opengrok.Definition{"platform:a.js": {{Symbol: "needle", Type: "variable", Line: 2, Text: line}}},
	}, line
}

func TestVeryLongLineOnAllSurfaces(t *testing.T) {
	query, symbol, file := map[string]any{"query": "needle"}, map[string]any{"symbol": "needle"}, map[string]any{"file_path": "a.js"}
	calls := map[string][]struct {
		tool, operation string
		args            map[string]any
		match           bool // the reply has the match, not only the start of the line
	}{
		config.ToolSurfaceCompact: {
			{"opengrok_search", "code", query, true}, {"opengrok_search", "read", query, true},
			{"opengrok_symbols", "references", symbol, true}, {"opengrok_symbols", "find", symbol, true},
			{"opengrok_symbols", "cross_project", map[string]any{"symbol": "needle", "projects": []string{"platform"}}, true},
			{"opengrok_symbols", "list", map[string]any{}, true}, {"opengrok_read", "file", file, false},
			{"opengrok_read", "context", map[string]any{"file_path": "a.js", "line_number": 2}, false},
		},
		config.ToolSurfaceFull: {
			{"search_code", "", query, true}, {"search_and_read", "", query, true}, {"find_symbol_and_references", "", symbol, true}, {"read_file", "", file, false},
		},
		config.ToolSurfaceGateway: {
			{"opengrok_call", "search.code", query, true}, {"opengrok_call", "compound.search_and_read", query, true}, {"opengrok_call", "file.read", file, false},
		},
	}
	for surface, calls := range calls {
		cfg := testConfig()
		cfg.ToolSurface, cfg.AgentProfile, cfg.Capabilities = surface, config.AgentProfileRich, allCapabilities()
		backend, _ := generated()
		session, cleanup := connectMCPServer(t, NewMCPServer(cfg, backend, "test"))
		defer cleanup()
		for _, call := range calls {
			args := map[string]any{}
			for name, value := range call.args {
				args[name] = value
			}
			switch surface {
			case config.ToolSurfaceCompact:
				args["operation"] = call.operation
			case config.ToolSurfaceGateway:
				args = map[string]any{"operation": call.operation, "payload": args}
			}
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: call.tool, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			text := result.Content[0].(*mcp.TextContent).Text
			if result.IsError || len(text) > 60_000 || !strings.Contains(text, warnLinesShortened) || strings.Contains(text, "needle = 1;") != call.match {
				t.Errorf("%s %s %s: %d bytes: %.600s", surface, call.tool, call.operation, len(text), text)
			}
		}
	}
}

func TestLongLineIsCutAroundTheMatch(t *testing.T) {
	backend, line := generated()
	service := NewService(testConfig(), backend)
	out, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Query: "needle"})
	if err != nil || len(out.Results) != 1 {
		t.Fatalf("results = %+v, err = %v", out.Results, err)
	}
	// 1000 characters before the match, and it with 1000 after.
	text := "[899000 characters left out]…" + line[899_000:901_000] + "…["
	snippet, want := text+"the line may go on]", text+"899011 characters left out]"
	if got := out.Results[0]; *got.Snippet != snippet || got.Content != "1|first\n2|"+want+"\n3|last" {
		t.Errorf("snippet = %.80s\ncontent = %.80s", *got.Snippet, got.Content)
	}

	// The warning says how to read another part.
	read, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.js", StartLine: 2, EndLine: 2, StartColumn: 900_001})
	if err != nil || read.Content != "2|[900000 characters left out]…"+line[900_000:902_000]+"…[898011 characters left out]" {
		t.Errorf("content = %.80s, err = %v", read.Content, err)
	}
	if text := read.Warnings[0].Message; !strings.Contains(text, "start_column 902001") {
		t.Errorf("warning = %s", text)
	}
	past, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.js", StartLine: 1, EndLine: 1, StartColumn: 6})
	if err != nil || len(past.Warnings) != 1 || !strings.Contains(past.Warnings[0].Message, "The longest has 5 characters") {
		t.Errorf("column after the end: warnings = %+v, err = %v", past.Warnings, err)
	}
	if _, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.js", StartColumn: -1}); !IsCode(err, codeInvalidLineRange) {
		t.Errorf("negative column: err = %v", err)
	}
}

func TestShortenLineKeepsCharactersWhole(t *testing.T) {
	line := strings.Repeat("é", 100)
	for match, want := range map[int]string{
		0:         "éééé…[96 characters left out]",
		100:       "[48 characters left out]…éééé…[48 characters left out]",
		len(line): "[96 characters left out]…éééé",
	} {
		if got, cut := shortenLine(line, match, 4); got != want || !cut {
			t.Errorf("match at %d: %q, want %q", match, got, want)
		}
	}
	if got, cut := shortenLine("éééé", 0, 4); got != "éééé" || cut {
		t.Errorf("line of the limit = %q, cut = %v", got, cut)
	}
}

// OpenGrok ends a line soon after the last match, so the end of a snippet is not that of the line.
func TestSnippetNeverClaimsToEndTheLine(t *testing.T) {
	if got, cut := shortenSnippet(strings.Repeat("x", 100), 99, 10); got != "[90 characters left out]…"+strings.Repeat("x", 10)+"…[the line may go on]" || !cut {
		t.Errorf("snippet = %q", got)
	}
}

func TestReadsPageByReplySize(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.MaxReplyBytes = 50_000
	lines := make([]string, 300)
	for i := range lines {
		lines[i] = fmt.Sprint(i+1, strings.Repeat("<", 100)) // six bytes each in JSON
	}
	content := strings.Join(lines, "\n") + "\n"
	service := NewService(cfg, &fakeBackend{fileContent: content})
	no := false
	input := FileContextInput{FilePath: "a.html", LineNumbers: &no}
	var got []string
	for {
		out, err := service.GetFileContext(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := json.Marshal(out); len(data) > cfg.MaxReplyBytes {
			t.Errorf("page has %d bytes", len(data))
		}
		got = append(got, out.Content)
		if out.NextCursor == nil {
			break
		}
		if !hasWarning(out.WarningFields, warnReplyLimited) {
			t.Errorf("warnings = %+v, want %s", out.Warnings, warnReplyLimited)
		}
		input.Cursor = out.NextCursor
	}
	if len(got) < 3 || strings.Join(got, "\n") != strings.TrimSuffix(content, "\n") {
		t.Errorf("%d pages do not have the file", len(got))
	}

	window, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.html", LineNumber: 150, Before: 100, After: 100})
	if err != nil || !window.Truncated || window.StartLine >= 150 || window.EndLine <= 150 || !hasWarning(window.WarningFields, warnReplyLimited) {
		t.Errorf("window = %d-%d, warnings = %+v, err = %v, want fewer lines on both sides", window.StartLine, window.EndLine, window.Warnings, err)
	}
}

// Results stay, so that the cursor is right. Only text is left out.
func TestSearchesFitTheReply(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.MaxReplyBytes = 50_000
	backend := &fakeBackend{fileContent: strings.Repeat(strings.Repeat("x", 400)+"\n", 2000)}
	for i := range 20 {
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: 1 + 100*i, Snippet: strPtr("x")})
	}
	backend.searchResult.TotalHits = 1
	out, err := NewService(cfg, backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "x"})
	if err != nil || len(out.Results) != 20 || !hasWarning(out.WarningFields, warnReplyLimited) {
		t.Fatalf("%d results, warnings = %+v, err = %v", len(out.Results), out.Warnings, err)
	}
	if first, last := out.Results[0], out.Results[19]; first.Content == "" || last.Content != "" || last.EndLine != 0 || last.LineNumber != 1901 {
		t.Errorf("first = %d bytes, last = %+v", len(first.Content), last)
	}
	if data, _ := json.Marshal(out); len(data) > cfg.MaxReplyBytes {
		t.Errorf("reply has %d bytes", len(data))
	}

	// Windows that overlap are one text, in the first result. Without it, no result refers to it.
	out, err = NewService(cfg, backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "x", LinesAfter: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Results {
		if r.Content != "" || r.SameContentAsLine != 0 || r.StartLine != 0 {
			t.Fatalf("result = %+v, want none of the text", r)
		}
	}
}

// Whatever has no limit of its own is refused instead of ending the session.
func TestTooLargeReplyIsAnError(t *testing.T) {
	cfg := testConfig()
	cfg.MaxReplyBytes = 50_000
	cfg.Capabilities = allCapabilities()
	cfg.DefaultProject, cfg.Projects = "", nil
	for i := range 50 {
		cfg.Projects = append(cfg.Projects, fmt.Sprint(i, strings.Repeat("p", 1000)))
	}
	session, cleanup := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{}, "test"))
	defer cleanup()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_projects", Arguments: map[string]any{"operation": "list"}})
	if err != nil || !result.IsError || !strings.Contains(fmt.Sprint(result.StructuredContent), codeReplyTooLarge) {
		t.Errorf("result = %.300v, err = %v", result, err)
	}
	if _, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: projectsResourceURI}); err == nil || !strings.Contains(err.Error(), codeReplyTooLarge) {
		t.Errorf("resource: err = %v", err)
	}
}

// The client gets the source as JSON and as text. Both count, and so do errors.
func TestLimitCountsTheWholeReply(t *testing.T) {
	cfg := testConfig()
	cfg.MaxReplyBytes = 50_000
	cfg.Capabilities = allCapabilities()
	hit := strings.Repeat(`"`, 2000)
	backend := &fakeBackend{fileContent: strings.Repeat(hit+"\n", 300)}
	for i := range 20 {
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: 1 + i, Snippet: &hit, Tag: "func"})
	}
	for _, server := range []*mcp.Server{
		NewMCPServer(cfg, backend, "test"),
		NewStartingMCPServer(cfg, backend, "test", func() (config.Config, error) { return cfg, nil }, nil),
	} {
		session, cleanup := connectMCPServer(t, server)
		defer cleanup()
		call := func(tool string, args map[string]any, wantError bool) {
			t.Helper()
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if data, _ := json.Marshal(result); len(data) > cfg.MaxReplyBytes || result.IsError != wantError {
				t.Errorf("%s %v: %d bytes, error = %t: %.300s", tool, args["operation"], len(data), result.IsError, data)
			}
		}
		call("opengrok_read", map[string]any{"operation": "file", "file_path": "a.go"}, false)
		call("opengrok_read", map[string]any{"operation": "context", "file_path": "a.go", "line_number": 100, "before": 50, "after": 50}, false)
		call("opengrok_search", map[string]any{"operation": "code", "query": "x"}, false)
		call("opengrok_search", map[string]any{"operation": "read", "query": "x"}, false)
		call("opengrok_symbols", map[string]any{"operation": "find", "symbol": "x"}, false)
		call("opengrok_search", map[string]any{"operation": "code", "query": "\"" + strings.Repeat("q ", 3000) + "\""}, false)
		if _, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "opengrok://" + strings.Repeat("<", 12_000)}); err == nil || len(err.Error()) > 1000 || !strings.Contains(err.Error(), codeReplyTooLarge) {
			t.Errorf("resource: err = %.300v", err)
		}
		call("opengrok_projects", map[string]any{"operation": "files", "project": strings.Repeat("p", 60_000)}, true)
	}
}

// The source can differ a little from the line of the search, and have the text twice.
func TestMatchIsFoundInTheSource(t *testing.T) {
	for name, test := range map[string]struct {
		match lineMatch
		line  string
		want  int
	}{
		"same place":    {lineMatch{4, "b"}, "b a b", 4},
		"closest":       {lineMatch{7, "b"}, "b a  b    b", 5},
		"far away":      {lineMatch{8000, "b"}, "a b a", 2},
		"not there":     {lineMatch{2, "z"}, "abcd", 2},
		"after the end": {lineMatch{9, "z"}, "abcd", 4},
		"none":          {lineMatch{}, "abcd", 0},
	} {
		if got := test.match.in(test.line); got != test.want {
			t.Errorf("%s: %d, want %d", name, got, test.want)
		}
	}

	snippet, source := strings.Repeat("x", 3000)+"needle\t= 1;", strings.Repeat("x", 3000)+"needle    = 1;\n"
	backend := &fakeBackend{fileContent: source, searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.js", LineNumber: 1, Snippet: &snippet, MatchStart: 3000, MatchEnd: 3006},
	}}}
	out, err := NewService(testConfig(), backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "needle"})
	if err != nil || !strings.Contains(out.Results[0].Content, "needle") || strings.Count(strings.Join(warningCodes(out.WarningFields), " "), warnLinesShortened) != 1 {
		t.Errorf("results = %.200v, err = %v", out.Results, err)
	}

	// A hit without a line number is not a commit.
	backend.searchResult.Hits[0].LineNumber = 0
	found, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "needle"})
	if err != nil || found.Results[0].Snippet == nil || len(*found.Results[0].Snippet) > 2100 || !strings.Contains(*found.Results[0].Snippet, "needle") {
		t.Errorf("results = %.200v, err = %v", found.Results, err)
	}
}

// Warnings are only about the lines that the client got.
func TestCutLinesAreThoseReturned(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.MaxReplyBytes = 50_000
	backend := &fakeBackend{fileContent: strings.Repeat(strings.Repeat("x", 1900)+"\n", 13) + strings.Repeat("y", 3000) + "\n"}
	service := NewService(cfg, backend)
	out, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a"})
	if err != nil || out.EndLine >= 14 || hasWarning(out.WarningFields, warnLinesShortened) {
		t.Errorf("lines to %d, warnings = %+v, err = %v", out.EndLine, out.Warnings, err)
	}
	backend.fileContent = strings.Repeat("y", 3000)
	out, err = service.GetFileContext(context.Background(), FileContextInput{FilePath: "a"})
	if err != nil || !out.Truncated || out.NextCursor != nil || out.Hint == nil || !hasWarning(out.WarningFields, warnLinesShortened) {
		t.Errorf("one long line: %+v, err = %v, want truncated without a cursor", out, err)
	}
	out, err = service.GetFileContext(context.Background(), FileContextInput{FilePath: "a", StartColumn: math.MaxInt})
	if err != nil || out.Truncated || len(out.Warnings) == 0 || strings.Contains(out.Warnings[len(out.Warnings)-1].Message, "-") {
		t.Errorf("largest column: warnings = %+v, err = %v", out.Warnings, err)
	}
	out, err = service.GetFileContext(context.Background(), FileContextInput{FilePath: "a", StartColumn: 1001})
	if err != nil || out.Truncated {
		t.Errorf("rest of the line: truncated = %t, err = %v", out.Truncated, err)
	}
}

// A full page of short lines stays, with less text.
func TestFullPageOfReadResultsFits(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.MaxReplyBytes = 50_000
	line := strings.Repeat("x", 250)
	backend := &fakeBackend{fileContent: strings.Repeat(line+"\n", 80)}
	for i := range 80 {
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: 1 + i, Snippet: &line})
	}
	session, cleanup := connectMCPServer(t, NewMCPServer(cfg, backend, "test"))
	defer cleanup()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_search", Arguments: map[string]any{"operation": "read", "query": "x", "page_size": 80, "response_mode": "compact"}})
	if err != nil || result.IsError {
		t.Fatalf("result = %.300v, err = %v", result, err)
	}
	if text := result.Content[0].(*mcp.TextContent).Text; strings.Count(text, `"line_number"`) != 80 || !strings.Contains(text, warnReplyLimited) {
		t.Errorf("reply = %.600s, want 80 results", text)
	}
}

// One long definition fits, if the references leave room.
func TestFindKeepsALongDefinition(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.MaxReplyBytes = 50_000
	line := "needle" + strings.Repeat("<", 1900)
	no := false
	out, err := NewService(cfg, &fakeBackend{fileContent: line, searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.js", LineNumber: 1, Snippet: &line, Tag: "variable"},
	}}}).FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "needle", IncludeSnippets: &no})
	if err != nil || out.Definition == nil || out.Definition.Content != "1|"+line {
		t.Errorf("definition = %.300v, err = %v", out.Definition, err)
	}
}

func TestOverviewHasFirstLinesOfCommits(t *testing.T) {
	long := strings.Repeat("word ", 100)
	backend := &fakeBackend{fileEntries: []opengrok.FileEntry{
		{Path: "a", Description: "Add a\n\nBecause of b."},
		{Path: "b", Description: "changeset: 1\nsummary: Fix b\n\nMore\nuser: Ada <ada@example.com>"},
		{Path: "c", Description: long},
		{Path: "d", Description: "Fix cache\n\nsummary: details"},
		{Path: "e", Description: strings.Repeat("x", 500)},
		{Path: "f", Description: strings.Repeat("x", maxSummaryLength)},
	}}
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	out, err := NewService(cfg, backend).GetProjectOverview(context.Background(), ProjectOverviewInput{})
	if err != nil || out.TopFiles[0].Description != "Add a" || out.TopFiles[1].Description != "Fix b" || len([]rune(out.TopFiles[2].Description)) > maxSummaryLength ||
		out.TopFiles[3].Description != "Fix cache" || len([]rune(out.TopFiles[4].Description)) != maxSummaryLength ||
		strings.Contains(out.TopFiles[5].Description, "…") {
		t.Errorf("top_files = %+v, err = %v", out.TopFiles, err)
	}
}

func TestFirstToolListWaitsShortlyForOpenGrok(t *testing.T) {
	names := func(delay time.Duration) (text string, took time.Duration) {
		cfg := testConfig()
		release := make(chan struct{})
		time.AfterFunc(delay, func() { close(release) })
		start := time.Now()
		server := NewStartingMCPServer(cfg, &fakeBackend{}, "test", func() (config.Config, error) {
			<-release
			cfg := cfg
			cfg.Capabilities = config.Capabilities{ListProjects: true, SearchCode: true}
			return cfg, nil
		}, nil)
		session, cleanup := connectMCPServer(t, server)
		defer cleanup()
		tools, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		took = time.Since(start)
		data, _ := json.Marshal(tools.Tools)
		return session.InitializeResult().Instructions + string(data), took
	}
	if text, _ := names(50 * time.Millisecond); strings.Contains(text, "opengrok_read") || strings.Contains(text, "overview") || !strings.Contains(text, "opengrok_search") {
		t.Errorf("answer in time: %.500s", text)
	}
	if text, took := names(3 * time.Second); !strings.Contains(text, "opengrok_read") || took < maxListWait || took > 2*time.Second {
		t.Errorf("late answer: after %v: %.500s", took, text)
	}
}
