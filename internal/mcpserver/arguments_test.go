// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// errorBackend answers like OpenGrok 1.14.14 for the symbol Error in a file of this
// repository. Edited: other definitions are left out, and gone.go is made up.
func errorBackend() *fakeBackend {
	hit := func(file string, line int, tag string, snippet *string) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: file, LineNumber: line, Tag: tag, Snippet: snippet}
	}
	return &fakeBackend{
		fileContent: strings.Repeat("x\n", 100),
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
			hit("server.go", 80, "argument", nil),
			hit("server.go", 79, "struct", strPtr("type Error struct {")),
			hit("server.go", 84, "argument", strPtr("func (e *Error) Error() string {")),
			hit("gone.go", 7, "argument", nil),
		}},
		definitions: map[string][]opengrok.Definition{"platform:server.go": {
			{Symbol: "Error", Type: "struct", Text: "type Error struct {", Line: 79},
			{Symbol: "Code", Type: "member", Text: "Code string", Line: 80},
			{Symbol: "Error", Type: "argument", Text: "Codemcpserver.Error", Line: 80},
			{Symbol: "Error", Type: "func", Text: "func (e *Error) Error() string {", Line: 84},
			{Symbol: "Error", Type: "argument", Text: "Errormcpserver.Error", Line: 84},
		}},
	}
}

func resultLines(results []Result) string {
	var lines []string
	for _, r := range results {
		snippet := "null"
		if r.Snippet != nil {
			snippet = *r.Snippet
		}
		lines = append(lines, fmt.Sprintf("%d %s %s", r.LineNumber, r.Kind, snippet))
	}
	return strings.Join(lines, "\n")
}

func TestDefinitionSearchLeavesOutParameters(t *testing.T) {
	const want = "79 struct type Error struct {\n84 func func (e *Error) Error() string {\n7 argument null"
	for _, symbol := range []string{"Error", "Err*", "/Err.*/", `"Error"`} {
		output, err := NewService(testConfig(), errorBackend()).SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: symbol})
		if err != nil {
			t.Fatal(err)
		}
		if got := resultLines(output.Results); got != want {
			t.Errorf("%s: results =\n%s\nwant\n%s", symbol, got, want)
		}
		if got := warningCodes(output.WarningFields); !slices.Equal(got, []string{warnMembersOmitted, warnSymbolNamesMissing}) {
			t.Errorf("%s: warnings = %v", symbol, got)
		}
	}
}

// Whether a file could be read must not move the start of the next page.
func TestDefinitionPagesDoNotDependOnReads(t *testing.T) {
	backend := errorBackend()
	definitions := backend.definitions
	backend.definitions = nil
	service := NewService(testConfig(), backend)
	first, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error", PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	backend.definitions = definitions
	second, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error", PageSize: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Results) != 2 || len(second.Results) != 2 || second.Results[0].LineNumber != 84 {
		t.Errorf("pages =\n%s\n\n%s", resultLines(first.Results), resultLines(second.Results))
	}
	if hasWarning(second.WarningFields, warnMembersOmitted) {
		t.Error("the second page reports a line of the first")
	}
}

func TestMaxHitsPerFileCountsDefinitionsOnly(t *testing.T) {
	output, err := NewService(testConfig(), errorBackend()).SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error", MaxHitsPerFile: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Results) != 2 || output.Results[0].LineNumber != 79 {
		t.Errorf("results =\n%s\nwant line 79 for server.go", resultLines(output.Results))
	}
}

func TestDefinitionPageWithOnlyParameters(t *testing.T) {
	backend := errorBackend()
	backend.searchResult.TotalHits = 100
	backend.searchResult.Hits = backend.searchResult.Hits[:1]
	output, err := NewService(testConfig(), backend).SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error"})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Results) != 0 || output.NextCursor == nil || !strings.Contains(*output.Warning, "follow next_cursor") {
		t.Errorf("results = %+v, warnings = %+v", output.Results, output.Warnings)
	}
}

