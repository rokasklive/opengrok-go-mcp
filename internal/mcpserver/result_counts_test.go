// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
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
