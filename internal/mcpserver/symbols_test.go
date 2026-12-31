// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/cache"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestListSymbolsFiltersHitsByKind(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 3,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Snippet: strPtr("class Foo {}"), Tag: "class"},
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 20, Snippet: strPtr("void doIt() {}"), Tag: "function"},
				{Project: "platform", FilePath: "src/Bar.java", LineNumber: 5, Snippet: strPtr("class Bar {}"), Tag: "class"},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{Kind: "class"})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}

	if output.TotalHits != 3 {
		t.Fatalf("TotalHits = %d, want 3 (raw count before kind filter)", output.TotalHits)
	}
	if len(output.Symbols) != 2 {
		t.Fatalf("symbols length = %d, want 2 (only class hits)", len(output.Symbols))
	}
	if output.Symbols[0].Kind != "class" {
		t.Fatalf("Symbols[0].Kind = %q, want class", output.Symbols[0].Kind)
	}
	if output.Symbols[1].Kind != "class" {
		t.Fatalf("Symbols[1].Kind = %q, want class", output.Symbols[1].Kind)
	}
}

func TestListSymbolsNoKindFilterReturnsAllHits(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 3,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Snippet: strPtr("class Foo {}"), Tag: "class"},
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 20, Snippet: strPtr("void doIt() {}"), Tag: "function"},
				{Project: "platform", FilePath: "src/Bar.java", LineNumber: 5, Snippet: strPtr("class Bar {}"), Tag: "class"},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}

	if len(output.Symbols) != 3 {
		t.Fatalf("symbols length = %d, want 3 (no kind filter)", len(output.Symbols))
	}
}

func TestListSymbolsWarningIncludesCallEstimate(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 200,
			Hits:      []opengrok.Hit{},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}

	if output.Warning == nil {
		t.Fatal("Warning is nil, want non-nil for total_hits > 100")
	}
	if !strings.Contains(*output.Warning, "200") {
		t.Fatalf("Warning = %q, want mention of hit count", *output.Warning)
	}
	if !strings.Contains(*output.Warning, "at least 10 calls") {
		t.Fatalf("Warning = %q, want the number of calls", *output.Warning)
	}
}

func TestListSymbolsIncludeSnippetsFalseNullsSnippet(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Snippet: strPtr("class Foo {}"), Tag: "class"},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	noSnippets := false
	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{IncludeSnippets: &noSnippets})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}
	if len(output.Symbols) != 1 {
		t.Fatalf("symbols length = %d, want 1", len(output.Symbols))
	}
	if output.Symbols[0].Snippet != nil {
		t.Fatalf("Snippet = %q, want nil when include_snippets=false", *output.Symbols[0].Snippet)
	}

	yesSnippets := true
	output2, err := service.ListSymbols(context.Background(), ListSymbolsInput{IncludeSnippets: &yesSnippets})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}
	if output2.Symbols[0].Snippet == nil {
		t.Fatal("Snippet is nil, want non-nil when include_snippets=true")
	}
	if *output2.Symbols[0].Snippet != "class Foo {}" {
		t.Fatalf("Snippet = %q, want %q", *output2.Symbols[0].Snippet, "class Foo {}")
	}
}

func TestListSymbolsKindFilterWarnsAboutPrefilterTotal(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 200,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Snippet: strPtr("class Foo {}"), Tag: "class"},
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 20, Snippet: strPtr("void doIt() {}"), Tag: "function"},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{Kind: "class"})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}
	if output.Warning == nil {
		t.Fatal("Warning is nil, want kind-prefilter warning")
	}
	if !strings.Contains(*output.Warning, "ctags kind") {
		t.Fatalf("Warning = %q, want it to mention the ctags-kind prefilter limitation", *output.Warning)
	}
	if !output.HasMore {
		t.Fatal("HasMore = false, want true (200 hits, page size 20)")
	}
	if output.TotalPages != 10 {
		t.Fatalf("TotalPages = %d, want 10", output.TotalPages)
	}
}