func TestFullTextRestoresSnippets(t *testing.T) {
	backend := errorBackend()
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "Error"})
	if err != nil {
		t.Fatal(err)
	}
	want := "80 argument Code string\n79 struct type Error struct {\n84 argument func (e *Error) Error() string {\n7 argument null"
	if got := resultLines(output.Results); got != want {
		t.Errorf("results =\n%s\nwant\n%s", got, want)
	}
	if !hasWarning(output.WarningFields, warnSymbolNamesMissing) {
		t.Errorf("warnings = %+v, want one for gone.go", output.Warnings)
	}
	if n := backend.defsCallCount.Load(); n != 2 {
		t.Errorf("definition requests = %d, want one per file", n)
	}
}

func TestListSymbolsLeavesOutParameters(t *testing.T) {
	for _, tt := range []struct{ symbol, kind, want string }{
		{"Error", "", "79 struct 84 func 7 argument"},
		{"Err*", "", "79 struct 84 func 7 argument"},
		{"/Err.*/", "", "79 struct 84 func 7 argument"},
		{"Error OR Foo", "", "79 struct 84 func 7 argument"},
		{"Error", "argument", "80 argument 7 argument"},
	} {
		output, err := NewService(testConfig(), errorBackend()).ListSymbols(context.Background(), ListSymbolsInput{Symbol: tt.symbol, Kind: tt.kind})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, symbol := range output.Symbols {
			got = append(got, fmt.Sprintf("%d %s", symbol.LineNumber, symbol.Kind))
			if symbol.LineNumber == 80 && (symbol.Snippet == nil || *symbol.Snippet != "Code string") {
				t.Errorf("snippet of line 80 = %v", symbol.Snippet)
			}
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%+v: symbols = %v", tt, got)
		}
		if omitted := hasWarning(output.WarningFields, warnMembersOmitted); omitted != (tt.kind == "") {
			t.Errorf("%+v: MEMBERS_OMITTED = %t", tt, omitted)
		}
	}
}

func TestReferenceSearchChecksKinds(t *testing.T) {
	backend := errorBackend()
	backend.searchResult.Hits = append(backend.searchResult.Hits,
		opengrok.Hit{Project: "platform", FilePath: "server.go", LineNumber: 90, Tag: "argument"},
		opengrok.Hit{Project: "platform", FilePath: "server.go", LineNumber: 91, Tag: "argument", Snippet: strPtr("func Is(err Error) {")})
	backend.definitions["platform:server.go"] = append(backend.definitions["platform:server.go"],
		opengrok.Definition{Symbol: "Next", Type: "member", Text: "Next *Error", Line: 90},
		opengrok.Definition{Symbol: "Is", Type: "func", Text: "func Is(err Error) {", Line: 91})
	for _, symbol := range []string{"Error", "Err*", "/Err.*/"} {
		output, err := NewService(testConfig(), backend).SearchSymbolReferences(context.Background(), SymbolSearchInput{Symbol: symbol})
		if err != nil {
			t.Fatal(err)
		}
		want := "79 struct type Error struct {\n84 func func (e *Error) Error() string {\n7 argument null\n90 argument Next *Error\n91 argument func Is(err Error) {"
		if got := resultLines(output.Results); got != want {
			t.Errorf("%s: results =\n%s\nwant\n%s", symbol, got, want)
		}
		if got := warningCodes(output.WarningFields); !slices.Equal(got, []string{warnMembersOmitted, warnSymbolNamesMissing}) {
			t.Errorf("%s: warnings = %v", symbol, got)
		}
	}
}

// A name far into a line is still a reference.
func TestReferenceOnLongLine(t *testing.T) {
	backend := errorBackend()
	backend.definitions["platform:server.go"][1].Text = "Code " + strings.Repeat("x", 5000) + " Error" + strings.Repeat(" y", 5000)
	output, err := NewService(testConfig(), backend).SearchSymbolReferences(context.Background(), SymbolSearchInput{Symbol: "Error"})
	if err != nil {
		t.Fatal(err)
	}
	if output.Results[0].LineNumber != 80 || !strings.Contains(*output.Results[0].Snippet, " Error y") {
		t.Errorf("first result = %+v, want line 80", output.Results[0])
	}
}

