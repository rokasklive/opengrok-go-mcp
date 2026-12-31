// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestSearchCodeUsesDefaultProjectAndBuildsNextCursor(t *testing.T) {
	backend := &fakeBackend{
		fileContent: strings.Repeat("\n", 41) + "final class Engine {}\n",
		searchResult: opengrok.SearchResult{
			TotalHits: 25,
			Start:     0,
			End:       20,
			Hits: []opengrok.Hit{
				{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 42,
					Snippet:    strPtr("final class Engine {}"),
				},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.Diagnostics = true
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Engine",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if len(backend.searchRequests) != 1 {
		t.Fatalf("backend.Search calls = %d, want 1", len(backend.searchRequests))
	}
	gotReq := backend.searchRequests[0]
	if gotReq.Projects[0] != "platform" {
		t.Fatalf("project = %q, want platform", gotReq.Projects[0])
	}
	if gotReq.Limit != 20 {
		t.Fatalf("limit = %d, want 20", gotReq.Limit)
	}
	if output.NextCursor == nil || *output.NextCursor == "" {
		t.Fatal("NextCursor is empty, want non-empty cursor")
	}
	if len(output.Results) != 1 {
		t.Fatalf("results length = %d, want 1", len(output.Results))
	}
	if output.Results[0].DisplayURL != "https://grok.example.com/source/xref/platform/src/Engine.swift#42" {
		t.Fatalf("display URL = %q", output.Results[0].DisplayURL)
	}
	if output.Results[0].Citation.URL != "https://grok.example.com/source/xref/platform/src/Engine.swift#42" {
		t.Fatalf("Citation.URL = %q, want display URL", output.Results[0].Citation.URL)
	}
}

func TestSearchCodeTreatsBlankCursorAsFirstPage(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.Diagnostics = true
	service := NewService(cfg, backend)
	blankCursor := "   "

	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:  "Engine",
		Cursor: &blankCursor,
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if output.Diagnostics == nil {
		t.Fatal("Diagnostics = nil, want counters when diagnostics are enabled")
	}
	if output.Diagnostics.OffsetUsed != 0 {
		t.Fatalf("OffsetUsed = %d, want first page offset", output.Diagnostics.OffsetUsed)
	}
	if backend.searchRequests[0].Offset != 0 {
		t.Fatalf("request offset = %d, want first page offset", backend.searchRequests[0].Offset)
	}
}

func TestSearchCodeRejectsUnknownConfiguredProject(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = "bam-bam-default"
	cfg.Projects = []string{"bam-bam-default"}
	service := NewService(cfg, &fakeBackend{})

	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Project: "bam-balam-main",
		Query:   "TaskAdaptor",
	})
	if err == nil {
		t.Fatal("SearchCode error is nil, want UNKNOWN_PROJECT")
	}
	if !IsCode(err, "UNKNOWN_PROJECT") {
		t.Fatalf("SearchCode error = %v, want UNKNOWN_PROJECT", err)
	}
	if !strings.Contains(err.Error(), "Omit project and projects to use the default project") {
		t.Fatalf("SearchCode error = %q, want corrective guidance", err.Error())
	}
}

func TestSearchCodeUsesDefaultWhenProjectOmittedWithConfiguredProjects(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}},
	}
	cfg := testConfig()
	cfg.DefaultProject = "bam-bam-default"
	cfg.Projects = []string{"bam-bam-default"}
	service := NewService(cfg, backend)

	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "TaskAdaptor",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if got := backend.searchRequests[0].Projects; len(got) != 1 || got[0] != "bam-bam-default" {
		t.Fatalf("backend projects = %#v, want default configured project", got)
	}
}

func TestSearchCodeReturnsProjectRequired(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = ""
	service := NewService(cfg, &fakeBackend{})

	_, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err == nil {
		t.Fatal("SearchCode error is nil, want PROJECT_REQUIRED")
	}
	if !IsCode(err, "PROJECT_REQUIRED") {
		t.Fatalf("SearchCode error = %v, want PROJECT_REQUIRED", err)
	}
}

func TestSearchCodeProjectRequiredFalseAllowsAllProjectSearch(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 42,
					Snippet:    strPtr("final class Engine {}"),
				},
			},
		},
	}
	cfg := testConfig()
	cfg.ProjectRequired = false
	cfg.DefaultProject = ""
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Engine",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if len(backend.searchRequests) != 1 {
		t.Fatalf("backend.Search calls = %d, want 1", len(backend.searchRequests))
	}
	if len(backend.searchRequests[0].Projects) != 0 {
		t.Fatalf("backend projects = %#v, want empty", backend.searchRequests[0].Projects)
	}
	if output.Project != "" {
		t.Fatalf("Project = %q, want empty", output.Project)
	}
	if len(output.Results) != 1 {
		t.Fatalf("results length = %d, want 1", len(output.Results))
	}
	if output.Results[0].Project != "platform" {
		t.Fatalf("result project = %q, want platform", output.Results[0].Project)
	}
}

func TestSearchCodeProjectRequiredFalseCursorKeepsAllProjectSearch(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 45,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.ProjectRequired = false
	cfg.DefaultProject = ""
	service := NewService(cfg, backend)

	firstPage, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Engine",
	})
	if err != nil {
		t.Fatalf("first SearchCode returned error: %v", err)
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first SearchCode returned nil cursor, want next cursor")
	}

	secondPage, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:  "Engine",
		Cursor: firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("second SearchCode returned error: %v", err)
	}

	gotReq := backend.searchRequests[1]
	if len(gotReq.Projects) != 0 {
		t.Fatalf("backend projects = %#v, want empty", gotReq.Projects)
	}
	if gotReq.Offset != 20 {
		t.Fatalf("offset = %d, want 20", gotReq.Offset)
	}
	if secondPage.Project != "" {
		t.Fatalf("Project = %q, want empty", secondPage.Project)
	}
}

func TestSearchCodeExplicitProjectBeatsDefault(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}},
	}
	cfg := testConfig()
	cfg.DefaultProject = "default"
	service := NewService(cfg, backend)

	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Project: "explicit",
		Query:   "Engine",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	got := backend.searchRequests[0].Projects
	if len(got) != 1 || got[0] != "explicit" {
		t.Fatalf("projects = %#v, want [explicit]", got)
	}
}