func TestListSymbolsKindFilterMetadataPresentWhenKindSet(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 3,
			Hits: []opengrok.Hit{
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Snippet: strPtr("class Foo {}"), Tag: "class"},
				{Project: "platform", FilePath: "src/Foo.java", LineNumber: 20, Snippet: strPtr("void doIt() {}"), Tag: "function"},
				{Project: "platform", FilePath: "src/Bar.java", LineNumber: 5, Snippet: strPtr("class Bar {}"), Tag: "class"},
			},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{Kind: "class"})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}
	if !output.KindFilterActive {
		t.Fatal("KindFilterActive = false, want true when kind is set")
	}
	if output.KindMatchesOnPage == nil || *output.KindMatchesOnPage != len(output.Symbols) {
		t.Fatalf("KindMatchesOnPage = %d, want %d", output.KindMatchesOnPage, len(output.Symbols))
	}
	if output.TotalHitsScope != "pre_kind_filter" {
		t.Fatalf("TotalHitsScope = %q, want pre_kind_filter", output.TotalHitsScope)
	}
}

func TestListSymbolsKindFilterMetadataAbsentWhenKindOmitted(t *testing.T) {
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{
			TotalHits: 1,
			Hits:      []opengrok.Hit{{Project: "platform", FilePath: "src/Foo.java", LineNumber: 10, Tag: "class"}},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListSymbols(context.Background(), ListSymbolsInput{})
	if err != nil {
		t.Fatalf("ListSymbols returned error: %v", err)
	}
	if output.KindFilterActive {
		t.Fatal("KindFilterActive should be false when kind omitted")
	}
	if output.KindMatchesOnPage != nil {
		t.Fatalf("KindMatchesOnPage = %d, want none without a kind", *output.KindMatchesOnPage)
	}
	if output.TotalHitsScope != "" {
		t.Fatalf("TotalHitsScope = %q, want empty when kind omitted", output.TotalHitsScope)
	}
}

func symbolBackend() *fakeBackend {
	return &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "argument", Snippet: strPtr("func Parse(text string,")},
			{Project: "platform", FilePath: "a.go", LineNumber: 2, Tag: "argument", Snippet: strPtr("limit int) error {")},
			{Project: "platform", FilePath: "A.java", LineNumber: 5, Tag: "argument", Snippet: strPtr("void run(int steps) {")},
		}},
		definitions: map[string][]opengrok.Definition{
			"platform:a.go": {
				{Symbol: "Parse", Type: "func", Line: 1}, {Symbol: "text", Type: "argument", Line: 1},
				{Symbol: "limit", Type: "argument", Line: 2},
			},
			"platform:A.java": {{Symbol: "run", Type: "method in A", Line: 5}, {Symbol: "steps", Type: "argument", Line: 5}},
		},
	}
}

func TestListSymbolsNamesAndKinds(t *testing.T) {
	tests := []struct {
		symbol, kind string
		want         string
		omitted      bool
	}{
		{"", "", "Parse:func limit:argument run:method in A", false},
		{"", "func", "Parse:func", false},
		{"", "function", "Parse:func", false},
		{"", "method", "run:method in A", false},
		{"", "method in A", "run:method in A", false},
		{"", "argument", "text:argument limit:argument steps:argument", false},
		{"Par*", "", "Parse:func limit:argument run:method in A", false},
		{"t?xt", "", "limit:argument run:method in A", true},
		{"Parse OR run", "", "Parse:func limit:argument run:method in A", false},
		{"Parse", "", "Parse:func", true},
	}
	for _, tt := range tests {
		t.Run(tt.symbol+"/"+tt.kind, func(t *testing.T) {
			backend := symbolBackend()
			output, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{Symbol: tt.symbol, Kind: tt.kind})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range output.Symbols {
				got = append(got, s.Name+":"+s.Kind)
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("symbols = %q, want %q", got, tt.want)
			}
			if n := backend.defsCallCount.Load(); n != 2 {
				t.Errorf("requests = %d, want one per file", n)
			}
			if omitted := len(output.Warnings) == 1 && output.Warnings[0].Code == warnParametersOmitted; omitted != tt.omitted || !omitted && len(output.Warnings) != 0 {
				t.Errorf("warnings = %+v", output.Warnings)
			}
		})
	}
}