// With syntax that cannot be compared, find must not cite an unrelated function.
func TestUnknownSyntaxIsNotVerified(t *testing.T) {
	backend := &fakeBackend{
		fileContent: "x\n",
		searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "argument", Snippet: strPtr("func Is(err Error) {")},
		}},
		definitions: map[string][]opengrok.Definition{"platform:a.go": {
			{Symbol: "Is", Type: "func", Line: 1}, {Symbol: "Error", Type: "argument", Line: 1},
		}},
	}
	service := NewService(testConfig(), backend)
	search, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Eror~"})
	if err != nil {
		t.Fatal(err)
	}
	if len(search.Results) != 1 || search.Results[0].Kind != "argument" || !hasWarning(search.WarningFields, warnSymbolNamesMissing) {
		t.Errorf("results = %+v, warnings = %+v", search.Results, search.Warnings)
	}
	found, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Eror~"})
	if err != nil {
		t.Fatal(err)
	}
	if found.Definition != nil {
		t.Errorf("definition = %+v, want none", found.Definition)
	}
	list, err := service.ListSymbols(context.Background(), ListSymbolsInput{Symbol: "Eror~"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(list.WarningFields, warnSymbolNamesMissing) {
		t.Errorf("list warnings = %+v", list.Warnings)
	}
}

func TestMaxHitsPerFileWhenReadsFailLater(t *testing.T) {
	backend := errorBackend()
	backend.searchResult.Hits = backend.searchResult.Hits[:3]
	service := NewService(testConfig(), backend)
	first, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error", PageSize: 1, MaxHitsPerFile: 2})
	if err != nil {
		t.Fatal(err)
	}
	backend.definitions = nil
	second, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "Error", Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Results) != 1 || second.Results[0].LineNumber != 84 {
		t.Errorf("second page =\n%s\nwant line 84", resultLines(second.Results))
	}
}

func TestWildcardListHidesArgumentsOnTheirOwnLine(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 2, Tag: "argument", Snippet: strPtr("err Error,")}}},
		definitions:  map[string][]opengrok.Definition{"platform:a.go": {{Symbol: "Error", Type: "argument", Line: 2}}},
	}
	for symbol, want := range map[string]int{"Err*": 0, "Error": 0, "": 1} {
		output, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{Symbol: symbol})
		if err != nil {
			t.Fatal(err)
		}
		if len(output.Symbols) != want {
			t.Errorf("%q: symbols = %+v, want %d", symbol, output.Symbols, want)
		}
	}
}

func TestOmittedWarnings(t *testing.T) {
	member, parameter := opengrok.Hit{}, opengrok.Hit{Snippet: strPtr("x")}
	for _, tt := range []struct {
		hits  []opengrok.Hit
		codes []string
	}{
		{[]opengrok.Hit{member}, []string{warnMembersOmitted}},
		{[]opengrok.Hit{parameter, parameter}, []string{warnParametersOmitted}},
		{[]opengrok.Hit{member, parameter}, []string{warnParametersOmitted, warnMembersOmitted}},
	} {
		for _, emptyPage := range []bool{true, false} {
			warnings := newWarningSet()
			addOmittedWarnings(warnings, "Error", tt.hits, []bool{true, true}[:len(tt.hits)], false, emptyPage)
			if got := warningCodes(warnings.fields()); !slices.Equal(got, tt.codes) {
				t.Errorf("codes = %v, want %v", got, tt.codes)
			}
			for _, w := range warnings.items {
				if strings.Contains(w.Message, "next_cursor") != emptyPage || !strings.Contains(w.Message, "total_hits still counts") {
					t.Errorf("empty page %t: %s", emptyPage, w.Message)
				}
			}
		}
	}
	warnings := newWarningSet()
	addOmittedWarnings(warnings, "Error", []opengrok.Hit{member}, []bool{false}, false, false)
	if len(warnings.items) != 0 {
		t.Errorf("warnings = %+v, want none", warnings.items)
	}
}