func TestSearchCodeCursorSecondPageUsesCursorOffset(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 45,
			Start:     20,
			End:       40,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.Diagnostics = true
	service := NewService(cfg, backend)

	firstPage, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Engine",
	})
	if err != nil {
		t.Fatalf("first SearchCode returned error: %v", err)
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first SearchCode returned nil cursor, want next cursor")
	}

	secondPage, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:  "Engine",
		Cursor: firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("second SearchCode returned error: %v", err)
	}

	gotReq := backend.searchRequests[1]
	if gotReq.Offset != 20 {
		t.Fatalf("offset = %d, want 20", gotReq.Offset)
	}
	if secondPage.Diagnostics == nil {
		t.Fatal("Diagnostics = nil, want counters when diagnostics are enabled")
	}
	if secondPage.Diagnostics.OffsetUsed != 20 {
		t.Fatalf("diagnostics offset = %d, want 20", secondPage.Diagnostics.OffsetUsed)
	}
	if secondPage.Diagnostics.OpenGrokStart != 20 {
		t.Fatalf("diagnostics start = %d, want 20", secondPage.Diagnostics.OpenGrokStart)
	}
	if secondPage.Diagnostics.OpenGrokMaxResults != 20 {
		t.Fatalf("diagnostics max results = %d, want 20", secondPage.Diagnostics.OpenGrokMaxResults)
	}
}

func TestSearchCodeCursorPageSizeIsCapped(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 100,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.PageSizeMax = 50
	service := NewService(cfg, backend)
	encodedCursor, err := cursor.Encode(cursor.State{
		Project:  "platform",
		Projects: []string{"platform"},
		Query:    "Engine",
		Mode:     "full_text",
		Offset:   20,
		PageSize: 500,
	})
	if err != nil {
		t.Fatalf("cursor Encode returned error: %v", err)
	}

	_, err = service.SearchCode(context.Background(), SearchCodeInput{
		Query:  "Engine",
		Cursor: &encodedCursor,
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if backend.searchRequests[0].Limit != 50 {
		t.Fatalf("limit = %d, want capped max 50", backend.searchRequests[0].Limit)
	}
}

func TestSearchCodeTruncatesOverDeliveredHits(t *testing.T) {
	hits := make([]opengrok.Hit, 12)
	for i := range hits {
		hits[i] = opengrok.Hit{Project: "platform", FilePath: "src/Foo.java", LineNumber: i + 1}
	}
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 28, Hits: hits},
	}
	service := NewService(testConfig(), backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:    "foo",
		PageSize: 1,
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if len(output.Results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(output.Results))
	}
	if output.PageSize != 1 {
		t.Fatalf("page_size = %d, want 1", output.PageSize)
	}
	// A cold agent reading this warning must learn that the surplus lines are
	// still reachable and how to reach them. Assert the substance, not a keyword.
	if output.Warning == nil {
		t.Fatal("warning = nil, want truncation notice")
	}
	for _, want := range []string{"matching lines", "page_size", "NOT lost", "next_cursor"} {
		if !strings.Contains(*output.Warning, want) {
			t.Errorf("warning %q should mention %q", *output.Warning, want)
		}
	}
	if len(output.Warnings) == 0 || output.Warnings[0].Code != warnPageSizeTruncated {
		t.Fatalf("warnings = %+v, want PAGE_SIZE_TRUNCATED code", output.Warnings)
	}
}

func TestSearchCodeCursorRejectsMismatchedProjects(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 45,
			Hits:      []opengrok.Hit{},
		},
	}
	service := NewService(testConfig(), backend)

	firstPage, err := service.SearchCode(context.Background(), SearchCodeInput{
		Projects: []string{"platform", "tools"},
		Query:    "Engine",
	})
	if err != nil {
		t.Fatalf("first SearchCode returned error: %v", err)
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first SearchCode returned nil cursor, want next cursor")
	}

	_, err = service.SearchCode(context.Background(), SearchCodeInput{
		Projects: []string{"platform", "other"},
		Query:    "Engine",
		Cursor:   firstPage.NextCursor,
	})
	if err == nil {
		t.Fatal("second SearchCode error is nil, want INVALID_CURSOR")
	}
	if !IsCode(err, "INVALID_CURSOR") {
		t.Fatalf("second SearchCode error = %v, want INVALID_CURSOR", err)
	}
}

func TestSearchSymbolDefinitionsUsesDefinitionModeAndSetsSymbolKind(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 42,
					Snippet:    strPtr("final class Engine {}"),
				},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{
		Symbol: "Engine",
	})
	if err != nil {
		t.Fatalf("SearchSymbolDefinitions returned error: %v", err)
	}

	gotReq := backend.searchRequests[0]
	if gotReq.Mode != opengrok.ModeDefinition {
		t.Fatalf("mode = %q, want definition", gotReq.Mode)
	}
	if gotReq.Query != "Engine" {
		t.Fatalf("query = %q, want Engine", gotReq.Query)
	}
	if output.Results[0].Kind != "" {
		t.Fatalf("kind = %q, want empty string (no ctags tag on this hit)", output.Results[0].Kind)
	}
	if output.Results[0].Symbol == nil || *output.Results[0].Symbol != "Engine" {
		t.Fatalf("symbol = %#v, want Engine", output.Results[0].Symbol)
	}
}

