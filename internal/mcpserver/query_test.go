// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"slices"
	"testing"
)

func TestNormalizeCodeQuery(t *testing.T) {
	const (
		unchanged = iota
		quoted    // sent as one literal phrase
		loose     // sent as written, but its words match separately
	)
	tests := []struct {
		query string
		want  int
	}{
		// Text copied from code.
		{"extends PaymentProcessor", quoted},
		{"Android build", quoted},
		{"map[string]fieldValidation", quoted},
		{"normalizeCodeQuery(", quoted},
		{"git commit --allow-empty", quoted},
		{"func (s *Service) search", quoted},
		{"resp.StatusCode", quoted},
		{"internal/cursor", quoted},
		{"max-hits", quoted},
		{"--allow-empty", quoted},
		{"-race", quoted},
		{"err!=nil", quoted},
		{"err != nil && x", quoted},
		{"a || b", quoted},
		{"return -1", quoted},
		{"if !ok", quoted},
		{"i++", quoted},
		{"x := y", quoted},
		{"x ? y : z", quoted},
		{"foo?.bar", quoted},
		// OpenGrok splits text at dots and hyphens, so these wildcards match nothing.
		{"*http.Client", quoted},
		{"strings.Trim*", quoted},
		{"class.*extends", quoted},
		{"std::path::Path", quoted},
		{"path::join", quoted},
		{"type: string", quoted},
		{"#include <stdio.h>", quoted},
		{"// see docs/a.md", quoted},
		{"a / b / c", quoted},
		{"char *p", quoted},
		{"(s *Service)", quoted},
		{"def f(path:str)", quoted},
		{"foo:bar", quoted},
		{`fmt.Errorf("search: %w", err)`, quoted},
		{`json:"page_size,omitempty"`, quoted},
		{`x = "abc"`, quoted},
		{`"foo`, quoted},
		{`C:\foo`, quoted},

		// Deliberate Lucene syntax.
		{"", unchanged},
		{"PaymentProcessor", unchanged},
		{"straße_1", unchanged},
		{`"extends PaymentProcessor"`, unchanged},
		{`"say \"hi\" (now)"`, unchanged},
		{`"extends PaymentProcessor"~5`, unchanged},
		{"defs:Foo", unchanged},
		{"defs:Foo bar", unchanged},
		{"defs:(Foo OR Bar)", unchanged},
		{"-path:legacy Foo", unchanged},
		{`"foo(" -path:"internal/x"`, unchanged},
		{"date:[20230101 TO 20261231]", unchanged},
		{"/norm.*Query/", unchanged},
		{"/a b/ -path:test", unchanged},
		{"foo*", unchanged},
		{"te?t", unchanged},
		{"*Service", unchanged},
		{"foo~2", unchanged},
		{"Foo AND Bar", unchanged},
		{"Foo OR Bar", unchanged},
		{"Foo NOT Bar", unchanged},
		{"(cursor OR secret) AND token", unchanged},
		{"+Payment -test", unchanged},
		{"foo -bar", unchanged},
		{`foo\(`, unchanged},

		// Valid Lucene that matches its words separately.
		{"foo bar -baz", loose},
		{"git commit -m", loose},
		{"func main -path:test", loose},
		{"Payment* Service", loose},
		{"Payment? Service", loose},
		{`return "x"`, loose},
		{`foo\( bar`, loose},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got, autoQuoted, isLoose := normalizeCodeQuery("  "+tt.query+" ", "full_text", false)
			if autoQuoted != (tt.want == quoted) || isLoose != (tt.want == loose) {
				t.Fatalf("got %q, autoQuoted = %t, loose = %t", got, autoQuoted, isLoose)
			}
			if !autoQuoted && got != tt.query {
				t.Errorf("query = %q, want it unchanged", got)
			}
			// A quoted query sent back by the caller must not be quoted again.
			if again, requoted, _ := normalizeCodeQuery(got, "full_text", false); requoted || again != got {
				t.Errorf("normalizing %q again gave %q", got, again)
			}
		})
	}
}

