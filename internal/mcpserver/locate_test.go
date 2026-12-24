// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// OpenGrok answers a phrase it matched but could not place with one entry per
// file: no line number, and "..." for the text. Captured from a live server
// for the query "if err != nil {".
const phraseResponse = `{"time":5,"resultCount":2,"startDocument":0,"endDocument":1,"results":{` +
	`"/platform/internal/a.go":[{"line":"...","lineNumber":"","tag":null}],` +
	`"/platform/internal/b.go":[{"line":"...","lineNumber":"","tag":null}]}}`

const goSource = "package a\n\nfunc run() error {\n\tif myerr != nil {\n\t\treturn myerr\n\t}\n\tif err != nil {\n\t\treturn err\n\t}\n\tif err != nil {\n\t}\n\treturn nil\n}\n"

func phraseService(t *testing.T) *Service {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/search"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, phraseResponse)
		case strings.HasSuffix(r.URL.Path, "/file/content"):
			fmt.Fprint(w, goSource)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client := opengrok.NewClient(server.URL+"/api/v1", server.Client(), opengrok.WithWebBaseURL(server.URL))
	return NewService(testConfig(), client)
}

func placeholderBackend(files int, content string) *fakeBackend {
	backend := &fakeBackend{fileContent: content}
	for i := range files {
		snippet := "..."
		backend.searchResult.Hits = append(backend.searchResult.Hits, opengrok.Hit{
			Project: "platform", FilePath: fmt.Sprintf("f%d.go", i), Snippet: &snippet,
		})
	}
	backend.searchResult.TotalHits = files
	return backend
}

func TestSearchCodeLocatesPhraseHits(t *testing.T) {
	output, err := phraseService(t).SearchCode(context.Background(), SearchCodeInput{
		Project: "platform", Query: "if err != nil {",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if len(output.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(output.Results))
	}
	for _, result := range output.Results {
		if result.LineNumber != 7 || result.Snippet == nil || *result.Snippet != "\tif err != nil {" {
			t.Errorf("%s: line %d snippet %v, want line 7 with its text", result.FilePath, result.LineNumber, result.Snippet)
		}
		if !strings.HasSuffix(result.Citation.Title, ".go:7") || !strings.HasSuffix(result.Citation.URL, "#7") {
			t.Errorf("citation = %+v, want it to point at line 7", result.Citation)
		}
		if !strings.HasSuffix(result.ResultID, ":7") {
			t.Errorf("result_id = %q, want line 7", result.ResultID)
		}
	}
	if !hasWarning(output.WarningFields, "FIRST_MATCH_ONLY") || hasWarning(output.WarningFields, "LINE_NUMBER_UNKNOWN") {
		t.Errorf("warnings = %+v, want FIRST_MATCH_ONLY only", output.Warnings)
	}
	if output.Warning == nil || !strings.Contains(*output.Warning, "more matches: 2 (internal/a.go, internal/b.go)") {
		t.Errorf("warnings = %+v, want the files that hold more matches", output.Warnings)
	}
}

func TestSearchAndReadReturnsContentForPhraseHits(t *testing.T) {
	// More files than the default expansion limit: this operation reads every
	// file on the page anyway, so all of them are located, one fetch each.
	backend := placeholderBackend(8, goSource)
	output, err := NewService(testConfig(), backend).SearchAndRead(context.Background(), SearchAndReadInput{
		Project: "platform", Query: "if err != nil {",
	})
	if err != nil {
		t.Fatalf("SearchAndRead returned error: %v", err)
	}
	if len(output.Results) != 8 {
		t.Fatalf("results = %d, want 8", len(output.Results))
	}
	for _, result := range output.Results {
		if result.LineNumber != 7 || !strings.Contains(result.Content, "if err != nil {") {
			t.Errorf("%s: line %d content %q, want the match", result.FilePath, result.LineNumber, result.Content)
		}
	}
	if backend.fileCallCount != 8 {
		t.Errorf("file fetches = %d, want one per file", backend.fileCallCount)
	}
}

func TestSearchCodeLimitsFilesReadToLocatePhrases(t *testing.T) {
	backend := placeholderBackend(8, goSource)
	expand := true
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{
		Project: "platform", Query: "if err != nil {", ExpandContext: &expand,
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	limit := testConfig().MaxExpandedFiles
	for i, result := range output.Results {
		if located := result.LineNumber == 7; located != (i < limit) {
			t.Errorf("result %d line = %d, want the first %d located", i, result.LineNumber, limit)
		}
		if i >= limit && (result.Citation.Title != result.FilePath || strings.Contains(result.Citation.URL, "#")) {
			t.Errorf("unlocated citation = %+v, want a link to the file", result.Citation)
		}
	}
	if backend.fileCallCount != limit {
		t.Errorf("file fetches = %d, want %d shared by locating and expansion", backend.fileCallCount, limit)
	}
	if output.Results[0].Context == nil {
		t.Error("located hit has no expanded context")
	}
	if !hasWarning(output.WarningFields, "LINE_NUMBER_UNKNOWN") {
		t.Errorf("warnings = %+v, want LINE_NUMBER_UNKNOWN", output.Warnings)
	}
	if output.Warning == nil || !strings.Contains(*output.Warning, fmt.Sprintf("page_size=%d", limit)) {
		t.Errorf("warnings = %+v, want the page_size that locates every hit", output.Warnings)
	}
}

func TestSearchCodeReportsPhraseMissingFromFetchedFile(t *testing.T) {
	for name, backend := range map[string]*fakeBackend{
		"changed file": placeholderBackend(1, "package a\n"),
		"failed read":  {fileErr: fmt.Errorf("boom"), searchResult: placeholderBackend(1, "").searchResult},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{
				Project: "platform", Query: "if err != nil {",
			})
			if err != nil {
				t.Fatalf("SearchCode returned error: %v", err)
			}
			if len(output.Results) != 1 || output.Results[0].LineNumber != 0 {
				t.Fatalf("results = %+v, want the hit kept without a line", output.Results)
			}
			if !hasWarning(output.WarningFields, "LINE_NUMBER_UNKNOWN") || hasWarning(output.WarningFields, "FIRST_MATCH_ONLY") {
				t.Errorf("warnings = %+v, want LINE_NUMBER_UNKNOWN only", output.Warnings)
			}
		})
	}
}

