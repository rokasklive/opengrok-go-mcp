// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func numberedFile(lines int) string {
	var b strings.Builder
	for n := 1; n <= lines; n++ {
		fmt.Fprintf(&b, "line %d\n", n)
	}
	return b.String()
}

func TestReadLineRange(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{fileContent: numberedFile(1200)})
	tests := []struct {
		start, end         int
		wantStart, wantEnd int
		code               string
	}{
		{start: 10, end: 12, wantStart: 10, wantEnd: 12},
		{start: 7, end: 7, wantStart: 7, wantEnd: 7},
		{end: 3, wantStart: 1, wantEnd: 3},
		{start: 1190, wantStart: 1190, wantEnd: 1200},
		{start: 1190, end: 5000, wantStart: 1190, wantEnd: 1200},
		{start: 1201, code: codeInvalidLineRange},
		{start: 5, end: 4, code: codeInvalidLineRange},
		{start: -5, code: codeInvalidLineRange},
		{end: -1, code: codeInvalidLineRange},
	}
	for _, tt := range tests {
		output, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", StartLine: tt.start, EndLine: tt.end})
		if tt.code != "" {
			if !IsCode(err, tt.code) || !strings.HasPrefix(err.Error(), "Use ") {
				t.Errorf("%d-%d: error = %v, want %s that starts with the fix", tt.start, tt.end, err, tt.code)
			}
			continue
		}
		if err != nil || output.StartLine != tt.wantStart || output.EndLine != tt.wantEnd || output.Truncated || output.NextCursor != nil || output.TotalLines != 1200 {
			t.Errorf("%d-%d: output = %+v, %v", tt.start, tt.end, output, err)
			continue
		}
		lines := strings.Split(strings.TrimSuffix(output.Content, "\n"), "\n")
		if len(lines) != tt.wantEnd-tt.wantStart+1 || lines[0] != fmt.Sprintf("%d|line %d", tt.wantStart, tt.wantStart) {
			t.Errorf("%d-%d: content = %q", tt.start, tt.end, output.Content)
		}
	}
	if _, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", LineNumber: 5, StartLine: 1}); !IsCode(err, codeInvalidLineRange) {
		t.Errorf("line_number with start_line: error = %v", err)
	}
}

// A long range has several pages, and the last one stops at end_line.
func TestLineRangePages(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{fileContent: numberedFile(1200)})
	input := FileContextInput{FilePath: "a.go", StartLine: 101, EndLine: 700}
	first, err := service.GetFileContext(context.Background(), input)
	if err != nil || first.EndLine != 600 || !first.Truncated || first.NextCursor == nil {
		t.Fatalf("first page = %d-%d, %v", first.StartLine, first.EndLine, err)
	}
	for _, end := range []int{700, 0} {
		input.Cursor, input.EndLine = first.NextCursor, end
		second, err := service.GetFileContext(context.Background(), input)
		if err != nil || second.StartLine != 601 || second.EndLine != 700 || second.Truncated || second.NextCursor != nil {
			t.Errorf("end_line %d: second page = %d-%d, %v", end, second.StartLine, second.EndLine, err)
		}
	}
	// start_line does not matter with a cursor.
	input.StartLine = 800
	input.EndLine = 700
	if second, err := service.GetFileContext(context.Background(), input); err != nil || second.StartLine != 601 {
		t.Errorf("start_line after end_line with a cursor: %d-%d, %v", second.StartLine, second.EndLine, err)
	}
	// The file got shorter between the pages.
	shorter := NewService(testConfig(), &fakeBackend{fileContent: numberedFile(400)})
	if output, err := shorter.GetFileContext(context.Background(), input); !IsCode(err, codeInvalidLineRange) {
		t.Errorf("shorter file: content = %q, error = %v, want %s", output.Content, err, codeInvalidLineRange)
	}
	input.EndLine = 800
	if _, err := service.GetFileContext(context.Background(), input); !IsCode(err, codeInvalidCursor) {
		t.Errorf("another end_line: error = %v, want %s", err, codeInvalidCursor)
	}
}

