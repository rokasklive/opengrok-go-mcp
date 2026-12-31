// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestSearchAndReadResultsOnPageIncludesFailedReads(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 3,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 1, Snippet: strPtr("a")},
				{Project: "platform", FilePath: "src/Gone.swift", LineNumber: 1, Snippet: strPtr("b")},
				{Project: "platform", FilePath: "src/Gone.swift", LineNumber: 3, Snippet: strPtr("c")},
			},
		},
		fileContent: "a\n",
		fileErrors:  map[string]error{"platform:src/Gone.swift": errors.New("not found")},
	}
	service := NewService(testConfig(), backend)

	out, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchAndRead error: %v", err)
	}
	if out.ResultsOnPage != len(out.Results) || len(out.Results) != 3 {
		t.Fatalf("results_on_page = %d, len(results) = %d, want both 3", out.ResultsOnPage, len(out.Results))
	}
	if out.Results[0].Content == "" || out.Results[1].LineNumber != 1 || out.Results[2].LineNumber != 3 {
		t.Fatalf("want readable source followed by both indexed hits, got %+v", out.Results)
	}
	if backend.fileCallCount != 2 || len(out.Warnings) != 1 || out.Warnings[0].Code != warnFileReadFailed ||
		!strings.Contains(out.Warnings[0].Message, "1 result file") {
		t.Fatalf("want two files fetched and one failure, got %d fetches and %+v", backend.fileCallCount, out.Warnings)
	}
}

func TestCompoundReadFailuresAcrossSurfaces(t *testing.T) {
	for _, surface := range []string{config.ToolSurfaceFull, config.ToolSurfaceCompact, config.ToolSurfaceGateway} {
		t.Run(surface, func(t *testing.T) {
			cfg := testConfig()
			cfg.ToolSurface = surface
			backend := &fakeBackend{
				searchResult: opengrok.SearchResult{
					TotalHits: 1,
					Hits: []opengrok.Hit{
						{Project: "platform", FilePath: "example.go", LineNumber: 7, Snippet: strPtr("func Example() {}")},
					},
				},
				fileErr: errors.New("unavailable"),
			}
			session, closeSession := connectMCPServer(t, NewMCPServer(cfg, backend, "test"))
			defer closeSession()

			checkHit := func(t *testing.T, hit SearchAndReadResult, warnings WarningFields) {
				t.Helper()
				if hit.FilePath != "example.go" || hit.LineNumber != 7 || hit.Snippet == nil || *hit.Snippet != "func Example() {}" ||
					hit.Citation.Line != 7 || !strings.HasSuffix(hit.Citation.URL, "/xref/platform/example.go#7") ||
					hit.Content != "" || hit.StartLine != 0 || hit.EndLine != 0 || !hasWarning(warnings, warnFileReadFailed) {
					t.Errorf("want indexed location and snippet without a window, got %+v, warnings %+v", hit, warnings.Warnings)
				}
			}

			t.Run("read", func(t *testing.T) {
				result := callSurfaceSearch(t, session, surface, "search_and_read", "opengrok_search", "read", "compound.search_and_read", map[string]any{"query": "Example"})
				var out SearchAndReadOutput
				decodeSurfaceResult(t, result, surface, &out)
				if result.IsError || len(out.Results) != 1 || out.ResultsOnPage != 1 {
					t.Fatalf("want one indexed hit, got %+v", out)
				}
				checkHit(t, out.Results[0], out.WarningFields)
			})

			t.Run("find", func(t *testing.T) {
				result := callSurfaceSearch(t, session, surface, "find_symbol_and_references", "opengrok_symbols", "find", "compound.find_symbol_and_references", map[string]any{"symbol": "Example"})
				var out FindSymbolAndReferencesOutput
				decodeSurfaceResult(t, result, surface, &out)
				if result.IsError || out.Definition == nil || hasWarning(out.WarningFields, warnNoDefinitionFound) {
					t.Fatalf("want the indexed definition, got %+v", out)
				}
				checkHit(t, *out.Definition, out.WarningFields)
			})
		})
	}
}

