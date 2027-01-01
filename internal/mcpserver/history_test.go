// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestFileHistory(t *testing.T) {
	backend := &fakeBackend{}
	for range historyPageSize + 2 {
		backend.history = append(backend.history, opengrok.HistoryEntry{
			Revision: "r", Date: 1767261600000, Author: "Ada Example <ada@example.com>",
			Message: "Use a<b> and @tag\n\nCo-Authored-By: Bo <bo@example.com>\n",
		})
	}
	backend.history[1].Message = strings.Repeat("ž", maxCommitMessageLength+1)
	service := NewService(testConfig(), backend)

	first, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	want := HistoryItem{Revision: "r", Date: "2026-01-01T10:00:00Z", Author: "Ada Example", Message: "Use a<b> and @tag\n\nCo-Authored-By: Bo", URL: "https://grok.example.com/source/diff/platform/a.go?r1=/platform/a.go%40r&r2=/platform/a.go%40r"}
	if len(first.Commits) != historyPageSize || !reflect.DeepEqual(first.Commits[0], want) || first.TotalHits != historyPageSize+2 {
		t.Errorf("first page = %+v", first)
	}
	if n := utf8.RuneCountInString(first.Commits[1].Message); n != maxCommitMessageLength+1 || len(first.Warnings) != 1 || first.Warnings[0].Code != warnMessagesShortened {
		t.Errorf("long message has %d characters, warnings = %+v", n, first.Warnings)
	}

	second, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go", Cursor: first.NextCursor})
	if err != nil || len(second.Commits) != 2 || second.NextCursor != nil {
		t.Errorf("second page = %+v, %v", second, err)
	}
	if _, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "b.go", Cursor: first.NextCursor}); !IsCode(err, codeInvalidCursor) {
		t.Errorf("error = %v, want %s", err, codeInvalidCursor)
	}

	for _, path := range []string{"", "/", "."} {
		output, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: path})
		if err != nil || output.FilePath != "" || len(output.Commits) != historyPageSize {
			t.Errorf("history of %q = %+v, %v, want the project's", path, output, err)
		}
	}

	backend.history = nil
	empty, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go"})
	if err != nil || len(empty.Commits) != 0 || len(empty.Warnings) != 1 || empty.Warnings[0].Code != warnNoHistory {
		t.Errorf("no history = %+v, %v", empty, err)
	}
}

type noSuchPath struct{ Backend }

func (noSuchPath) History(context.Context, string, string, int, int, bool) (opengrok.History, error) {
	return opengrok.History{}, &opengrok.StatusError{Code: 404, Path: "/history"}
}

func TestMissingHistoryOfAProjectDoesNotBlameAPath(t *testing.T) {
	for _, projects := range [][]string{nil, {"platform"}} {
		cfg := testConfig()
		cfg.Projects = projects
		_, err := NewService(cfg, noSuchPath{&fakeBackend{}}).GetFileHistory(context.Background(), FileHistoryInput{})
		if !IsCode(err, codeFileNotFound) || !strings.Contains(err.Error(), `no history for the project "platform", so`) ||
			strings.Contains(err.Error(), "file_path") || strings.Contains(err.Error(), "query") {
			t.Errorf("error = %v", err)
		}
		if known := projects != nil; strings.Contains(err.Error(), "does not exist") == known {
			t.Errorf("known project %v: %v", known, err)
		}
	}
}

func TestMissingProjectErrorsFitTheRequest(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = nil
	service := NewService(cfg, &fakeBackend{})
	if message := service.fileError(t.Context(), "platform", "", &opengrok.StatusError{Code: 404, Path: "/raw/platform/"}).Error(); strings.Contains(message, "history") {
		t.Errorf("a read got %q", message)
	}
	if message := service.fileError(t.Context(), "a\nb", "", &opengrok.StatusError{Code: 404, Path: "/history"}).Error(); strings.Contains(message, "\n") {
		t.Errorf("the name adds a line: %q", message)
	}
}