func TestFindSymbolAndReferencesPaginatesReferencesOnly(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 18,
			Hits: []opengrok.Hit{
				{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 42,
					Snippet:    strPtr("final class Engine {}"),
				},
			},
		},
		fileContent: "final class Engine {}\n",
	}
	service := NewService(testConfig(), backend)

	firstPage, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol:   "Engine",
		PageSize: 7,
	})
	if err != nil {
		t.Fatalf("first FindSymbolAndReferences returned error: %v", err)
	}
	if firstPage.Definition == nil {
		t.Fatal("first Definition is nil, want repeated definition context")
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first NextCursor is nil, want reference pagination cursor")
	}

	secondPage, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol: "Engine",
		Cursor: firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("second FindSymbolAndReferences returned error: %v", err)
	}
	if secondPage.Definition == nil {
		t.Fatal("second Definition is nil, want repeated definition context")
	}

	want := []struct {
		mode   opengrok.Mode
		limit  int
		offset int
	}{
		{mode: opengrok.ModeDefinition, limit: 100, offset: 0},
		{mode: opengrok.ModeReference, limit: 7, offset: 0},
		{mode: opengrok.ModeDefinition, limit: 100, offset: 0},
		{mode: opengrok.ModeReference, limit: 7, offset: 7},
	}
	if len(backend.searchRequests) != len(want) {
		t.Fatalf("backend.Search calls = %d, want %d", len(backend.searchRequests), len(want))
	}
	for i, wantReq := range want {
		gotReq := backend.searchRequests[i]
		if gotReq.Mode != wantReq.mode || gotReq.Limit != wantReq.limit || gotReq.Offset != wantReq.offset {
			t.Fatalf(
				"request %d = mode %q limit %d offset %d, want mode %q limit %d offset %d",
				i,
				gotReq.Mode,
				gotReq.Limit,
				gotReq.Offset,
				wantReq.mode,
				wantReq.limit,
				wantReq.offset,
			)
		}
	}
}

func TestFindSymbolAndReferencesRejectsInvalidCursorBeforeDefinitionWork(t *testing.T) {
	invalidCursor := "not-a-valid-cursor!!!"
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 42,
				},
			},
		},
		fileContent: "final class Engine {}\n",
	}
	service := NewService(testConfig(), backend)

	_, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol: "Engine",
		Cursor: &invalidCursor,
	})
	if err == nil {
		t.Fatal("FindSymbolAndReferences error is nil, want INVALID_CURSOR")
	}
	if !IsCode(err, "INVALID_CURSOR") {
		t.Fatalf("FindSymbolAndReferences error = %v, want INVALID_CURSOR", err)
	}
	if len(backend.searchRequests) != 0 {
		t.Fatalf("backend.Search calls = %d, want 0", len(backend.searchRequests))
	}
	if backend.fileCallCount != 0 {
		t.Fatalf("backend.FileContent calls = %d, want 0", backend.fileCallCount)
	}
}

func TestFindSymbolAndReferencesRejectsResponseModeBeforeInvalidCursor(t *testing.T) {
	invalidCursor := "not-a-valid-cursor!!!"
	backend := &fakeBackend{}
	service := NewService(testConfig(), backend)

	_, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol:       "Engine",
		ResponseMode: "invalid",
		Cursor:       &invalidCursor,
	})
	if err == nil {
		t.Fatal("FindSymbolAndReferences error is nil, want INVALID_RESPONSE_MODE")
	}
	if !IsCode(err, "INVALID_RESPONSE_MODE") {
		t.Fatalf("FindSymbolAndReferences error = %v, want INVALID_RESPONSE_MODE", err)
	}
	if len(backend.searchRequests) != 0 {
		t.Fatalf("backend.Search calls = %d, want 0", len(backend.searchRequests))
	}
	if backend.fileCallCount != 0 {
		t.Fatalf("backend.FileContent calls = %d, want 0", backend.fileCallCount)
	}
}

func TestFindSymbolAndReferencesRejectsMismatchedCursorBeforeDefinitionWork(t *testing.T) {
	mismatchedCursor, err := cursor.Encode(cursor.State{
		Project:  "platform",
		Projects: []string{"platform"},
		Query:    "DifferentEngine",
		Mode:     string(opengrok.ModeReference),
		Offset:   7,
		PageSize: 7,
	})
	if err != nil {
		t.Fatalf("cursor Encode returned error: %v", err)
	}

	backend := &fakeBackend{}
	service := NewService(testConfig(), backend)

	_, err = service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol: "Engine",
		Cursor: &mismatchedCursor,
	})
	if err == nil {
		t.Fatal("FindSymbolAndReferences error is nil, want INVALID_CURSOR")
	}
	if !IsCode(err, "INVALID_CURSOR") {
		t.Fatalf("FindSymbolAndReferences error = %v, want INVALID_CURSOR", err)
	}
	if len(backend.searchRequests) != 0 {
		t.Fatalf("backend.Search calls = %d, want 0", len(backend.searchRequests))
	}
	if backend.fileCallCount != 0 {
		t.Fatalf("backend.FileContent calls = %d, want 0", backend.fileCallCount)
	}
}

func TestSearchCodeWarningFiresAboveThreshold(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 501,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if output.Warning == nil {
		t.Fatal("Warning is nil, want non-nil for total_hits > 500")
	}
	if !strings.Contains(*output.Warning, "501") {
		t.Fatalf("Warning = %q, want mention of hit count", *output.Warning)
	}
}

func TestSearchCodeWarningSilentBelowThreshold(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 499,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if output.Warning != nil {
		t.Fatalf("Warning = %q, want nil for total_hits <= 500", *output.Warning)
	}
}

func TestSearchCodeWarningSilentAtExactThreshold(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 500,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if output.Warning != nil {
		t.Fatalf("Warning = %q, want nil for total_hits exactly at threshold", *output.Warning)
	}
}

func TestExpandResultContextsAttachesWindow(t *testing.T) {
	lines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8", "L9", "L10"}
	backend := &fakeBackend{
		fileContent: strings.Join(lines, "\n"),
	}
	cfg := testConfig()
	cfg.ContextBefore = 5
	cfg.ContextAfter = 10
	service := NewService(cfg, backend)

	results := []Result{
		{Project: "platform", FilePath: "src/Foo.java", LineNumber: 6},
	}
	got := service.expandResultContexts(context.Background(), results, cfg.BudgetTiers.Default)
	if got[0].Context == nil {
		t.Fatal("Context is nil, want non-nil")
	}
	if got[0].Context.StartLine != 1 {
		t.Fatalf("StartLine = %d, want 1", got[0].Context.StartLine)
	}
	if got[0].Context.EndLine != 10 {
		t.Fatalf("EndLine = %d, want 10", got[0].Context.EndLine)
	}
	want := numberLines(strings.Join(lines, "\n"), 1, 10)
	if got[0].Context.Content != want {
		t.Fatalf("Content = %q, want %q", got[0].Context.Content, want)
	}
}