func TestSearchCrossProjectReferencesSetsResultsOnPage(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 3,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/A.swift", LineNumber: 1},
				{Project: "platform", FilePath: "src/B.swift", LineNumber: 2},
				{Project: "apps", FilePath: "src/C.swift", LineNumber: 3},
			},
		},
	}
	cfg := testConfig()
	cfg.Projects = []string{"platform", "apps"}
	service := NewService(cfg, backend)

	out, err := service.SearchCrossProjectReferences(context.Background(), CrossProjectReferencesInput{
		Symbol:   "Engine",
		Projects: []string{"platform", "apps"},
	})
	if err != nil {
		t.Fatalf("SearchCrossProjectReferences error: %v", err)
	}
	if out.ResultsOnPage != 3 {
		t.Fatalf("results_on_page = %d, want 3", out.ResultsOnPage)
	}
}

func TestFindSymbolAndReferencesReportsPaginationCounts(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 18,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 42, Snippet: strPtr("final class Engine {}")},
			},
		},
		fileContent: "final class Engine {}\n",
	}
	service := NewService(testConfig(), backend)

	out, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Engine"})
	if err != nil {
		t.Fatalf("FindSymbolAndReferences error: %v", err)
	}
	if out.TotalHits != 18 || out.TotalRefs != 18 {
		t.Fatalf("total_hits = %d, total_references = %d, want both 18", out.TotalHits, out.TotalRefs)
	}
	if out.TotalHitsUnit != "files" || out.TotalRefsUnit != "files" {
		t.Fatalf("units = %q and %q, want files for both", out.TotalHitsUnit, out.TotalRefsUnit)
	}
	if out.ResultsOnPage != len(out.References) || out.ResultsOnPage == 0 {
		t.Fatalf("results_on_page = %d, len(references) = %d, want equal and non-zero", out.ResultsOnPage, len(out.References))
	}
}

// total_hits counts files, so a page with all results says how many they are.
func TestTotalResultsNeedsAllResultsOnThePage(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("func Engine() {}")},
		{Project: "platform", FilePath: "a.go", LineNumber: 5, Snippet: strPtr("func Engine2() {}")},
	}}, fileContent: "func Engine() {}\n", definitions: map[string][]opengrok.Definition{
		"platform:a.go": {{Symbol: "Engine", Type: "func", Line: 1}, {Symbol: "Engine2", Type: "func", Line: 5}},
	}}
	service := NewService(testConfig(), backend)
	ctx := context.Background()
	check := func(name string, onPage int, results *int, want int, next *string, err error) {
		t.Helper()
		total := 0
		if results != nil {
			total = *results
		}
		if err != nil || total != want || want > 0 && onPage != want || (want == 0) != (next != nil) || (results == nil) != (want == 0) {
			t.Errorf("%s: total_results = %d, want %d; results_on_page = %d, next_cursor = %v, %v", name, total, want, onPage, next, err)
		}
	}
	search, err := service.SearchCode(ctx, SearchCodeInput{Query: "Engine"})
	check("search", search.ResultsOnPage, search.TotalResults, 2, search.NextCursor, err)
	list, err := service.ListSymbols(ctx, ListSymbolsInput{})
	check("list", list.ResultsOnPage, list.TotalResults, 2, list.NextCursor, err)
	read, err := service.SearchAndRead(ctx, SearchAndReadInput{Query: "Engine"})
	check("read", read.ResultsOnPage, read.TotalResults, 2, read.NextCursor, err)
	find, err := service.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Symbol: "Engine"})
	check("find", find.ResultsOnPage, find.TotalResults, find.ResultsOnPage, find.NextCursor, err)
	cross, err := service.SearchCrossProjectReferences(ctx, CrossProjectReferencesInput{Symbol: "Engine", Projects: []string{"platform"}})
	check("cross", cross.ResultsOnPage, cross.TotalResults, cross.ResultsOnPage, cross.NextCursor, err)

	first, err := service.SearchCode(ctx, SearchCodeInput{Query: "Engine", PageSize: 1})
	check("first page", first.ResultsOnPage, first.TotalResults, 0, first.NextCursor, err)
	last, err := service.SearchCode(ctx, SearchCodeInput{Query: "Engine", PageSize: 1, Cursor: first.NextCursor})
	if err != nil || last.NextCursor != nil || last.TotalResults != nil {
		t.Errorf("last page: total_results = %d, want none, %v", *last.TotalResults, err)
	}
	firstList, err := service.ListSymbols(ctx, ListSymbolsInput{PageSize: 1})
	check("first list page", firstList.ResultsOnPage, firstList.TotalResults, 0, firstList.NextCursor, err)
}

