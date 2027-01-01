// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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
	output, err := NewService(testConfig(), placeholderBackend(1, "package a\n")).SearchCode(context.Background(), SearchCodeInput{
		Project: "platform", Query: "if err != nil {",
	})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	if len(output.Results) != 1 || output.Results[0].LineNumber != 0 {
		t.Fatalf("results = %+v, want the hit kept without a line", output.Results)
	}
	if got := warningCodes(output.WarningFields); !slices.Equal(got, []string{"AUTO_QUOTED_QUERY", "LINE_NUMBER_UNKNOWN"}) {
		t.Errorf("warnings = %v, want LINE_NUMBER_UNKNOWN", got)
	}
}

func warningCodes(fields WarningFields) []string {
	var codes []string
	for _, warning := range fields.Warnings {
		codes = append(codes, warning.Code)
	}
	return codes
}

func TestLocatingReportsFailedReads(t *testing.T) {
	backend := placeholderBackend(2, "")
	backend.fileErr = fmt.Errorf("boom")
	service := NewService(testConfig(), backend)
	want := []string{"AUTO_QUOTED_QUERY", "FILE_READ_FAILED", "LINE_NUMBER_UNKNOWN"}

	code, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "if err != nil {"})
	if err != nil {
		t.Fatalf("SearchCode returned error: %v", err)
	}
	read, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Project: "platform", Query: "if err != nil {"})
	if err != nil {
		t.Fatalf("SearchAndRead returned error: %v", err)
	}
	if len(code.Results) != 2 || len(read.Results) != 2 {
		t.Fatalf("results = %d and %d, want both hits kept", len(code.Results), len(read.Results))
	}
	for name, fields := range map[string]WarningFields{"code": code.WarningFields, "read": read.WarningFields} {
		if got := warningCodes(fields); !slices.Equal(got, want) {
			t.Errorf("%s warnings = %v, want %v", name, got, want)
		}
		if fields.Warning == nil || strings.Contains(*fields.Warning, "Read the file") {
			t.Errorf("%s warning = %v, want no advice to read files that cannot be read", name, fields.Warnings)
		}
	}
}

// slowFiles answers searches at once and file reads after a minute.
type slowFiles struct{ *fakeBackend }

func (b slowFiles) FileContent(ctx context.Context, _, _ string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(time.Minute):
		return goSource, nil
	}
}

func TestSearchCodeDoesNotWaitForSlowFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		output, err := NewService(testConfig(), slowFiles{placeholderBackend(8, "")}).SearchCode(context.Background(), SearchCodeInput{
			Project: "platform", Query: "if err != nil {",
		})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if took := time.Since(start); took > locateTimeout {
			t.Errorf("search took %s, want at most %s", took, locateTimeout)
		}
		if len(output.Results) != 8 || !hasWarning(output.WarningFields, "FILE_READ_FAILED") {
			t.Errorf("results = %d, warnings = %v, want all 8 hits and FILE_READ_FAILED", len(output.Results), warningCodes(output.WarningFields))
		}
	})
}

func TestLocatingDoesNotDisableSearchWhenFilesRejectTheLogin(t *testing.T) {
	var fileRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/search") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, phraseResponse)
			return
		}
		fileRequests.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="files"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	client := opengrok.NewClient(server.URL+"/api/v1", server.Client(),
		opengrok.WithWebBaseURL(server.URL), opengrok.WithBasicAuthToken("dXNlcjpwYXNz"))
	service := NewService(testConfig(), client)

	var afterFirst int32
	for i := range 3 {
		output, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "if err != nil {"})
		if err != nil {
			t.Fatalf("search %d returned error: %v", i+1, err)
		}
		if len(output.Results) != 2 || !hasWarning(output.WarningFields, "FILE_READ_FAILED") {
			t.Errorf("search %d: results = %d, warnings = %v, want 2 and FILE_READ_FAILED", i+1, len(output.Results), warningCodes(output.WarningFields))
		}
		if i == 0 {
			afterFirst = fileRequests.Load()
		}
	}
	// Every rejected request can count as a failed login, so they must not add up.
	if got := fileRequests.Load(); got != afterFirst {
		t.Errorf("rejected file requests grew from %d to %d, want none after the first search", afterFirst, got)
	}
}