func TestExpandResultContextsDeduplicatesFileByProject(t *testing.T) {
	backend := &fakeBackend{
		fileContent: "one\ntwo\nthree\nfour\nfive\n",
	}
	cfg := testConfig()
	cfg.ContextBefore = 1
	cfg.ContextAfter = 1
	cfg.BudgetTiers.Default.ContextBefore = 1
	cfg.BudgetTiers.Default.ContextAfter = 1
	service := NewService(cfg, backend)

	results := []Result{
		{Project: "platform", FilePath: "src/Foo.java", LineNumber: 2},
		{Project: "platform", FilePath: "src/Foo.java", LineNumber: 4},
	}
	got := service.expandResultContexts(context.Background(), results, cfg.BudgetTiers.Default)

	if backend.fileCallCount != 1 {
		t.Fatalf("FileContent called %d times, want 1", backend.fileCallCount)
	}
	if got[0].Context == nil || got[1].Context == nil {
		t.Fatal("expected both results to have Context set")
	}
	if got[0].Context.StartLine != 1 {
		t.Fatalf("result[0].Context.StartLine = %d, want 1", got[0].Context.StartLine)
	}
	if got[1].Context.StartLine != 3 {
		t.Fatalf("result[1].Context.StartLine = %d, want 3", got[1].Context.StartLine)
	}
}

func TestExpandResultContextsDifferentProjectsSamePath(t *testing.T) {
	backend := &fakeBackend{
		fileContents: map[string]string{
			"alpha:src/Foo.java": "alpha-one\nalpha-two\nalpha-three\n",
			"beta:src/Foo.java":  "beta-one\nbeta-two\nbeta-three\n",
		},
	}
	cfg := testConfig()
	cfg.ContextBefore = 0
	cfg.ContextAfter = 0
	cfg.BudgetTiers.Default.ContextBefore = 0
	cfg.BudgetTiers.Default.ContextAfter = 0
	cfg.BudgetTiers.Default.MaxExpandedResults = 10
	cfg.BudgetTiers.Default.MaxExpandedFiles = 5
	service := NewService(cfg, backend)

	results := []Result{
		{Project: "alpha", FilePath: "src/Foo.java", LineNumber: 2},
		{Project: "beta", FilePath: "src/Foo.java", LineNumber: 2},
	}
	got := service.expandResultContexts(context.Background(), results, cfg.BudgetTiers.Default)

	if backend.fileCallCount != 2 {
		t.Fatalf("FileContent called %d times, want 2", backend.fileCallCount)
	}
	if got[0].Context == nil || got[1].Context == nil {
		t.Fatal("expected both results to have Context set")
	}
	if got[0].Context.Content != "2|alpha-two" {
		t.Fatalf("result[0] content = %q, want alpha-two", got[0].Context.Content)
	}
	if got[1].Context.Content != "2|beta-two" {
		t.Fatalf("result[1] content = %q, want beta-two", got[1].Context.Content)
	}
}

func TestExpandResultContextsFetchErrorLeavesContextNil(t *testing.T) {
	backend := &fakeBackend{
		fileContents: map[string]string{
			"platform:src/Good.java": "one\ntwo\nthree\n",
		},
		fileErrors: map[string]error{
			"platform:src/Bad.java": errors.New("not found"),
		},
	}
	cfg := testConfig()
	cfg.ContextBefore = 1
	cfg.ContextAfter = 1
	service := NewService(cfg, backend)

	results := []Result{
		{Project: "platform", FilePath: "src/Bad.java", LineNumber: 1},
		{Project: "platform", FilePath: "src/Good.java", LineNumber: 2},
	}
	got := service.expandResultContexts(context.Background(), results, cfg.BudgetTiers.Default)

	if got[0].Context != nil {
		t.Fatalf("result[0].Context = %+v, want nil (fetch failed)", got[0].Context)
	}
	if got[1].Context == nil {
		t.Fatal("result[1].Context is nil, want non-nil")
	}
}

func TestExpandResultContextsWindowClampsAtFileBoundary(t *testing.T) {
	backend := &fakeBackend{
		fileContent: "one\ntwo\nthree\n",
	}
	cfg := testConfig()
	cfg.ContextBefore = 100
	cfg.ContextAfter = 100
	service := NewService(cfg, backend)

	results := []Result{
		{Project: "platform", FilePath: "src/Foo.java", LineNumber: 2},
	}
	got := service.expandResultContexts(context.Background(), results, cfg.BudgetTiers.Default)

	if got[0].Context == nil {
		t.Fatal("Context is nil")
	}
	if got[0].Context.StartLine != 1 {
		t.Fatalf("StartLine = %d, want 1", got[0].Context.StartLine)
	}
	if got[0].Context.EndLine != 3 {
		t.Fatalf("EndLine = %d, want 3", got[0].Context.EndLine)
	}
}

func TestSearchCodeExpandContextDefaultOn(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 2, Snippet: strPtr("foo")},
			},
		},
		fileContent: "one\ntwo\nthree\n",
	}
	cfg := testConfig()
	cfg.AutoExpandContext = true
	cfg.ContextBefore = 1
	cfg.ContextAfter = 1
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "foo",
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if output.Results[0].Context == nil {
		t.Fatal("Context is nil, want non-nil when AutoExpandContext=true")
	}
}

func TestSearchCodeExpandContextFalseSkipsExpand(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 2, Snippet: strPtr("foo")},
			},
		},
		fileContent: "one\ntwo\nthree\n",
	}
	cfg := testConfig()
	cfg.AutoExpandContext = true
	service := NewService(cfg, backend)

	expandContext := false
	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:         "foo",
		ExpandContext: &expandContext,
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if output.Results[0].Context != nil {
		t.Fatal("Context is non-nil, want nil when ExpandContext=false")
	}
	backend.mu.Lock()
	callCount := backend.fileCallCount
	backend.mu.Unlock()
	if callCount != 0 {
		t.Fatalf("FileContent called %d times, want 0 when ExpandContext=false", callCount)
	}
}