func TestHistoryOfAnUnknownPathSaysHowToFindIt(t *testing.T) {
	_, err := NewService(testConfig(), noSuchPath{&fakeBackend{}}).GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go"})
	if !IsCode(err, codeFileNotFound) || !strings.Contains(err.Error(), "no path a.go in its copy of platform") || !strings.Contains(err.Error(), "mode=path") {
		t.Errorf("error = %v", err)
	}
}

func TestProjectHistoryNotFoundOmitsFilePathAdvice(t *testing.T) {
	for _, tc := range []struct {
		surface string
		tool    string
		args    string
	}{
		{config.ToolSurfaceFull, "get_file_history", `{"project":"platform"}`},
		{config.ToolSurfaceCompact, "opengrok_read", `{"operation":"history","project":"platform"}`},
		{config.ToolSurfaceGateway, "opengrok_call", `{"operation":"file.history","payload":{"project":"platform"}}`},
	} {
		t.Run(string(tc.surface), func(t *testing.T) {
			cfg := testConfig()
			cfg.Capabilities = allCapabilities()
			cfg.ToolSurface = tc.surface
			session, cleanup := connectMCPServer(t, NewMCPServer(cfg, noSuchPath{&fakeBackend{}}, "test"))
			defer cleanup()
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: json.RawMessage(tc.args)})
			if err != nil {
				t.Fatal(err)
			}
			text := toolResultText(result)
			if !result.IsError {
				t.Fatalf("expected error result, got %q", text)
			}
			if !strings.Contains(text, `no history for the project "platform"`) || !strings.Contains(text, "not available") {
				t.Errorf("unexpected error message: %s", text)
			}
			if strings.Contains(text, "file_path") || strings.Contains(text, "query") {
				t.Errorf("error mentions unpassed parameter: %s", text)
			}
		})
	}
}

// largeHistory has answers with files that exceed the limit.
type largeHistory struct{ *fakeBackend }

func (b largeHistory) History(ctx context.Context, project, path string, start, limit int, withFiles bool) (opengrok.History, error) {
	if withFiles {
		return opengrok.History{}, fmt.Errorf("history: %w", opengrok.ErrResponseTooLarge)
	}
	return b.fakeBackend.History(ctx, project, path, start, limit, withFiles)
}

func TestDirectoryHistoryHasFiles(t *testing.T) {
	many := []string{"/platform/a/x.go"}
	for i := range maxCommitFiles + 1 {
		many = append(many, fmt.Sprintf("/platform/src/%02d.go", i))
	}
	isDirectory := &opengrok.StatusError{Code: 404}
	backend := &fakeBackend{fileErr: isDirectory, history: []opengrok.HistoryEntry{
		{Revision: "2", Files: many},
		{Revision: "1", Files: []string{"/platform/src/z.go", "/platform/README.md", "/platform/src/z.go", "/platform/src2/a.go", "", "/platform/"}},
	}}
	history := func(b Backend, path string) FileHistoryOutput {
		t.Helper()
		output, err := NewService(testConfig(), b).GetFileHistory(context.Background(), FileHistoryInput{FilePath: path})
		if err != nil || len(output.Commits) != 2 {
			t.Fatalf("history of %q = %+v, %v", path, output, err)
		}
		return output
	}

	output := history(backend, "src")
	if first := output.Commits[0]; len(first.Files) != maxCommitFiles || first.Files[0] != "src/00.go" || first.FilesTotal != maxCommitFiles+1 {
		t.Errorf("files = %v of %d, want only those in src", first.Files, first.FilesTotal)
	}
	if second := output.Commits[1]; !slices.Equal(second.Files, []string{"src/z.go"}) || second.FilesTotal != 0 {
		t.Errorf("files = %v of %d", second.Files, second.FilesTotal)
	}
	if len(output.Warnings) != 1 || output.Warnings[0].Code != warnCommitFilesOmitted || !strings.HasPrefix(output.Warnings[0].Message, "1 of") {
		t.Errorf("warnings = %+v", output.Warnings)
	}
	output = history(backend, "")
	if first := output.Commits[0]; first.Files[0] != "a/x.go" || first.FilesTotal != len(many) {
		t.Errorf("project files = %v of %d, want all of them sorted", first.Files, first.FilesTotal)
	}
	if second := output.Commits[1]; !slices.Equal(second.Files, []string{"README.md", "src/z.go", "src2/a.go"}) {
		t.Errorf("project files = %v", second.Files)
	}

	output = history(largeHistory{backend}, "src")
	if len(output.Commits[0].Files) != 0 || len(output.Warnings) != 1 || output.Warnings[0].Code != warnCommitFilesOmitted {
		t.Errorf("too many files = %+v", output)
	}
	backend.fileErr = nil
	if output = history(largeHistory{backend}, "src/00.go"); len(output.Warnings) != 0 {
		t.Errorf("history of a file warns: %+v", output.Warnings)
	}
}

