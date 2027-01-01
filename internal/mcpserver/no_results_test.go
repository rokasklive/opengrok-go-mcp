// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestEmptySearchesSayWhy(t *testing.T) {
	backend := &fakeBackend{indexTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	service := NewService(testConfig(), backend)
	ctx := context.Background()

	code := func(input SearchCodeInput) func() (WarningFields, error) {
		return func() (WarningFields, error) {
			out, err := service.SearchCode(ctx, input)
			return out.WarningFields, err
		}
	}
	for name, tt := range map[string]struct {
		call func() (WarningFields, error)
		want []string
		not  string
	}{
		"word":        {code(SearchCodeInput{Query: "authBreaker"}), []string{"No files match", "2026-01-02T03:04:05Z", "*timeout*"}, "case-sensitive"},
		"auto phrase": {code(SearchCodeInput{Query: "three apart words"}), []string{"tokenized:true"}, "Review these hits"},
		"own phrase":  {code(SearchCodeInput{Query: `"three apart words"`}), []string{"remove the quotes and set tokenized:true"}, "Review these hits"},
		"path":        {code(SearchCodeInput{Query: "cli", Mode: "path", PathPrefix: "src"}), []string{"client*", "*_test, not *_test.go", "path_prefix also limited", "whole directory or file names"}, "case-sensitive"},
		"proximity":   {code(SearchCodeInput{Query: `"three words"~10`}), []string{"No files match"}, "exactly"},
		"two phrases": {code(SearchCodeInput{Query: `"foo" AND "three words"`}), []string{"exactly"}, "Review these hits"},
		"two words":   {code(SearchCodeInput{Query: "foo AND bar"}), []string{"No files match"}, "whole word and"},
		"date":        {code(SearchCodeInput{Query: "cursor date:[2026-01-01 TO 2026-12-31]"}), []string{"date:[20260101 TO 20261231]"}, "case-sensitive"},
		"defs field":  {code(SearchCodeInput{Query: "defs:newclient"}), []string{"case-sensitive"}, "newest commit"},
		"defs wild":   {code(SearchCodeInput{Query: "defs:newcl*"}), []string{"case-sensitive"}, "a wildcard such as"},
		"regex":       {code(SearchCodeInput{Query: "/type.*interface/"}), []string{"one whole word", "/.*rror.*/", `"type interface"~5`}, "case-sensitive"},
		"path regex":  {code(SearchCodeInput{Query: "word path:/src.*/"}), []string{"No files match"}, "whole word and"},
		"path group":  {code(SearchCodeInput{Query: "word AND path:(/src.*/)"}), []string{"No files match"}, "whole word and"},
		"defs regex":  {code(SearchCodeInput{Query: "defs:/func New.*/"}), []string{"one whole word", "case-sensitive", "keywords such as func"}, "~5"},
		"slash regex": {code(SearchCodeInput{Query: `/a\/b.*/`}), []string{"one whole word"}, "case-sensitive"},
		"quote":       {code(SearchCodeInput{Query: `"say \"a /x.*/ b" AND word`}), []string{"No files match"}, "whole word and"},
		"quoted":      {code(SearchCodeInput{Query: `"/type.*interface/"`}), []string{"No files match"}, "whole word and"},
		"symbol regex": {func() (WarningFields, error) {
			out, err := service.SearchSymbolDefinitions(ctx, SymbolSearchInput{Symbol: "/func New.*/"})
			return out.WarningFields, err
		}, []string{"one whole word", "case-sensitive", "keywords such as func"}, "~5"},
		"definition": {func() (WarningFields, error) {
			out, err := service.SearchSymbolDefinitions(ctx, SymbolSearchInput{Symbol: "newclient"})
			return out.WarningFields, err
		}, []string{"No definitions match", "case-sensitive"}, "tokenized"},
		"find": {func() (WarningFields, error) {
			out, err := service.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Symbol: "newclient"})
			return out.WarningFields, err
		}, []string{"No definition found", "No references match", "case-sensitive"}, "tokenized"},
		"list": {func() (WarningFields, error) {
			out, err := service.ListSymbols(ctx, ListSymbolsInput{Symbol: "newclient"})
			return out.WarningFields, err
		}, []string{"No definitions match", "case-sensitive"}, "tokenized"},
		"list with a field": {func() (WarningFields, error) {
			out, err := service.ListSymbols(ctx, ListSymbolsInput{Symbol: "defs:Foo"})
			return out.WarningFields, err
		}, []string{"searched defs: as text"}, "newest commit"},
		"list all": {func() (WarningFields, error) {
			out, err := service.ListSymbols(ctx, ListSymbolsInput{PathPrefix: "nowhere", FileType: "go"})
			return out.WarningFields, err
		}, []string{"path_prefix and file_type also limited", `use "golang"`}, "case-sensitive"},
	} {
		warnings, err := tt.call()
		if err != nil || !hasWarning(warnings, warnNoResults) {
			t.Errorf("%s: warnings = %+v, err = %v, want %s", name, warnings.Warnings, err, warnNoResults)
			continue
		}
		for _, want := range tt.want {
			if !strings.Contains(*warnings.Warning, want) {
				t.Errorf("%s: warning = %q, want %q in it", name, *warnings.Warning, want)
			}
		}
		if strings.Contains(*warnings.Warning, tt.not) {
			t.Errorf("%s: warning = %q, want no %q", name, *warnings.Warning, tt.not)
		}
	}
	service.cfg.Capabilities.FileHistory = true
	backend.history = []opengrok.HistoryEntry{{Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixMilli()}}
	if warnings, err := code(SearchCodeInput{Query: "date:2026", Mode: "history"})(); err != nil ||
		!strings.Contains(*warnings.Warning, "newest commit") || !strings.Contains(*warnings.Warning, "Better, list the history") {
		t.Errorf("with history: warnings = %+v, err = %v, want advice to use it", warnings.Warnings, err)
	}
	if backend.indexTimeCalls != 1 {
		t.Errorf("index time requests = %d, want 1 for all searches", backend.indexTimeCalls)
	}

	found := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1}}}}
	out, err := NewService(testConfig(), found).SearchCode(ctx, SearchCodeInput{Query: "word"})
	if err != nil || hasWarning(out.WarningFields, warnNoResults) || found.indexTimeCalls != 0 {
		t.Errorf("search with hits: warnings = %+v, index time requests = %d, err = %v", out.Warnings, found.indexTimeCalls, err)
	}
}