// If a warning says that matches are missing, there is no total.
func TestTotalResultsIsLeftOutIfMatchesAreMissing(t *testing.T) {
	commits := make([]opengrok.Hit, commitsPerFile)
	for i := range commits {
		commits[i] = opengrok.Hit{Project: "platform", FilePath: "a.go", Snippet: strPtr(fmt.Sprintf("r%d Wed Apr 22 17:24:39 UTC 2026 Ada fix", i))}
	}
	noLine := []opengrok.Hit{{Project: "platform", FilePath: "a.go", Snippet: strPtr("...")}}
	uncertain := []opengrok.Hit{{FilePath: "other/a.go", AttributionUncertain: true, Snippet: strPtr("...")}}
	lines := []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("fix")}}
	for name, tt := range map[string]struct {
		input   SearchCodeInput
		hits    []opengrok.Hit
		content string
		warning string
		want    int
	}{
		"commit limit":       {SearchCodeInput{Query: "fix", Mode: "history"}, commits, "", warnCommitsLimited, -1},
		"fewer commits":      {SearchCodeInput{Query: "fix", Mode: "history"}, commits[1:], "", "", commitsPerFile - 1},
		"first match only":   {SearchCodeInput{Query: `"a(b"`}, noLine, "a(b\na(b\n", warnFirstMatchOnly, -1},
		"single match":       {SearchCodeInput{Query: `"a(b"`}, noLine, "a(b\n", "", 1},
		"position not known": {SearchCodeInput{Query: `"a(b"`}, noLine, "other\n", warnLineNumberUnknown, -1},
		"project not known":  {SearchCodeInput{Query: `"a(b"`}, uncertain, "", warnUncertainAttribution, -1},
		"limit per file":     {SearchCodeInput{Query: "fix", MaxHitsPerFile: 1}, lines, "", "", -1},
		"no results":         {SearchCodeInput{Query: "fix"}, nil, "", warnNoResults, 0},
	} {
		service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: min(len(tt.hits), 1), Hits: tt.hits}, fileContent: tt.content})
		out, err := service.SearchCode(context.Background(), tt.input)
		got := -1 // left out
		if out.TotalResults != nil {
			got = *out.TotalResults
		}
		if err != nil || got != tt.want || tt.warning != "" && !hasWarning(out.WarningFields, tt.warning) {
			t.Errorf("%s: total_results = %d, want %d with %q, %+v, %v", name, got, tt.want, tt.warning, out.Warnings, err)
		}
	}
}

// Without the definitions of a file, a kind filter can miss some of its symbols.
func TestSymbolListHasNoTotalIfNamesAreMissing(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("func Engine() {}")},
		{Project: "platform", FilePath: "b.go", LineNumber: 1, Snippet: strPtr("func Run(steps int) {}")},
	}}, definitions: map[string][]opengrok.Definition{"platform:a.go": {{Symbol: "Engine", Type: "func", Line: 1}}}}
	for _, kind := range []string{"", "func"} {
		out, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{Kind: kind})
		if err != nil || out.TotalResults != nil || !hasWarning(out.WarningFields, warnSymbolNamesMissing) {
			t.Errorf("kind %q: %+v, %v", kind, out, err)
		}
	}
}