func TestAuthorName(t *testing.T) {
	for author, want := range map[string]string{
		"Ada Example <ada@example.com>": "Ada Example",
		"<ada@example.com>":             "ada",
		"ada@example.com":               "ada",
		"Ada Example (ada@example.com)": "Ada Example",
		"Ada Example ada@example.com":   "Ada Example",
		"Ada @ Home":                    "Ada @ Home",
		"ada":                           "ada",
		"":                              "",
	} {
		if got := authorName(author); got != want {
			t.Errorf("authorName(%q) = %q, want %q", author, got, want)
		}
	}
}

const fixCommit = "a95706f6 Wed Apr 22 17:24:39 UTC 2026 Ada Lovelace <1+ada@example.com> fix: guard cursor  Mail help@example.com for details.  Signed-off-by: Bob Smith bob@example.com  Co-Authored-By: Eve <eve@example.com>"

func TestCommitSearchGroupsFilesByCommit(t *testing.T) {
	other := "3d63cc7a Wed Apr 22 13:16:37 UTC 2026 ada@example.com feat: add cursor"
	hit := func(file, text string) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: file, Snippet: &text}
	}
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 3, Hits: []opengrok.Hit{
		hit("a.go", fixCommit), hit("a.go", other), hit("b.go", fixCommit), hit("c.go", fixCommit), hit("b.go", fixCommit),
	}}}
	service := NewService(testConfig(), backend)
	for _, input := range []SearchCodeInput{{Query: "cursor", Mode: "history"}, {Query: "hist:cursor"}} {
		output, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if len(output.Results) != 2 || output.ResultsOnPage != 2 {
			t.Fatalf("%+v: results = %+v, want one per commit", input, output.Results)
		}
		first, second := output.Results[0], output.Results[1]
		if first.FilePath != "a.go" || !slices.Equal(first.OtherFiles, []string{"b.go", "c.go"}) || second.OtherFiles != nil {
			t.Errorf("files = %s %v, %v", first.FilePath, first.OtherFiles, second.OtherFiles)
		}
		want := "a95706f6 Wed Apr 22 17:24:39 UTC 2026 Ada Lovelace fix: guard cursor  Mail help@example.com for details.  Signed-off-by: Bob Smith  Co-Authored-By: Eve"
		if *first.Snippet != want {
			t.Errorf("snippet = %q\nwant %q", *first.Snippet, want)
		}
		if want := "3d63cc7a Wed Apr 22 13:16:37 UTC 2026 ada feat: add cursor"; *second.Snippet != want {
			t.Errorf("snippet = %q, want %q", *second.Snippet, want)
		}
		if len(output.Warnings) != 0 {
			t.Errorf("warnings = %+v, want none", output.Warnings)
		}
	}

	read, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Query: "cursor", Mode: "history"})
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Results) != 2 || len(read.Results[0].OtherFiles) != 2 || strings.Contains(*read.Results[0].Snippet, "ada@") {
		t.Errorf("read results = %+v", read.Results)
	}
}