func TestLineRangeOfEmptyFile(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{})
	if _, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", StartLine: 10, EndLine: 12}); !IsCode(err, codeInvalidLineRange) {
		t.Errorf("lines 10-12: error = %v, want %s", err, codeInvalidLineRange)
	}
	for _, input := range []FileContextInput{{}, {StartLine: 1, EndLine: 100}} {
		input.FilePath = "a.go"
		if output, err := service.GetFileContext(context.Background(), input); err != nil || output.Content != "" || output.TotalLines != 0 {
			t.Errorf("%d-%d: output = %+v, %v", input.StartLine, input.EndLine, output, err)
		}
	}
}

func TestAnnotationsOfRangePages(t *testing.T) {
	blame := make([]opengrok.AnnotatedLine, 1200)
	for i := range blame {
		blame[i].Revision = "old"
	}
	blame[649].Revision = "new" // line 650
	service := NewService(testConfig(), &fakeBackend{fileContent: numberedFile(1200), annotation: blame})
	input := FileContextInput{FilePath: "a.go", StartLine: 101, EndLine: 700, IncludeAnnotations: true}
	first, err := service.GetFileContext(context.Background(), input)
	if err != nil || len(first.Annotations) != 1 || first.Annotations[0].Lines != "101-600" {
		t.Fatalf("first page: annotations = %+v, %v", first.Annotations, err)
	}
	input.Cursor = first.NextCursor
	second, err := service.GetFileContext(context.Background(), input)
	if err != nil || len(second.Annotations) != 2 || second.Annotations[0].Lines != "601-649,651-700" || second.Annotations[1].Lines != "650" {
		t.Errorf("second page: annotations = %+v, %v", second.Annotations, err)
	}
}

func TestLineNumbersCanBeRemoved(t *testing.T) {
	number := regexp.MustCompile(`(?m)^\d+\|`)
	off := false
	for _, content := range []string{"a\nb\n", "a\nb", "\n\n", "\n", "3|x\n\t|y\r\n", "a\n\n"} {
		service := NewService(testConfig(), &fakeBackend{fileContent: content})
		numbered, err1 := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go"})
		plain, err2 := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", LineNumbers: &off})
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		if got := number.ReplaceAllString(numbered.Content, ""); got != content || plain.Content != content {
			t.Errorf("%q: without numbers = %q, line_numbers=false = %q", content, got, plain.Content)
		}
		if got := strings.Count(numbered.Content, "\n"); len(number.FindAllString(numbered.Content, -1)) != len(fileLines(content)) || got != strings.Count(content, "\n") {
			t.Errorf("%q: numbered = %q", content, numbered.Content)
		}
	}
	// A window that ends in an empty line numbers that line too.
	service := NewService(testConfig(), &fakeBackend{fileContent: "a\n\nb\n"})
	output, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", LineNumber: 2, Before: 1, After: -1})
	if err != nil || output.Content != "1|a\n2|" {
		t.Errorf("window = %q, %v", output.Content, err)
	}
}