func TestSearchCodeExpandContextTrueOverridesConfigFalse(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 2, Snippet: strPtr("foo")},
			},
		},
		fileContent: "one\ntwo\nthree\n",
	}
	cfg := testConfig()
	cfg.AutoExpandContext = false
	cfg.ContextBefore = 1
	cfg.ContextAfter = 1
	service := NewService(cfg, backend)

	expandContext := true
	output, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:         "foo",
		ExpandContext: &expandContext,
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if output.Results[0].Context == nil {
		t.Fatal("Context is nil, want non-nil when ExpandContext=true overrides config false")
	}
}

func TestSearchSymbolDefinitionsExpandContext(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Bar.java", LineNumber: 1, Snippet: strPtr("class Bar")},
			},
		},
		fileContent: "class Bar {\n}\n",
	}
	cfg := testConfig()
	cfg.AutoExpandContext = true
	cfg.ContextBefore = 0
	cfg.ContextAfter = 1
	service := NewService(cfg, backend)

	output, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{
		Symbol: "Bar",
	})
	if err != nil {
		t.Fatalf("SearchSymbolDefinitions error: %v", err)
	}
	if output.Results[0].Context == nil {
		t.Fatal("Context is nil, want non-nil")
	}
}

func TestSearchCodeResultKindComesFromHitTag(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 2,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 1, Snippet: strPtr("class Engine {}"), Tag: "class"},
				{Project: "platform", FilePath: "src/run.swift", LineNumber: 5, Snippet: strPtr("func run() {}"), Tag: ""},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if len(output.Results) != 2 {
		t.Fatalf("results length = %d, want 2", len(output.Results))
	}
	if output.Results[0].Kind != "class" {
		t.Fatalf("Results[0].Kind = %q, want %q", output.Results[0].Kind, "class")
	}
	if output.Results[1].Kind != "" {
		t.Fatalf("Results[1].Kind = %q, want empty string for hit with no tag", output.Results[1].Kind)
	}
}

func TestExpandResultContextsRecoversBackendPanic(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{panicFileRead: true})
	results := []Result{{Project: "platform", FilePath: "src/main.go", LineNumber: 1}}
	done := make(chan *ExpansionDiagnostics, 1)

	go func() {
		_, diagnostics := service.expandResultContextsWithDiagnostics(
			context.Background(),
			results,
			testConfig().BudgetTiers.Default,
			make(map[fileKey]fileFetchResult),
			newWarningSet(),
		)
		done <- diagnostics
	}()

	select {
	case diagnostics := <-done:
		if diagnostics.ExpandedResults != 0 {
			t.Fatalf("ExpandedResults = %d, want 0 after recovered panic", diagnostics.ExpandedResults)
		}
	case <-time.After(time.Second):
		t.Fatal("context expansion hung after backend panic")
	}
}

func TestSearchCodePopulatesPagination(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 45,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.java", LineNumber: 3, Snippet: strPtr("class Engine {}")},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if output.Page != 1 {
		t.Fatalf("Page = %d, want 1", output.Page)
	}
	if output.TotalPages != 3 {
		t.Fatalf("TotalPages = %d, want 3 (45 hits / page size 20)", output.TotalPages)
	}
	if !output.HasMore {
		t.Fatal("HasMore = false, want true")
	}
	if output.PageSize != 20 {
		t.Fatalf("PageSize = %d, want 20", output.PageSize)
	}
}

func TestSearchCodeAutoQuotesMultiWordQuery(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	out, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "extends PaymentProcessor",
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if got := backend.searchRequests[0].Query; got != `"extends PaymentProcessor"` {
		t.Fatalf("backend query = %q, want auto-quoted phrase", got)
	}
	if out.Query != `"extends PaymentProcessor"` {
		t.Fatalf("output query = %q, want auto-quoted phrase", out.Query)
	}
}

func TestSearchCodeTokenizedOptOutKeepsBagOfWords(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	tokenized := true
	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:     "extends PaymentProcessor",
		Tokenized: &tokenized,
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if got := backend.searchRequests[0].Query; got != "extends PaymentProcessor" {
		t.Fatalf("backend query = %q, want unquoted", got)
	}
}

func TestSearchCodeAppendsPathExcludeAfterNormalization(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:       "extends PaymentProcessor",
		PathExclude: "legacy",
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if got := backend.searchRequests[0].Query; got != `"extends PaymentProcessor" -path:*legacy*` {
		t.Fatalf("backend query = %q, want phrase + path exclusion", got)
	}
}

func TestSearchCodeAppendsMultiplePathExcludes(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:       "extends PaymentProcessor",
		PathExclude: "service test",
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if got := backend.searchRequests[0].Query; got != `"extends PaymentProcessor" -path:*service* -path:*test*` {
		t.Fatalf("backend query = %q, want two -path: exclusions", got)
	}
}

func TestSearchSymbolDefinitionsDoesNotAutoQuote(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	_, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{
		Symbol: "Payment Processor",
	})
	if err != nil {
		t.Fatalf("SearchSymbolDefinitions error: %v", err)
	}
	if got := backend.searchRequests[0].Query; got != "Payment Processor" {
		t.Fatalf("symbol query = %q, want unmodified (no auto-quote on symbol path)", got)
	}
}

func TestSearchCodeAutoQuoteWarning(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "extends PaymentProcessor"})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if out.Warning == nil {
		t.Fatal("warning = nil, want auto-quote note")
	}
	w := *out.Warning
	// The note must stay informational, not bias the agent toward opting out: name
	// the default (exact phrase), keep tokenized:true conditional ("only if"), and
	// never frame auto-quoting as something to "opt out" of — a previous wording
	// caused agents to switch to tokenized without checking the phrase results.
	for _, want := range []string{"exact phrase", "tokenized:true", "only if"} {
		if !strings.Contains(w, want) {
			t.Fatalf("warning %q should contain %q", w, want)
		}
	}
	if strings.Contains(strings.ToLower(w), "opt out") {
		t.Fatalf("warning %q should not frame auto-quoting as opt-out", w)
	}
}

