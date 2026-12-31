// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestSearchedFields(t *testing.T) {
	for query, want := range map[string][]string{
		"Foo":                                           {"full:"},
		"date:[20260101 TO 20261231]":                   {"date:"},
		"+date: [20260101 TO 20261231]":                 {"date:"},
		"path:(a OR b) AND type:golang":                 {"path:", "type:"},
		`path:"a b" -Foo NOT Bar`:                       {"path:"},
		"hist:bugfix Foo":                               {"hist:", "full:"},
		"Foo NOT (path:a OR defs:Bar)":                  {"full:"},
		"path:src NOT (defs:Foo OR (refs:Bar AND Baz))": {"path:"},
		"path:(a OR (b AND c)) -(d OR e)":               {"path:"},
		"defs:(Foo OR Bar) AND (path:a OR path:b)":      {"defs:", "path:"},
		"Foo !(defs:Bar OR refs:Baz)":                   {"full:"},
		"defs:/New.*/ -refs:Foo":                        {"defs:"},
		"+(refs:Foo) -(defs:Foo OR defs:Ba)":            {"refs:"},
		`"defs:Foo"`:                                    {"full:"},
	} {
		if got := searchedFields(query); !slices.Equal(got, want) {
			t.Errorf("searchedFields(%q) = %v, want %v", query, got, want)
		}
	}
}

func TestInlineFieldWarnings(t *testing.T) {
	message := func(input SearchCodeInput, line int, code string) string {
		cfg := testConfig()
		cfg.Capabilities = config.Capabilities{SearchCode: true, SearchSymbolDefinitions: true}
		backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", LineNumber: line, Snippet: strPtr("...")},
		}}}
		output, err := NewService(cfg, backend).SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range output.Warnings {
			if w.Code == code {
				return w.Message
			}
		}
		return ""
	}
	for _, tt := range []struct {
		input SearchCodeInput
		line  int
		code  string
		want  string // empty for no warning
	}{
		{SearchCodeInput{Query: "date:[20260101 TO 20261231]", PathExclude: "main_test.go"}, 0, warnLineNumberUnknown, "no line to find"},
		{SearchCodeInput{Query: "date:[20260101 TO 20261231] AND Foo"}, 0, warnLineNumberUnknown, "position is unknown"},
		{SearchCodeInput{Query: "hist:bugfix"}, 0, warnLineNumberUnknown, "snippet is the commit"},
		{SearchCodeInput{Query: "if err != nil {"}, 0, warnLineNumberUnknown, "position is unknown"},
		{SearchCodeInput{Query: "defs:/New.*/"}, 1, warnFieldsPickFiles, "mode=definition"},
		{SearchCodeInput{Query: "refs:New"}, 1, warnFieldsPickFiles, "its definition and comments"},
		{SearchCodeInput{Query: "New -defs:Foo"}, 1, warnFieldsPickFiles, ""},
		{SearchCodeInput{Query: "defs:Foo", Mode: "definition"}, 1, warnFieldsPickFiles, ""},
	} {
		got := message(tt.input, tt.line, tt.code)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%+v: %s = %q, want %q", tt.input, tt.code, got, tt.want)
		}
	}
}