func TestCommitSearchSaysThatCommitsSpanPages(t *testing.T) {
	const other = "3d63cc7a Wed Apr 22 13:16:37 UTC 2026 ada feat: add cursor"
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.go", Snippet: strPtr(fixCommit)}, {Project: "platform", FilePath: "b.go", Snippet: strPtr(fixCommit)},
		{Project: "platform", FilePath: "a.go", Snippet: strPtr(other)}, {Project: "platform", FilePath: "b.go", Snippet: strPtr(other)},
	}}}
	service := NewService(testConfig(), backend)
	for _, input := range []SearchCodeInput{{Query: "cursor", Mode: "history", PageSize: 1}, {Query: "hist:cursor", PageSize: 1}} {
		first, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if got := warningCodes(first.WarningFields); !slices.Equal(got, []string{warnPageSizeTruncated, warnCommitsSpanPages}) {
			t.Errorf("first page: warnings = %v", got)
		}
		// Files of the same commit neither fill the page nor count as more commits.
		if len(first.Results) != 1 || !slices.Equal(first.Results[0].OtherFiles, []string{"b.go"}) || !strings.Contains(first.Warnings[0].Message, "hold 1 more ") {
			t.Errorf("first page = %+v, %s", first.Results, first.Warnings[0].Message)
		}
		input.Cursor = first.NextCursor
		last, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if got := warningCodes(last.WarningFields); last.HasMore || !slices.Equal(got, []string{warnCommitsSpanPages}) {
			t.Errorf("last page: warnings = %v", got)
		}
		if len(last.Results) != 1 || !strings.HasPrefix(*last.Results[0].Snippet, "3d63cc7a") || len(last.Results[0].OtherFiles) != 1 {
			t.Errorf("last page = %+v", last.Results)
		}
	}
}

func TestCommitSearchShortensLongMessages(t *testing.T) {
	text := fixCommit + strings.Repeat(" word", maxCommitSnippetLength)
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", Snippet: &text}}}}
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "word", Mode: "history"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(*output.Results[0].Snippet)); n > maxCommitSnippetLength+1 {
		t.Errorf("snippet has %d characters", n)
	}
	if got := warningCodes(output.WarningFields); !slices.Equal(got, []string{warnMessagesShortened}) {
		t.Errorf("warnings = %v", got)
	}

	hide := false
	output, err = NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "word", Mode: "history", IncludeSnippets: &hide})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none without snippets", output.Warnings)
	}
}

// The same text in a file that OpenGrok returns without a line is not a commit.
func TestCodeSearchKeepsLinesLikeCommits(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 2, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.log", Snippet: strPtr(fixCommit)},
		{Project: "platform", FilePath: "b.log", Snippet: strPtr(fixCommit)},
	}}, fileContent: "x\n"}
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "example"})
	if err != nil {
		t.Fatal(err)
	}
	if len(output.Results) != 2 || output.Results[0].Snippet != nil && *output.Results[0].Snippet != fixCommit {
		t.Errorf("results = %+v, want both files unchanged", output.Results)
	}
	if got := warningCodes(output.WarningFields); !slices.Contains(got, warnLineNumberUnknown) {
		t.Errorf("warnings = %v, want the unknown lines reported", got)
	}
}

// An address in source code is not an author.
func TestCodeSearchKeepsAddresses(t *testing.T) {
	backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
		{Project: "platform", FilePath: "a.go", LineNumber: 3, Snippet: strPtr(fixCommit)},
		{Project: "platform", FilePath: "b.go", LineNumber: 4, Snippet: strPtr("// Ada <ada@example.com>")},
	}}}
	output, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "example"})
	if err != nil {
		t.Fatal(err)
	}
	if *output.Results[0].Snippet != fixCommit || *output.Results[1].Snippet != "// Ada <ada@example.com>" {
		t.Errorf("results = %+v, want the source unchanged", output.Results)
	}
}

func TestCommitSnippetAuthors(t *testing.T) {
	const head = "a95706f6 Wed Apr 22 17:24:39 UTC 2026 "
	for text, want := range map[string]string{
		"Ada <ada@example.com> fix":                                     "Ada fix",
		"Ada B. van Lovelace <ada@example.com> fix":                     "Ada B. van Lovelace fix",
		"Ada (ada@example.com) fix":                                     "Ada fix",
		"Ada ada@example.com fix":                                       "Ada fix",
		"Ada (Core Team) ada@example.com fix":                           "Ada (Core Team) fix",
		"Ada B. C. D. E. F. Lovelace ada@example.com fix":               "Ada B. C. D. E. F. Lovelace fix",
		"ada@example.com fix: git@example.com:org/repo.git":             "ada fix: git@example.com:org/repo.git",
		"ada@example.com mail help@example.com":                         "ada mail help@example.com",
		"ada fix: mail help@example.com":                                "ada fix: mail help@example.com",
		"ada@example.com fix":                                           "ada fix",
		"ada@example.com <ada@example.com> fix":                         "ada fix",
		"bot[bot] <1+bot[bot]@example.com> fix":                         "bot[bot] fix",
		"Ada <ada@example.com> fix: git@example.com:org/repo.git":       "Ada fix: git@example.com:org/repo.git",
		"Ada <ada@example.com> fix  Reported-by: bob@example.com":       "Ada fix  Reported-by:",
		"Ada <ada@example.com> fix the paging of long lists @app.route": "Ada fix the paging of long lists @app.route",
	} {
		if got, _ := commitSnippet(head + text); got != head+want {
			t.Errorf("commitSnippet(%q) = %q, want %q", text, got[len(head):], want)
		}
	}
}