func TestReadLeavesOutWhatWasNotRequested(t *testing.T) {
	on, off := true, false
	service := NewService(testConfig(), &fakeBackend{fileContent: "a\n"})
	fields := func(input FileContextInput) map[string]any {
		input.FilePath = "a.go"
		output, err := service.GetFileContext(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(output)
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	without, with := fields(FileContextInput{IncludeLinks: &off}), fields(FileContextInput{IncludeLinks: &on, IncludeAnnotations: true})
	for _, name := range []string{"display_url", "raw_url", "annotations_available"} {
		if value, ok := without[name]; ok {
			t.Errorf("%s = %v, want it left out", name, value)
		}
		if _, ok := with[name]; !ok && (name != "raw_url" || service.cfg.EnableRawLinks) {
			t.Errorf("%s is missing", name)
		}
	}
}

func TestSearchAndReadJoinsWindows(t *testing.T) {
	hit := func(file string, line int) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: file, LineNumber: line, Snippet: strPtr("x")}
	}
	backend := &fakeBackend{
		fileContent: numberedFile(100),
		// Not in the order of their lines. 13 joins the windows of 10 and 16.
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
			hit("a.go", 16), hit("a.go", 10), hit("a.go", 13), hit("a.go", 50), hit("a.go", 55), hit("b.go", 11), hit("a.go", 200),
		}},
	}
	output, err := NewService(testConfig(), backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "x", LinesBefore: 2, LinesAfter: 2, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	returned := map[string]bool{}
	for _, r := range output.Results {
		got = append(got, fmt.Sprintf("%s:%d %d-%d same as %d", r.FilePath, r.LineNumber, r.StartLine, r.EndLine, r.SameContentAsLine))
		if (r.Content == "") != (r.SameContentAsLine > 0 || r.StartLine == 0) {
			t.Errorf("line %d: content = %q", r.LineNumber, r.Content)
		}
		if r.Citation.URL == "" {
			t.Errorf("line %d has no citation", r.LineNumber)
		}
		for line := range strings.Lines(r.Content) {
			key := r.FilePath + strings.TrimSpace(line)
			if returned[key] {
				t.Errorf("returned twice: %s", key)
			}
			returned[key] = true
		}
	}
	want := []string{
		"a.go:16 8-18 same as 0", "a.go:10 8-18 same as 16", "a.go:13 8-18 same as 16",
		"a.go:50 48-52 same as 0", "a.go:55 53-57 same as 0", "b.go:11 9-13 same as 0", "a.go:200 0-0 same as 0",
	}
	if !slices.Equal(got, want) {
		t.Errorf("results =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if output.ResultsOnPage != 7 || len(returned) != 11+5+5+5 {
		t.Errorf("results_on_page = %d, lines = %d", output.ResultsOnPage, len(returned))
	}
}

func TestJoinedWindowsHaveTheirOwnSource(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"one", "two"}
	hit := func(project string, line int) opengrok.Hit {
		return opengrok.Hit{Project: project, FilePath: "a.go", LineNumber: line, Snippet: strPtr("x")}
	}
	backend := &fakeBackend{
		fileContents: map[string]string{"one:a.go": "a\nb\n\nd\ne\n", "two:a.go": "A\nB\nC\nD\nE\n"},
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{hit("one", 3), hit("one", 2), hit("two", 3), hit("two", 4)}},
	}
	output, err := NewService(cfg, backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "x", LinesBefore: 1, LinesAfter: 1})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range output.Results {
		got = append(got, r.Content)
	}
	if want := []string{"1|a\n2|b\n3|\n4|d", "", "2|B\n3|C\n4|D\n5|E", ""}; !slices.Equal(got, want) {
		t.Errorf("content = %q, want %q", got, want)
	}
}

// A server that does not count the commits must not hide those after the page.
func TestHistoryWithoutTotal(t *testing.T) {
	backend := uncountedHistory{&fakeBackend{fileContent: "x", history: []opengrok.HistoryEntry{{Revision: "a"}, {Revision: "b"}, {Revision: "c"}}}}
	service := NewService(testConfig(), backend)
	first, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go", PageSize: 2})
	if err != nil || len(first.Commits) != 2 || !first.HasMore || first.NextCursor == nil {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go", PageSize: 2, Cursor: first.NextCursor})
	if err != nil || len(second.Commits) != 1 || second.Commits[0].Revision != "c" || second.HasMore || second.NextCursor != nil {
		t.Errorf("second page = %+v, %v", second, err)
	}
}

type uncountedHistory struct{ *fakeBackend }

func (b uncountedHistory) History(ctx context.Context, project, path string, start, limit int, withFiles bool) (opengrok.History, error) {
	history, err := b.fakeBackend.History(ctx, project, path, start, limit, withFiles)
	history.Total = 0
	return history, err
}

func TestSymbolListExcludesPathsOnOldServers(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "func", Snippet: strPtr("Foo")}}}}
	output, err := NewService(testConfig(), legacyBackend{backend}).ListSymbols(context.Background(), ListSymbolsInput{Symbol: "Foo", PathExclude: "test"})
	if err != nil || len(output.Symbols) != 1 || len(backend.searchRequests) != 2 {
		t.Errorf("output = %+v, %v after %d searches", output, err, len(backend.searchRequests))
	}
}