func TestNormalizeCodeQueryEscapesAndModes(t *testing.T) {
	tests := []struct {
		query, mode string
		tokenized   bool
		want        string
	}{
		{"map[string]any", "full_text", false, `"map[string]any"`},
		{`Errorf("a\n", err)`, "full_text", false, `"Errorf(\"a\\n\", err)"`},
		{"http.Client", "reference", false, `"http.Client"`},
		{"fix(search): crash", "history", false, `"fix(search): crash"`},
		// Definitions are indexed as bare names, and paths as components.
		{"Service.Search", "definition", false, "Service.Search"},
		{"internal/*_test.go", "path", false, "internal/*_test.go"},
		{"http.Client Do", "full_text", true, "http.Client Do"},
	}
	for _, tt := range tests {
		if got, _, loose := normalizeCodeQuery(tt.query, tt.mode, tt.tokenized); got != tt.want || loose {
			t.Errorf("normalizeCodeQuery(%q, %s, %t) = %q, loose = %t, want %q", tt.query, tt.mode, tt.tokenized, got, loose, tt.want)
		}
	}
}

func TestSearchReportsHowTheQueryWasRead(t *testing.T) {
	tests := []struct {
		query, sent, code string
	}{
		{"func (s *Service) search", `"func (s *Service) search"`, "AUTO_QUOTED_QUERY"},
		{"git commit -m", "git commit -m", "LOOSE_WORD_SEARCH"},
		{"defs:Foo", "defs:Foo", ""},
	}
	for _, tt := range tests {
		backend := &fakeBackend{}
		service := NewService(testConfig(), backend)
		code, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: tt.query})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		sentByCode := backend.searchRequests[len(backend.searchRequests)-1].Query
		read, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Project: "platform", Query: tt.query})
		if err != nil {
			t.Fatalf("SearchAndRead returned error: %v", err)
		}
		if sentByCode != tt.sent || backend.searchRequests[len(backend.searchRequests)-1].Query != tt.sent {
			t.Errorf("%q was sent as %q and %q, want %q", tt.query, sentByCode, backend.searchRequests[len(backend.searchRequests)-1].Query, tt.sent)
		}
		var want []string
		if tt.code != "" {
			want = []string{tt.code}
		}
		if got := warningCodes(code.WarningFields); !slices.Equal(got, want) {
			t.Errorf("SearchCode(%q) warnings = %v, want %v", tt.query, got, want)
		}
		if got := warningCodes(read.WarningFields); !slices.Equal(got, want) {
			t.Errorf("SearchAndRead(%q) warnings = %v, want %v", tt.query, got, want)
		}
	}
}

func TestIsMultiWord(t *testing.T) {
	if isMultiWord("one") {
		t.Error("single word reported multi-word")
	}
	if !isMultiWord("one two") {
		t.Error("two words not reported multi-word")
	}
	if isMultiWord("   ") {
		t.Error("whitespace-only reported multi-word")
	}
}

func TestQueryHasDateField(t *testing.T) {
	tests := []struct {
		query string
		want  bool
	}{
		{"date:[20230101 TO 20261231]", true},
		{"foo date:20230101", true},
		{"Engine", false},
		{"candidate:Foo", false},
		{"update:bar", false},
		{"invalidate:x", false},
		{"", false},
		{"defs:Foo", false},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			if got := queryHasDateField(tt.query); got != tt.want {
				t.Errorf("queryHasDateField(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestAppendPathExcludes(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		pathExclude string
		want        string
	}{
		{"empty exclude unchanged", `"foo bar"`, "", `"foo bar"`},
		{"single token", `"foo bar"`, "legacy", `"foo bar" -path:legacy`},
		{"multiple tokens", `"foo bar"`, "service test", `"foo bar" -path:service -path:test`},
		{"extra whitespace ignored", "Engine", "  a   b ", "Engine -path:a -path:b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := appendPathExcludes(tt.query, tt.pathExclude); got != tt.want {
				t.Errorf("appendPathExcludes(%q,%q) = %q, want %q", tt.query, tt.pathExclude, got, tt.want)
			}
		})
	}
}
