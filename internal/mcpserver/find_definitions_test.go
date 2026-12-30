// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestFindSymbolReportsOtherDefinitions(t *testing.T) {
	hit := func(line int, kind string) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line, Snippet: strPtr("x"), Tag: kind}
	}
	many := []opengrok.Hit{hit(1, "func")}
	for i := range maxOtherDefinitions + 3 {
		many = append(many, hit(i+2, "func"))
	}
	tests := []struct {
		name      string
		hits      []opengrok.Hit
		wantLine  int
		wantCount int
		others    int
		warning   string
	}{
		{"one", []opengrok.Hit{hit(1, "struct")}, 1, 1, 0, ""},
		{"argument is no definition", []opengrok.Hit{hit(1, "argument"), hit(2, "struct")}, 2, 1, 0, ""},
		{"two", []opengrok.Hit{hit(1, "struct"), hit(2, "argument"), hit(3, "method in A")}, 1, 2, 1, warnAmbiguousSymbol},
		{"many", many, 1, maxOtherDefinitions + 4, maxOtherDefinitions, warnAmbiguousSymbol},
		{"only arguments", []opengrok.Hit{hit(1, "argument")}, 0, 0, 0, warnNoDefinitionFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: tt.hits}, fileContent: strings.Repeat("x\n", 30)}
			output, err := NewService(testConfig(), backend).FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Error"})
			if err != nil {
				t.Fatal(err)
			}
			line := 0
			if output.Definition != nil {
				line = output.Definition.LineNumber
			}
			if line != tt.wantLine || output.DefinitionCount != tt.wantCount || len(output.OtherDefinitions) != tt.others {
				t.Errorf("line = %d, count = %d, others = %+v", line, output.DefinitionCount, output.OtherDefinitions)
			}
			for _, code := range []string{warnAmbiguousSymbol, warnNoDefinitionFound} {
				got := slices.ContainsFunc(output.Warnings, func(w Warning) bool { return w.Code == code })
				if got != (code == tt.warning) {
					t.Errorf("warnings = %+v, want %q", output.Warnings, tt.warning)
				}
			}
		})
	}
}

// OpenGrok has more matches than find looks at.
func TestFindSymbolWithMoreDefinitionPages(t *testing.T) {
	for kind, want := range map[string]string{"func": warnAmbiguousSymbol, "argument": warnNoDefinitionFound} {
		hits := []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("x"), Tag: kind}}
		backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: definitionPageSize + 1, Hits: hits}, fileContent: "x\n"}
		output, err := NewService(testConfig(), backend).FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Error"})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(output.Warnings, func(w Warning) bool {
			return w.Code == want && strings.Contains(w.Message, "definition search")
		}) {
			t.Errorf("%s: warnings = %+v, want %s", kind, output.Warnings, want)
		}
	}
}

// OpenGrok 1.14.14 tags "func (e *Error) Error()" as argument, for its receiver.
func TestFindSymbolKeepsMethodsTaggedAsArgument(t *testing.T) {
	hit := func(file string, line int, tag string) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: file, LineNumber: line, Snippet: strPtr("x"), Tag: tag}
	}
	backend := &fakeBackend{
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
			hit("a.go", 1, "struct"), hit("a.go", 2, "argument"), hit("a.go", 3, "argument"), hit("gone.go", 1, "argument"),
		}},
		fileContent: "x\n",
		definitions: map[string][]opengrok.Definition{"platform:a.go": {
			{Symbol: "Code", Type: "member", Line: 2}, {Symbol: "Error", Type: "argument", Line: 2},
			{Symbol: "Error", Type: "func", Line: 3}, {Symbol: "Error", Type: "argument", Line: 3},
		}},
	}
	output, err := NewService(testConfig(), backend).FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Error"})
	if err != nil {
		t.Fatal(err)
	}
	if output.DefinitionCount != 2 || len(output.OtherDefinitions) != 1 || output.OtherDefinitions[0].LineNumber != 3 || output.OtherDefinitions[0].Kind != "func" {
		t.Errorf("count = %d, others = %+v, want the method on line 3", output.DefinitionCount, output.OtherDefinitions)
	}
	if !slices.ContainsFunc(output.Warnings, func(w Warning) bool {
		return w.Code == warnSymbolNamesMissing && strings.Contains(w.Message, "1 matching")
	}) {
		t.Errorf("warnings = %+v, want one for gone.go", output.Warnings)
	}
}