func TestInlineFieldsOutsideFullText(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{})
	for _, tt := range []struct {
		mode, query, exclude, want string // want is empty for no warning
	}{
		{"full_text", "cursor date:[20230101 TO 20261231]", "", ""},
		{"history", "date:[20230101 TO 20261231]", "", "May AND 2026"},
		{"history", "date: 2026", "", "May AND 2026"},
		{"history", "fix -path:legacy", "", "path_exclude"},
		{"history", "fix -path: legacy", "", "path_exclude"},
		{"history", "/fix date:2026/", "", ""},
		{"history", "path: string, name: string", "", ""},
		{"definition", "defs:Foo", "", "defs:"},
		{"history", "Engine", "date:weird", ""},
	} {
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: tt.query, Mode: tt.mode, PathExclude: tt.exclude})
		if err != nil {
			t.Fatalf("SearchCode(%+v) error: %v", tt, err)
		}
		if got := hasWarning(out.WarningFields, warnFieldsAsText); got != (tt.want != "") || got && !strings.Contains(*out.Warning, tt.want) {
			t.Errorf("%+v: warnings = %+v", tt, out.Warnings)
		}
	}
	out, err := service.SearchSymbolDefinitions(context.Background(), SymbolSearchInput{Symbol: "defs:Foo"})
	if err != nil || !hasWarning(out.WarningFields, warnFieldsAsText) {
		t.Errorf("definitions: warnings = %+v, err = %v", out.Warnings, err)
	}
}

func TestSearchCodeLargeResultBackstopQuotesUserQuery(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1200, Hits: []opengrok.Hit{}}}
	service := NewService(testConfig(), backend)

	tokenized := true
	out, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:       "extends PaymentProcessor",
		Tokenized:   &tokenized,
		PathExclude: "legacy",
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if out.Warning == nil || !strings.Contains(*out.Warning, `"extends PaymentProcessor"`) {
		t.Fatalf("warning = %v, want suggestion quoting the user query (not the path-excluded query)", out.Warning)
	}
	if strings.Contains(*out.Warning, "-path:") {
		t.Fatalf("warning = %q, should not echo the -path: term", *out.Warning)
	}
}

func TestSearchCodeBareQueryCursorRoundTrips(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 100,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 1, Snippet: strPtr("x")},
			},
		},
	}
	service := NewService(testConfig(), backend)

	first, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "extends PaymentProcessor"})
	if err != nil {
		t.Fatalf("first SearchCode error: %v", err)
	}
	if first.NextCursor == nil || *first.NextCursor == "" {
		t.Fatal("expected a next cursor on first page")
	}

	// Second request: SAME bare query (re-normalized deterministically) + cursor.
	second, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:  "extends PaymentProcessor",
		Cursor: first.NextCursor,
	})
	if err != nil {
		t.Fatalf("second SearchCode error: %v (cursor should validate after deterministic normalization)", err)
	}
	if second.Page <= first.Page {
		t.Fatalf("second page %d should advance past first page %d", second.Page, first.Page)
	}
}

func TestEconomyProfilePerCallOverridesWin(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 1, Snippet: strPtr("final class Engine {}")},
			},
		},
		fileContent: "final class Engine {}",
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.AgentProfile = config.AgentProfileEconomy
	cfg.AutoExpandContext = true
	service := NewService(cfg, backend)

	expand := true
	fullMode := "full"
	links := true
	out, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:         "Engine",
		ExpandContext: &expand,
		ResponseMode:  fullMode,
		IncludeLinks:  &links,
	})
	if err != nil {
		t.Fatalf("SearchCode error: %v", err)
	}
	if out.Results[0].Context == nil {
		t.Fatal("Context is nil, want expansion from per-call override")
	}
	if out.Results[0].DisplayURL == "" {
		t.Fatal("DisplayURL empty, want links from per-call override")
	}
	if out.Results[0].Citation.URL == "" {
		t.Fatal("Citation.URL empty, want citation preserved")
	}
}

func TestSearchAndReadRetainsWarningsUnderEconomyProfile(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1200,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Engine.swift", LineNumber: 1, Snippet: strPtr("x")},
			},
		},
		fileContent: "x",
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.AgentProfile = config.AgentProfileEconomy
	service := NewService(cfg, backend)

	out, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Query: "Engine"})
	if err != nil {
		t.Fatalf("SearchAndRead error: %v", err)
	}
	if len(out.WarningFields.Warnings) == 0 && out.WarningFields.Warning == nil {
		t.Fatal("warnings empty, want warnings retained under economy profile")
	}
}

func TestFindSymbolAndReferencesRetainsWarningsUnderEconomyProfile(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 0, Hits: []opengrok.Hit{}},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.AgentProfile = config.AgentProfileEconomy
	service := NewService(cfg, backend)

	out, err := service.FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{
		Symbol: "MissingSymbol",
	})
	if err != nil {
		t.Fatalf("FindSymbolAndReferences error: %v", err)
	}
	if out.Definition != nil || !hasWarning(out.WarningFields, warnNoDefinitionFound) {
		t.Fatalf("want a missing definition and NO_DEFINITION_FOUND under economy profile, got %+v", out)
	}
}

func TestSearchZeroHitsReturnsLabeledEmptyState(t *testing.T) {
	clientSession, backend := compactTestServer(t, config.Capabilities{SearchCode: true})
	backend.searchResult = opengrok.SearchResult{TotalHits: 0, Hits: []opengrok.Hit{}}

	result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "opengrok_search",
		Arguments: map[string]any{
			"operation": "code",
			"query":     "NoSuchSymbol",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(opengrok_search code) error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool(opengrok_search code) IsError = true, text = %s", toolResultText(result))
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal StructuredContent: %v", err)
	}
	var output SearchOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("unmarshal SearchOutput: %v", err)
	}
	if output.TotalHits != 0 {
		t.Fatalf("total_hits = %d, want 0", output.TotalHits)
	}
	if output.Results == nil {
		t.Fatal("results is nil, want an explicit empty result list")
	}
	if len(output.Results) != 0 {
		t.Fatalf("results length = %d, want 0", len(output.Results))
	}
}