func TestDescriptionsSayThatHistoryHasFiles(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities.FileHistory = true
	gateway := buildGatewayRegistry(NewService(cfg, &fakeBackend{}), cfg)["file.history"].Manifest.Description
	if !strings.Contains(gateway, "10 of the files it changed there") {
		t.Errorf("gateway: %s", gateway)
	}
}

func TestReadOfAnUnknownPathSaysThatItCanBeADirectory(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{})
	for _, path := range []string{"/raw/platform/src", "/file/content", "/file/defs"} {
		message := service.fileError(t.Context(), "platform", "src/a.go", &opengrok.StatusError{Code: 404, Path: path}).Error()
		if !strings.Contains(message, "directory") || !strings.Contains(message, "mode=path") || strings.Contains(message, "query") || !strings.Contains(message, "no file src/a.go in its copy of platform") {
			t.Errorf("%s: %s", path, message)
		}
	}
	// If the web address is wrong, no file can be read.
	message := service.fileError(t.Context(), "platform", "src", &opengrok.StatusError{Code: 404, Path: "/raw/platform/src"}).Error()
	if !strings.Contains(message, "/raw/platform/src") || !strings.Contains(message, "OPENGROK_MCP_WEB_BASE_URL") {
		t.Errorf("raw file: %s", message)
	}
}

// The advice for a path that was not found only names what works.
func TestPathAdviceFollowsTheCapabilities(t *testing.T) {
	notFound := &opengrok.StatusError{Code: 404, Path: "/raw/platform/a.go"}
	for _, tt := range []struct {
		search, list bool
		want         string
	}{
		{true, true, "mode=path"},
		{true, false, "mode=path"},
		{false, true, "list the files"},
		{false, false, ""},
	} {
		cfg := testConfig()
		cfg.Capabilities.SearchCode, cfg.Capabilities.ListFiles = tt.search, tt.list
		service := NewService(cfg, &fakeBackend{fileErr: notFound, definitions: map[string][]opengrok.Definition{"platform:src": {}}})
		_, readErr := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go"})
		outline, err := service.GetFileOutline(context.Background(), FileOutlineInput{FilePath: "src"})
		if err != nil || readErr == nil || outline.Warning == nil {
			t.Fatalf("read error %v, outline %+v, %v", readErr, outline, err)
		}
		for _, text := range []string{readErr.Error(), *outline.Warning} {
			for _, advice := range []string{"mode=path", "list the files"} {
				if strings.Contains(text, advice) != (advice == tt.want) {
					t.Errorf("search %t, list %t: %s", tt.search, tt.list, text)
				}
			}
		}
	}
}

// The date of the copy tells a file that is newer from a wrong path.
func TestReadOfAnUnknownFileHasTheDateOfTheCopy(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities.FileHistory = true
	service := NewService(cfg, &fakeBackend{
		fileErr: &opengrok.StatusError{Code: 404, Path: "/raw/platform/a.go"},
		history: []opengrok.HistoryEntry{{Revision: "1", Date: time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC).UnixMilli()}},
	})
	_, err := service.GetFileContext(t.Context(), FileContextInput{FilePath: "a.go"})
	if err == nil || !strings.Contains(err.Error(), "newest commit in the copy of platform is from 2026-03-04") {
		t.Errorf("error = %v", err)
	}
}