func TestSymbolMatcher(t *testing.T) {
	for _, query := range []string{"Eror~", "/Err.*/ OR Foo", "/Foo/ OR /Bar/", "/Err@/", `Er\ror`, "[A TO B]"} {
		if symbolMatcher(query) != nil {
			t.Errorf("symbolMatcher(%q) is not nil", query)
		}
	}
	for _, tt := range []struct {
		query, name string
		want        bool
	}{
		{"Error", "Error", true}, {"Error", "error", false}, {"Error", "ErrorCode", false},
		{"Err*", "ErrorCode", true}, {"/Err.*/", "Error", true}, {"/Err/", "Error", false},
		{`"Error"`, "Error", true}, {"Foo OR Error", "Error", true}, {"Foo OR Bar", "Error", false},
		{`/a\/b/`, "a/b", true},
		{"/Err.*/", "err", true}, {"Err*", "err", true}, {"Err*", "IsCode", false},
		{"my-func", "my-func", true}, {"func", "my-func", true},
	} {
		if got := symbolMatcher(tt.query)(tt.name); got != tt.want {
			t.Errorf("symbolMatcher(%q)(%q) = %t", tt.query, tt.name, got)
		}
	}
}

// A long line from the definitions of a file is cut around the symbol, like any other.
func TestRestoredSnippetKeepsTheSymbol(t *testing.T) {
	text := "Other " + strings.Repeat("x ", 5000) + "Needle" + strings.Repeat(" y", 5000)
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "member"}}},
		definitions:  map[string][]opengrok.Definition{"platform:a.go": {{Symbol: "Other", Type: "member", Line: 1, Text: text}}},
	}
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	out, err := NewService(cfg, backend).SearchCode(context.Background(), SearchCodeInput{Query: "Needle"})
	if err != nil || len(out.Results) != 1 || out.Results[0].Snippet == nil || !strings.Contains(*out.Results[0].Snippet, "Needle") || !hasWarning(out.WarningFields, warnLinesShortened) {
		t.Errorf("results = %+v, warnings = %+v, err = %v", out.Results, out.Warnings, err)
	}
}

func TestLargeSymbolListAdvice(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 136, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "func", Snippet: strPtr("x")},
	}}}
	service := NewService(testConfig(), backend)
	message := func(input ListSymbolsInput) (string, *string) {
		output, err := service.ListSymbols(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range output.Warnings {
			if w.Code == warnLargeSymbolList {
				return w.Message, output.NextCursor
			}
		}
		return "", output.NextCursor
	}
	first, next := message(ListSymbolsInput{Kind: "func", PageSize: 20})
	for _, want := range []string{"136 files", "at least 7 calls at page_size 20", "page_size 100", "as few as 2", "file_type", "set path_prefix"} {
		if !strings.Contains(first, want) {
			t.Errorf("message = %q, want %q", first, want)
		}
	}
	if strings.Contains(first, "kind") {
		t.Errorf("message = %q suggests kind", first)
	}
	if later, _ := message(ListSymbolsInput{Kind: "func", Cursor: next}); later != "" {
		t.Errorf("second page = %q, want no warning", later)
	}
	if largest, _ := message(ListSymbolsInput{PageSize: 100, PathPrefix: "src", FileType: "golang"}); strings.Contains(largest, "as few as") || strings.Contains(largest, "file_type") || !strings.Contains(largest, "narrower path_prefix") {
		t.Errorf("message at the largest page = %q", largest)
	}
}

// OpenGrok can leave out both the source text and the tag of a line.
func TestFullTextRestoresUntaggedLines(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", LineNumber: 1}, {Project: "platform", FilePath: "a.go", LineNumber: 2},
		}},
		definitions: map[string][]opengrok.Definition{"platform:a.go": {{Symbol: "Code", Type: "member", Text: "Code string", Line: 1}}},
	}
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "Error"})
	if err != nil {
		t.Fatal(err)
	}
	if got := output.Results[0].Snippet; got == nil || *got != "Code string" {
		t.Errorf("snippet = %v, want the source line", got)
	}
	if output.Results[1].Snippet != nil || !hasWarning(output.WarningFields, warnSymbolNamesMissing) {
		t.Errorf("second result = %+v, warnings = %+v", output.Results[1], output.Warnings)
	}
}