// Regression: expand_context had no effect under the economy profile, where
// response_mode resolves to "compact" and the compact branch skipped expansion
// outright. An explicitly passed expand_context must outrank that default.
func TestExplicitExpandContextWinsOverCompactResponseMode(t *testing.T) {
	newBackend := func() *fakeBackend {
		return &fakeBackend{
			searchResult: opengrok.SearchResult{
				TotalHits: 1,
				Hits: []opengrok.Hit{{
					Project:    "platform",
					FilePath:   "src/Engine.swift",
					LineNumber: 3,
					Snippet:    strPtr("final class Engine {}"),
				}},
			},
			fileContent: "one\ntwo\nfinal class Engine {}\nfour\nfive\n",
		}
	}

	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.AgentProfile = config.AgentProfileEconomy

	t.Run("explicit true expands", func(t *testing.T) {
		service := NewService(cfg, newBackend())
		out, err := service.SearchCode(context.Background(), SearchCodeInput{
			Query:         "Engine",
			ExpandContext: boolPtr(true),
		})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if out.Results[0].Context == nil {
			t.Fatal("Context = nil with explicit expand_context=true; want expanded context")
		}
	})

	t.Run("omitted stays lean under economy", func(t *testing.T) {
		service := NewService(cfg, newBackend())
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine"})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if out.Results[0].Context != nil {
			t.Fatal("Context populated without expand_context; economy profile must stay lean")
		}
	})
}

// Regression: file_type takes an OpenGrok analyzer name, not a file extension.
// A wrong value ("go" instead of "golang") is not an error upstream — it just
// matches nothing, so the caller needs to be told why the page is empty.
func TestFileTypeNoMatchWarning(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = "platform"

	t.Run("warns when a file_type filter yields nothing", func(t *testing.T) {
		service := NewService(cfg, &fakeBackend{
			searchResult: opengrok.SearchResult{TotalHits: 0, Hits: []opengrok.Hit{}},
		})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{
			Query:    "func",
			FileType: "go",
		})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if !hasWarning(out.WarningFields, warnFileTypeNoMatch) {
			t.Fatalf("warnings = %+v, want %s", out.WarningFields, warnFileTypeNoMatch)
		}
	})

	t.Run("no warning for a known file type", func(t *testing.T) {
		service := NewService(cfg, &fakeBackend{})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "func", FileType: "Golang"})
		if err != nil || hasWarning(out.WarningFields, warnFileTypeNoMatch) || !strings.Contains(*out.Warning, "file_type also limited") {
			t.Fatalf("warnings = %+v, err = %v, want only a hint at the filter", out.Warnings, err)
		}
	})

	t.Run("no warning without a file_type filter", func(t *testing.T) {
		service := NewService(cfg, &fakeBackend{
			searchResult: opengrok.SearchResult{TotalHits: 0, Hits: []opengrok.Hit{}},
		})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "func"})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if hasWarning(out.WarningFields, warnFileTypeNoMatch) {
			t.Fatalf("warnings = %+v, want no %s", out.WarningFields, warnFileTypeNoMatch)
		}
	})
}

// Regression: OpenGrok answers 400 both for an unparseable query and for a mode
// it does not serve. When startup probing already disabled the mode, blaming
// the query sends the caller chasing syntax that can never work.
func TestUnsupportedModeReportedAsCapabilityGap(t *testing.T) {
	backend := &fakeBackend{
		searchErr: &opengrok.StatusError{Code: http.StatusBadRequest, Path: "/search"},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.Capabilities.SearchSymbolReferences = false

	service := NewService(cfg, backend)
	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Config",
		Mode:  string(opengrok.ModeReference),
	})
	if err == nil {
		t.Fatal("SearchCode error = nil, want an error")
	}

	body := mapToolError(err)
	if body.ErrorCode != codeSearchModeUnsupported {
		t.Fatalf("ErrorCode = %q, want %q", body.ErrorCode, codeSearchModeUnsupported)
	}
	if strings.Contains(body.Suggestion, "/.../") {
		t.Errorf("suggestion offers regex-syntax advice for a capability gap: %q", body.Suggestion)
	}
}

// A genuine parse failure must still be reported as one.
func TestParseFailureStillReportedWhenModeAvailable(t *testing.T) {
	backend := &fakeBackend{
		searchErr: &opengrok.StatusError{Code: http.StatusBadRequest, Path: "/search"},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	cfg.Capabilities.SearchSymbolReferences = true

	service := NewService(cfg, backend)
	_, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query: "Config",
		Mode:  string(opengrok.ModeReference),
	})
	if err == nil {
		t.Fatal("SearchCode error = nil, want an error")
	}
	if got := mapToolError(err).ErrorCode; got != codeQueryParserFailed {
		t.Fatalf("ErrorCode = %q, want %q", got, codeQueryParserFailed)
	}
}

// multiLineFixture models what OpenGrok actually returns: resultCount counts
// matching *documents* while the results map carries one entry per matching
// *line*. Three documents, four lines — the shape that made total_hits and
// len(results) disagree.
func multiLineFixture() opengrok.SearchResult {
	return opengrok.SearchResult{
		TotalHits: 3,
		Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "docs/generics.md", LineNumber: 26, Snippet: strPtr("func main")},
			{Project: "platform", FilePath: "docs/generics.md", LineNumber: 78, Snippet: strPtr("func main")},
			{Project: "platform", FilePath: "docs/resources.md", LineNumber: 111, Snippet: strPtr("func main")},
			{Project: "platform", FilePath: "cmd/main.go", LineNumber: 42, Snippet: strPtr("func main")},
		},
	}
}

// SC-001: a caller must be able to reconcile the counts it reads against the
// results it received, using only fields in that response. OpenGrok reports no
// global line count (resultCount is documents and does not move with
// maxresults), so total_hits stays in document units and results_on_page
// carries what this page actually holds.
func TestCountsReconcileWithResults(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, &fakeBackend{searchResult: multiLineFixture()})

	out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "func main"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	if out.ResultsOnPage != len(out.Results) {
		t.Fatalf("results_on_page = %d but len(results) = %d; they must agree",
			out.ResultsOnPage, len(out.Results))
	}
	if out.TotalHits != 3 {
		t.Fatalf("total_hits = %d, want 3 (OpenGrok's document count)", out.TotalHits)
	}
	if out.ResultsOnPage != 4 {
		t.Fatalf("results_on_page = %d, want 4 (one per matching line)", out.ResultsOnPage)
	}
}