func TestIntegersWithDecimalPoint(t *testing.T) {
	for surface, format := range map[string]string{
		config.ToolSurfaceFull:    `read_file {"file_path":"a.go","start_line":%s}`,
		config.ToolSurfaceCompact: `opengrok_read {"operation":"file","file_path":"a.go","start_line":%s}`,
		config.ToolSurfaceGateway: `opengrok_call {"operation":"file.read","payload":{"file_path":"a.go","start_line":%s}}`,
	} {
		cfg := testConfig()
		cfg.Capabilities = allCapabilities()
		cfg.ToolSurface = surface
		session, cleanup := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{fileContent: numberedFile(20)}, "test"))
		defer cleanup()
		tool, args, _ := strings.Cut(format, " ")
		for number, want := range map[string]string{"10": "10|line 10", "10.0": "10|line 10", "1e1": "10|line 10", "1.5": "INVALID_FIELD_TYPE", "1e99": "INVALID_FIELD_TYPE"} {
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(fmt.Sprintf(args, number))})
			if err != nil {
				t.Fatal(err)
			}
			if body, _ := json.Marshal(result.StructuredContent); !strings.Contains(string(body), want) {
				t.Errorf("%s: start_line %s: %.200s, want %s", surface, number, body, want)
			}
		}
	}
}

func TestCommitLinks(t *testing.T) {
	const newer, older = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	backend := &fakeBackend{
		fileContent: "x",
		fileErrors:  map[string]error{"platform:src": &opengrok.StatusError{Code: 404}},
		history:     []opengrok.HistoryEntry{{Revision: newer}, {Revision: older}},
	}
	service := NewService(testConfig(), backend)
	urls := func(path string, pageSize int) []string {
		output, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: path, PageSize: pageSize})
		if err != nil {
			t.Fatal(err)
		}
		var urls []string
		for _, commit := range output.Commits {
			urls = append(urls, strings.TrimPrefix(commit.URL, "https://grok.example.com/source"))
		}
		return urls
	}
	diff := "/diff/platform/src/a%20&b.go?r1=/platform/src/a+%26b.go%40bbbbbbbbbbbb&r2=/platform/src/a+%26b.go%40aaaaaaaaaaaa"
	if got := urls("src/a &b.go", 10); !slices.Equal(got, []string{diff, "/xref/platform/src/a%20&b.go?r=bbbbbbbbbbbb"}) {
		t.Errorf("file: urls = %q", got)
	}
	if got := urls("src/a &b.go", 1); !slices.Equal(got, []string{diff}) {
		t.Errorf("last commit of a page: urls = %q", got)
	}
	for _, directory := range []string{"src", ""} {
		if got := urls(directory, 10); !slices.Equal(got, []string{"", ""}) {
			t.Errorf("directory %q: urls = %q, want none", directory, got)
		}
	}

	backend.searchResult = opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{
		Project: "platform", FilePath: "a.go", Snippet: strPtr("a95706f6b1c2 Wed Apr 22 17:24:39 UTC 2026 Ada <ada@example.com> Fix it"),
	}}}
	on := true
	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "fix", Mode: "history", IncludeLinks: &on})
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://grok.example.com/source/xref/platform/a.go?r=a95706f6b1c2"; output.Results[0].Citation.URL != want || output.Results[0].DisplayURL != want {
		t.Errorf("commit search: result = %+v, want %s", output.Results[0], want)
	}
}

// The read that tells a file from a directory is optional.
func TestHistoryDoesNotWaitForLinks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &fakeBackend{fileBlock: true, history: []opengrok.HistoryEntry{{Revision: "a"}}}
		start := time.Now()
		output, err := NewService(testConfig(), backend).GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go"})
		if err != nil || len(output.Commits) != 1 || output.Commits[0].URL != "" {
			t.Errorf("output = %+v, %v", output, err)
		}
		if elapsed := time.Since(start); elapsed > annotationTimeout {
			t.Errorf("took %s, want at most %s", elapsed, annotationTimeout)
		}
	})
}