func TestLocatingLeavesContextForHigherRankedHits(t *testing.T) {
	expand := true
	hit := func(name string, line int) opengrok.Hit {
		snippet := "..."
		return opengrok.Hit{Project: "platform", FilePath: name, LineNumber: line, Snippet: &snippet}
	}
	var placedFirst, placedLast []opengrok.Hit
	for i := range 5 {
		placedFirst = append(placedFirst, hit(fmt.Sprintf("a%d.go", i), 7))
		placedLast = append(placedLast, hit(fmt.Sprintf("z%d.go", i), 0))
	}
	placedFirst, placedLast = append(placedFirst, placedLast...), append(placedLast, placedFirst...)

	for name, tt := range map[string]struct {
		hits []opengrok.Hit
		sort string
	}{
		"by relevance": {placedFirst, ""},
		"by path":      {placedLast, "path"},
	} {
		t.Run(name, func(t *testing.T) {
			backend := &fakeBackend{fileContent: goSource, searchResult: opengrok.SearchResult{TotalHits: 10, Hits: tt.hits}}
			output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{
				Project: "platform", Query: `"if err != nil {" OR other`, ExpandContext: &expand, Sort: tt.sort,
			})
			if err != nil {
				t.Fatalf("SearchCode returned error: %v", err)
			}
			for i, result := range output.Results {
				if (result.Context != nil) != (i < 5) {
					t.Errorf("result %d (%s) has context: %t, want it for the first 5", i, result.FilePath, result.Context != nil)
				}
			}
			if backend.fileCallCount != 5 {
				t.Errorf("file fetches = %d, want 5", backend.fileCallCount)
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
		"full field group":         {`full:("missing" OR "in it")`, 5, "in   it"},
		"skips field groups":       {`path:("alpha" OR ("within")) AND "in it"`, 5, "in   it"},
		"group after the phrase":   {`("in it" OR "missing") -path: ("alpha")`, 5, "in   it"},
		"space after the field":    {`path: "alpha" "in it"`, 5, "in   it"},
		"parenthesis in a phrase":  {`path:"(" "in it"`, 5, "in   it"},
		"escaped quote outside":    {`say\"alpha "in it"`, 5, "in   it"},
		"not in the file":          {`"no such text"`, 0, ""},
		"no phrase":                {`alpha`, 0, ""},
		"unclosed quote":           {`"alpha`, 0, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			line, text, _, _, _ := locatePhrase(content, phrasePattern(tt.query))
			if line != tt.line || text != tt.text {
				t.Errorf("locatePhrase(%s) = %d, %q, want %d, %q", tt.query, line, text, tt.line, tt.text)
			}
		})
	}

	minified := strings.Repeat("é", 5000) + " needle here " + strings.Repeat("x", 5000)
	line, text, column, _, more := locatePhrase(minified, phrasePattern(`"needle here"`))
	if more {
		t.Error("more = true, want false for a single match")
	}
	if line != 1 || text != minified || !strings.HasPrefix(text[column:], "needle here") {
		t.Errorf("long line = %d, %d bytes, match at %d, want the whole line and its match", line, len(text), column)
	}
}

func TestLocateWordsNearEachOther(t *testing.T) {
	content := "types\n// interface type\ntype a.b(c) interface\ntype T interface {\n"
	for query, want := range map[string]int{
		`"type interface"~1`:          4,
		`"type interface"~5`:          4,
		`"type interface"~6`:          3, // punctuation counts
		`"type interface"~0`:          0,
		`"type interface"`:            0,
		`"interface type"~2`:          2,
		`"type interface"~5 AND T`:    4,
		`"type T interface"~5`:        0, // more than two words are not located
		`"type b"~2 OR "T interface"`: 3,
	} {
		if line, _, _, _, _ := locatePhrase(content, phrasePattern(query)); line != want {
			t.Errorf("%s: line = %d, want %d", query, line, want)
		}
	}
	if phrasePattern(`"type T interface"~5`) != nil {
		t.Error("a query that cannot be located has a pattern, so files are read for nothing")
	}
}