// SC-002: page arithmetic is in document units, so total_pages must not be
// inflated by documents that match on several lines.
func TestPageArithmeticUsesDocumentUnits(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, &fakeBackend{searchResult: multiLineFixture()})

	out, err := service.SearchCode(context.Background(), SearchCodeInput{
		Query:    "func main",
		PageSize: 3,
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}

	// 3 documents at page_size 3 is one file page, so total_pages is 1 in file
	// units. But the window holds 4 line hits and only 3 fit, so a cursor must
	// still be offered — the 4th line continues on the next page rather than
	// being dropped.
	if out.TotalPages != 1 {
		t.Errorf("total_pages = %d, want 1 (3 documents / page_size 3)", out.TotalPages)
	}
	if out.TotalHitsUnit != "files" || !out.TotalPagesIsMinimum {
		t.Errorf("unit = %q, minimum = %v, want files and a minimum", out.TotalHitsUnit, out.TotalPagesIsMinimum)
	}
	next, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "func main", Cursor: out.NextCursor})
	if err != nil || next.HasMore || !next.TotalPagesIsMinimum {
		t.Errorf("last page: has_more = %v, minimum = %v, err = %v, want a minimum, because this walk took more pages than total_pages", next.HasMore, next.TotalPagesIsMinimum, err)
	}
	if !out.HasMore {
		t.Error("has_more = false, want true; a 4th line hit remains in this file window")
	}
	if out.NextCursor == nil {
		t.Fatal("next_cursor = nil; the remaining line would be unreachable")
	}
}

// documentWindowBackend models OpenGrok's actual paging unit: Offset and Limit
// select whole FILES, and every matching line in those files comes back. The
// shared fakeBackend ignores Offset, which would hide the bug under test.
type documentWindowBackend struct {
	fakeBackend
	files [][]opengrok.Hit // hits grouped by file, in relevance order
}

func (b *documentWindowBackend) Search(_ context.Context, req opengrok.SearchRequest) (opengrok.SearchResult, error) {
	result := opengrok.SearchResult{TotalHits: len(b.files), Hits: []opengrok.Hit{}}
	for i := req.Offset; i < len(b.files) && i < req.Offset+req.Limit; i++ {
		result.Hits = append(result.Hits, b.files[i]...)
	}
	return result, nil
}

// Regression: page_size capped returned LINES while the cursor advanced by
// whole FILES, so line matches beyond page_size inside a fetched file were
// dropped and unreachable by any cursor. Walking to exhaustion must now yield
// every line exactly once, in order.
func TestPagingReachesEveryLineMatch(t *testing.T) {
	hit := func(file string, line int) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: file, LineNumber: line, Snippet: strPtr("x")}
	}
	backend := &documentWindowBackend{files: [][]opengrok.Hit{
		{hit("a.go", 1), hit("a.go", 2), hit("a.go", 3)}, // line-dense file
		{hit("b.go", 4), hit("b.go", 5)},
		{hit("c.go", 6)},
		{hit("d.go", 7)},
	}}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	var seen []int
	var cur *string
	for page := 0; page < 30; page++ {
		out, err := service.SearchCode(context.Background(), SearchCodeInput{
			Query:    "x",
			PageSize: 2,
			Cursor:   cur,
		})
		if err != nil {
			t.Fatalf("page %d: SearchCode returned error: %v", page, err)
		}
		for _, r := range out.Results {
			seen = append(seen, r.LineNumber)
		}
		if out.NextCursor == nil {
			break
		}
		cur = out.NextCursor
	}

	want := []int{1, 2, 3, 4, 5, 6, 7}
	if !slices.Equal(seen, want) {
		t.Fatalf("walked line numbers = %v, want %v (every match exactly once, in order)", seen, want)
	}
}

// A cursor whose saved line position no longer exists (corpus reindexed and the
// window shrank) must be rejected, not silently restarted — a silent restart
// looks like an infinite pagination loop to the caller.
func TestStaleLineOffsetCursorIsRejected(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = "platform"

	big := &fakeBackend{searchResult: opengrok.SearchResult{
		TotalHits: 1,
		Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("x")},
			{Project: "platform", FilePath: "a.go", LineNumber: 2, Snippet: strPtr("x")},
			{Project: "platform", FilePath: "a.go", LineNumber: 3, Snippet: strPtr("x")},
		},
	}}
	first, err := NewService(cfg, big).SearchCode(context.Background(), SearchCodeInput{
		Query: "x", PageSize: 1,
	})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.NextCursor == nil {
		t.Fatal("first page returned no cursor")
	}

	// Same query, but the window now holds nothing.
	shrunk := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{}}}
	_, err = NewService(cfg, shrunk).SearchCode(context.Background(), SearchCodeInput{
		Query: "x", PageSize: 1, Cursor: first.NextCursor,
	})
	if err == nil {
		t.Fatal("stale line offset accepted; want INVALID_CURSOR")
	}
	if !IsCode(err, "INVALID_CURSOR") {
		t.Fatalf("error = %v, want INVALID_CURSOR", err)
	}
}

func TestHighHitCountAdviceFitsTheSearch(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: searchWarnThreshold + 1}}
	service := NewService(testConfig(), backend)
	code, err1 := service.SearchCode(context.Background(), SearchCodeInput{Query: "foo"})
	references, err2 := service.SearchSymbolReferences(context.Background(), SymbolSearchInput{Symbol: "Foo"})
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	if code.Warning == nil || !strings.Contains(*code.Warning, "narrowing with path_prefix") {
		t.Errorf("code search: warning = %v", code.Warning)
	}
	if references.Warning == nil || !strings.Contains(*references.Warning, "narrowing with path_prefix or path_exclude.") {
		t.Errorf("symbol search: warning = %v", references.Warning)
	}
}