func TestListSymbolsWarnsWithoutNames(t *testing.T) {
	backend := symbolBackend()
	delete(backend.definitions, "platform:a.go")
	output, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{Kind: "func"})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Warnings) != 1 || output.Warnings[0].Code != warnSymbolNamesMissing || !strings.Contains(output.Warnings[0].Message, "2 matching lines") {
		t.Errorf("warnings = %+v, want the 2 unnamed lines reported", output.Warnings)
	}
}

func TestListSymbolsLimitsDefinitionRequests(t *testing.T) {
	backend := &fakeBackend{definitions: map[string][]opengrok.Definition{}}
	backend.searchResult.TotalHits = 1
	for i := range maxSymbolFiles + 5 {
		file := fmt.Sprintf("f%d.go", i)
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: file, LineNumber: 1, Tag: "func"})
		backend.definitions["platform:"+file] = []opengrok.Definition{{Symbol: "F", Type: "func", Line: 1}}
	}
	cfg := testConfig()
	cfg.PageSizeMax = 200
	service := NewService(cfg, NewCachingBackend(backend, cache.New(time.Minute), 1000))
	for range 2 {
		output, err := service.ListSymbols(context.Background(), ListSymbolsInput{PageSize: 200})
		if err != nil {
			t.Fatal(err)
		}
		if len(output.Symbols) != maxSymbolFiles+5 || output.Symbols[maxSymbolFiles-1].Name != "F" || output.Symbols[maxSymbolFiles].Name != "" {
			t.Errorf("want %d symbols, the last 5 without a name", maxSymbolFiles+5)
		}
		if len(output.Warnings) != 1 || output.Warnings[0].Code != warnSymbolNamesMissing {
			t.Errorf("warnings = %+v, want one", output.Warnings)
		}
	}
	if n := backend.defsCallCount.Load(); n != maxSymbolFiles {
		t.Errorf("requests = %d, want %d for both calls", n, maxSymbolFiles)
	}
}

func TestListSymbolsStopsNamingAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := symbolBackend()
		backend.defsBlock = true
		start := time.Now()
		output, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{})
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed != symbolNameTimeout {
			t.Errorf("took %s, want %s", elapsed, symbolNameTimeout)
		}
		if len(output.Symbols) != 3 || len(output.Warnings) != 1 {
			t.Errorf("symbols = %+v, warnings = %+v, want 3 unnamed symbols and a warning", output.Symbols, output.Warnings)
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := NewService(testConfig(), backend).ListSymbols(ctx, ListSymbolsInput{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want the caller's deadline", err)
		}
	})
}