func TestSearchCodePathHitsAreFileLevel(t *testing.T) {
	backend := placeholderBackend(1, goSource)
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{
		Project: "platform", Query: "f0.go", Mode: "path",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if backend.fileCallCount != 0 || len(output.Warnings) != 0 {
		t.Errorf("fetches = %d warnings = %+v, want neither for a path match", backend.fileCallCount, output.Warnings)
	}
	if got := output.Results[0].Citation.Title; got != "f0.go" {
		t.Errorf("citation title = %q, want f0.go", got)
	}
}

func TestLocatePhrase(t *testing.T) {
	const content = "alpha\nwithin it\n\tFoo(ctx,\n\t\tbar)\nin   it\r\nsay \"hi\" now\n"
	tests := map[string]struct {
		query string
		line  int
		text  string
	}{
		"whole words, any spacing": {`"in it"`, 5, "in   it"},
		"ignores case":             {`"foo(ctx"`, 3, "\tFoo(ctx,"},
		"spans lines":              {`"Foo(ctx, bar)"`, 3, "\tFoo(ctx,"},
		"escaped quote":            {`"say \"hi\""`, 6, `say "hi" now`},
		"any of several phrases":   {`"missing" OR "in it"`, 5, "in   it"},
		"skips path exclusions":    {`"in it" -path:"alpha"`, 5, "in   it"},
		"full field":               {`full:"in it"`, 5, "in   it"},
		"not in the file":          {`"no such text"`, 0, ""},
		"no phrase":                {`alpha`, 0, ""},
		"unclosed quote":           {`"alpha`, 0, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			line, text, _ := locatePhrase(content, phrasePattern(tt.query))
			if line != tt.line || text != tt.text {
				t.Errorf("locatePhrase(%s) = %d, %q, want %d, %q", tt.query, line, text, tt.line, tt.text)
			}
		})
	}

	minified := strings.Repeat("é", 5000) + " needle here " + strings.Repeat("x", 5000)
	line, text, more := locatePhrase(minified, phrasePattern(`"needle here"`))
	if more {
		t.Error("more = true, want false for a single match")
	}
	if line != 1 || len(text) > maxLocatedSnippetBytes || !strings.HasPrefix(text, "needle here") {
		t.Errorf("long line = %d, %d bytes, want a capped snippet starting at the match", line, len(text))
	}
}