func TestSymbolSearchesFilterPaths(t *testing.T) {
	const filter = `"src/" -*test*`
	backend := &fakeBackend{
		fileContent:  "Foo",
		searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Tag: "func", Snippet: strPtr("Foo")}}},
	}
	service := NewService(testConfig(), backend)
	ctx := context.Background()
	calls := map[string]func(exclude string, cursor *string) (*string, error){
		"definitions": func(exclude string, cursor *string) (*string, error) {
			out, err := service.SearchSymbolDefinitions(ctx, SymbolSearchInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
		"references": func(exclude string, cursor *string) (*string, error) {
			out, err := service.SearchSymbolReferences(ctx, SymbolSearchInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
		"implementations": func(exclude string, cursor *string) (*string, error) {
			out, err := service.SearchImplementations(ctx, ImplementationSearchInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
		"cross_project": func(exclude string, cursor *string) (*string, error) {
			out, err := service.SearchCrossProjectReferences(ctx, CrossProjectReferencesInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
		"find": func(exclude string, cursor *string) (*string, error) {
			out, err := service.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
		"list": func(exclude string, cursor *string) (*string, error) {
			out, err := service.ListSymbols(ctx, ListSymbolsInput{Symbol: "Foo", PageSize: 1, PathPrefix: "src/", PathExclude: exclude, Cursor: cursor})
			return out.NextCursor, err
		},
	}
	for name, call := range calls {
		backend.searchRequests = nil
		cursor, err := call("test", nil)
		if err != nil || cursor == nil {
			t.Errorf("%s: cursor = %v, error = %v", name, cursor, err)
			continue
		}
		for _, request := range backend.searchRequests {
			if request.PathPrefix != filter || request.Query != "Foo" {
				t.Errorf("%s: path = %s, query = %s, want %s", name, request.PathPrefix, request.Query, filter)
			}
		}
		if _, err := call("test", cursor); err != nil {
			t.Errorf("%s: second page: %v", name, err)
		}
		if _, err := call("vendor/", cursor); !IsCode(err, codeInvalidCursor) {
			t.Errorf("%s: cursor with another path_exclude: error = %v, want %s", name, err, codeInvalidCursor)
		}
		if _, err := call("!test", nil); !IsCode(err, codeInvalidPathExclude) {
			t.Errorf("%s: error = %v, want %s", name, err, codeInvalidPathExclude)
		}
	}
}

func TestQueryInResponseHasNoPathFilters(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 5, Hits: []opengrok.Hit{{FilePath: "a.go", LineNumber: 1, Snippet: strPtr("x")}}}}
	service := NewService(testConfig(), backend)
	for query, want := range map[string]string{"timeout": "timeout", "two words": `"two words"`} {
		for _, mode := range []string{"full_text", "path"} {
			input := SearchCodeInput{Query: query, Mode: mode, PathPrefix: "src/", PathExclude: "test", PageSize: 1}
			first, err := service.SearchCode(context.Background(), input)
			if err != nil || first.Query != want {
				t.Errorf("%s in %s: query = %s, %v, want %s", query, mode, first.Query, err, want)
			}
			input.Cursor, input.PathExclude = first.NextCursor, "vendor"
			if _, err := service.SearchCode(context.Background(), input); !IsCode(err, codeInvalidCursor) {
				t.Errorf("%s in %s: cursor with another path_exclude: error = %v", query, mode, err)
			}
		}
	}
}

func TestEmptyCommitSearchAdvice(t *testing.T) {
	message := func(cfg config.Config, mode, query string) string {
		output, err := NewService(cfg, &fakeBackend{}).SearchCode(context.Background(), SearchCodeInput{Query: query, Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		for _, warning := range output.Warnings {
			if warning.Code == warnNoResults {
				return warning.Message
			}
		}
		t.Fatalf("no %s warning: %+v", warnNoResults, output.Warnings)
		return ""
	}
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	const wildcard, blame = "limitation*", "include_annotations=true"
	if got := message(cfg, "history", "limits"); !strings.Contains(got, wildcard) || !strings.Contains(got, blame) {
		t.Errorf("commit search: %s", got)
	}
	if got := message(cfg, "full_text", "limits"); strings.Contains(got, wildcard) || strings.Contains(got, blame) {
		t.Errorf("text search: %s", got)
	}
	cfg.Capabilities.GetFileContext = false
	if got := message(cfg, "history", "limits"); strings.Contains(got, blame) {
		t.Errorf("without file reads: %s", got)
	}
}

func TestAdviceForSeveralWords(t *testing.T) {
	tokenized := true
	for query, want := range map[string]bool{"cursor paginate": true, "cursor AND paginate": true, "cursor OR paginate": false, "cursor": false, `"two words"`: false} {
		output, err := NewService(testConfig(), &fakeBackend{}).SearchCode(context.Background(), SearchCodeInput{Query: query, Tokenized: &tokenized})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(fmt.Sprint(output.Warnings), "join the words with OR"); got != want {
			t.Errorf("%s: advice to use OR = %t, want %t: %+v", query, got, want, output.Warnings)
		}
	}
}

func TestInvalidCursorSaysWhatToDo(t *testing.T) {
	cursor := "abc"
	_, err := NewService(testConfig(), &fakeBackend{}).SearchCode(context.Background(), SearchCodeInput{Query: "x", Cursor: &cursor})
	if body := mapToolError(err); body.ErrorCode != codeInvalidCursor || !strings.Contains(body.Suggestion, "Repeat all other arguments") {
		t.Errorf("error = %+v", body)
	}
}

// Every surface rejects a name from another tool and starts with the one to use.
func TestErrorsStartWithTheRightField(t *testing.T) {
	type call struct {
		tool string
		args map[string]any
	}
	gateway := func(operation string, payload map[string]any) call {
		return call{"opengrok_call", map[string]any{"operation": operation, "payload": payload}}
	}
	tests := map[string]struct {
		surface string
		call    call
		want    string
	}{
		"limit":                      {config.ToolSurfaceCompact, call{"opengrok_search", map[string]any{"operation": "code", "query": "x", "limit": 3}}, "Use page_size instead of limit."},
		"limit, full":                {config.ToolSurfaceFull, call{"search_code", map[string]any{"query": "x", "limit": 3}}, "Use page_size instead of limit."},
		"limit, gateway":             {config.ToolSurfaceGateway, gateway("search.code", map[string]any{"query": "x", "limit": 3}), "Use page_size instead of limit."},
		"search path":                {config.ToolSurfaceCompact, call{"opengrok_search", map[string]any{"operation": "code", "query": "x", "path": "src"}}, "Use path_prefix instead of path."},
		"search path, full":          {config.ToolSurfaceFull, call{"search_code", map[string]any{"query": "x", "path": "src"}}, "Use path_prefix instead of path."},
		"read path":                  {config.ToolSurfaceCompact, call{"opengrok_read", map[string]any{"operation": "file", "path": "a.go"}}, "Use file_path instead of path."},
		"read path, full":            {config.ToolSurfaceFull, call{"read_file", map[string]any{"path": "a.go"}}, "Use file_path instead of path."},
		"read path, gateway":         {config.ToolSurfaceGateway, gateway("file.read", map[string]any{"path": "a.go"}), "Use file_path instead of path."},
		"offset and limit":           {config.ToolSurfaceCompact, call{"opengrok_read", map[string]any{"operation": "file", "file_path": "a.go", "offset": 1, "limit": 5}}, "Use start_line and end_line, which are both line numbers, to read a part of a file. Unknown"},
		"offset, full":               {config.ToolSurfaceFull, call{"read_file", map[string]any{"file_path": "a.go", "offset": 1}}, "Use start_line and end_line"},
		"line_number":                {config.ToolSurfaceCompact, call{"opengrok_read", map[string]any{"operation": "file", "file_path": "a.go", "line_number": 5}}, "Only operation=context accepts line_number."},
		"start_line":                 {config.ToolSurfaceCompact, call{"opengrok_read", map[string]any{"operation": "context", "file_path": "a.go", "line_number": 5, "start_line": 5}}, "Only operation=file accepts start_line."},
		"option of other operations": {config.ToolSurfaceCompact, call{"opengrok_symbols", map[string]any{"operation": "find", "symbol": "x", "expand_context": true}}, "Only operation=cross_project or operation=definitions"},
		"payload as a string":        {config.ToolSurfaceGateway, call{"opengrok_call", map[string]any{"operation": "file.read", "payload": `{"file_path":"a.go"}`}}, `Invalid type for field "payload": got string, want object.`},
		"no equivalent":              {config.ToolSurfaceFull, call{"search_code", map[string]any{"query": "x", "frobnicate": 3}}, `Unknown field "frobnicate".`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig()
			cfg.Capabilities = allCapabilities()
			cfg.ToolSurface = tt.surface
			session, cleanup := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{fileContent: "x"}, "test"))
			defer cleanup()
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.call.tool, Arguments: tt.call.args})
			if err != nil {
				t.Fatal(err)
			}
			if text := toolResultText(result); !result.IsError || !strings.HasPrefix(text, tt.want) {
				t.Errorf("error = %q, want it to start with %q", text, tt.want)
			}
			if details, _ := result.StructuredContent.(map[string]any)["details"].(map[string]any); details["field"] == nil {
				t.Errorf("structured error = %v, want details", result.StructuredContent)
			}
		})
	}
}