func TestListSymbolsDoesNotNameUncertainHits(t *testing.T) {
	backend := symbolBackend()
	backend.searchResult.Hits = []opengrok.Hit{
		{FilePath: "a.go", LineNumber: 1, Tag: "argument", AttributionUncertain: true},
		{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "argument"},
	}
	output, err := NewService(testConfig(), backend).ListSymbols(context.Background(), ListSymbolsInput{Projects: []string{"platform", "infra"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Symbols) != 2 || output.Symbols[0].Name != "" || output.Symbols[1].Name != "Parse" || len(output.Warnings) != 1 {
		t.Errorf("symbols = %+v, warnings = %+v, want only the second named", output.Symbols, output.Warnings)
	}
}

func TestListSymbolsKeepsToPageSize(t *testing.T) {
	// One file with a line that defines three symbols.
	backend := &fakeBackend{definitions: map[string][]opengrok.Definition{"platform:a.go": {
		{Symbol: "A", Type: "func", Line: 1}, {Symbol: "arg", Type: "argument", Line: 1},
		{Symbol: "B", Type: "struct", Line: 2},
		{Symbol: "C", Type: "func", Line: 3}, {Symbol: "D", Type: "func", Line: 3}, {Symbol: "E", Type: "func", Line: 3},
		{Symbol: "F", Type: "func", Line: 4},
	}}}
	backend.searchResult.TotalHits = 1
	for line := 1; line <= 4; line++ {
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line})
	}
	for _, tt := range []struct {
		kind string
		size int
		want string
	}{
		{"", 1, "A|B|CDE|F"},
		{"", 2, "AB|CDE|F"},
		{"", 4, "AB|CDEF"},
		{"", 6, "ABCDEF"},
		{"func", 2, "A|CDE|F"},
		{"func", 4, "ACDE|F"},
	} {
		service := NewService(testConfig(), backend)
		input := ListSymbolsInput{Kind: tt.kind, PageSize: tt.size}
		var pages []string
		for range 10 {
			out, err := service.ListSymbols(context.Background(), input)
			if err != nil {
				t.Fatal(err)
			}
			names := ""
			for _, symbol := range out.Symbols {
				names += symbol.Name
			}
			pages = append(pages, names)
			truncated := slices.ContainsFunc(out.Warnings, func(w Warning) bool { return w.Code == warnPageSizeTruncated })
			if truncated != (out.NextCursor != nil) || (out.Page == 0) != (out.HasMore || input.Cursor != nil) || (out.TotalPages == 0) != (out.Page == 0) {
				t.Errorf("%q by %d, page %d: %+v, warnings %+v", tt.kind, tt.size, len(pages), out.Pagination, out.Warnings)
			}
			if input.Cursor = out.NextCursor; input.Cursor == nil {
				break
			}
		}
		if got := strings.Join(pages, "|"); got != tt.want {
			t.Errorf("%q by %d: pages %s, want %s", tt.kind, tt.size, got, tt.want)
		}
	}
}

func TestPageSizeAdviceStopsAtLimit(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}}
	for line := 1; line <= 9; line++ {
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line})
	}
	cfg := testConfig()
	cfg.PageSizeMax = 5
	service := NewService(cfg, backend)
	for size, want := range map[int]bool{4: true, 5: false, 6: false} {
		search, err1 := service.SearchCode(context.Background(), SearchCodeInput{Query: "foo", PageSize: size})
		symbols, err2 := service.ListSymbols(context.Background(), ListSymbolsInput{Symbol: "foo", PageSize: size})
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
		for name, warning := range map[string]*string{"search": search.Warning, "symbols": symbols.Warning} {
			if warning == nil || !strings.Contains(*warning, "NOT lost") || strings.Contains(*warning, "Raise page_size") != want {
				t.Errorf("%s with page_size %d: warning = %v, want advice to raise it: %t", name, size, warning, want)
			}
		}
	}
}

func TestPageSizeAboveLimitWarns(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}}
	service := NewService(testConfig(), backend)
	limit := testConfig().PageSizeMax
	for size, want := range map[int]bool{limit: false, limit + 1: true} {
		search, err1 := service.SearchCode(context.Background(), SearchCodeInput{Query: "foo", PageSize: size})
		symbols, err2 := service.ListSymbols(context.Background(), ListSymbolsInput{PageSize: size})
		files, err3 := service.ListFiles(context.Background(), ListFilesInput{Project: "platform", PageSize: size})
		if err := errors.Join(err1, err2, err3); err != nil {
			t.Fatal(err)
		}
		for name, warnings := range map[string][]Warning{"search": search.Warnings, "symbols": symbols.Warnings, "files": files.Warnings} {
			if got := slices.ContainsFunc(warnings, func(w Warning) bool { return w.Code == warnPageSizeCapped }); got != want {
				t.Errorf("%s with page_size %d: warned = %t, want %t", name, size, got, want)
			}
		}
	}
}
