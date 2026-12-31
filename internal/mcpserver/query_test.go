// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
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
		{"git commit --allow-empty -m", quoted},
		{`git commit --allow-empty -m "msg"`, quoted},
		{"func f(p *Service) error", quoted},
		{"client *http.Client", quoted},
		{"{ path: string }", quoted},
		// A * before a word is more often a pointer than a wildcard.
		{"cursor *Service", quoted},
		{"char *p", quoted},
		{"return *param", quoted},
		{"want     *string", quoted},
		{"var attributionWarning *string", quoted},
		// Slashes around a path or a comment are not a /regex/.
		{"GET /api/", quoted},
		{"cd /tmp/ && ls", quoted},
		{"/* cursor */", quoted},
		{"/** @deprecated use foo */", quoted},
		{`/*#include "mibgroup/mibII.h"*/`, quoted},
		// A minus sign or a flag among other signs of code.
		{"abs = -d", quoted},
		{"if a == -b {", quoted},
		{"x |= -y", quoted},
		{"gofmt -l .", quoted},
		{"ps aux | grep -v grep", quoted},
		{"# Test binary, built with `go test -c`", quoted},
		{"run `go test -c`", quoted},
		{"return -10", quoted},
		// && and || have nothing to join at either end.
		{"make -j &&", quoted},
		{"if a == -b ||", quoted},
		{"&& -b", quoted},
		{"foo* ||", quoted},
		{"date: 2026", quoted},
		{"path: string, name: string", quoted},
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
		{"defs: Foo", unchanged},
		{"path: internal -refs: Bar", unchanged},
		{"date: [20230101 TO 20261231]", unchanged},
		{"/a.*/ -/b.*/", unchanged},
		{"Foo AND -Bar", unchanged},
		{"Foo* || Bar", unchanged},
		{"Foo && -Bar", unchanged},
		{"Foo AND *Service", unchanged},
		{"/api/", unchanged},
		{"/(foo|bar)/ AND baz", unchanged},
		{"status -404", unchanged},
		{"-2024 +release", unchanged},
		{`full:"http.Client"`, unchanged},
		{"Foo -refs:http.Client", unchanged},
		{"Foo path:http.go", unchanged},
		{"Foo AND defs:Bar AND Baz", unchanged},
		{"NOT(Foo) AND Bar", unchanged},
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
		{"/a.*/ /b.*/ /c.*/", loose},
		{"/a.*/ /b.*/ /c/", loose},
		{"/a/ /b.*/", loose},
		// The parts of a name with punctuation match separately too.
		{"http.Client -path:vendor", loose},
		{"http.Client AND Foo", loose},
		{"Foo +max-hits", loose},
		{"$scope -test", loose},
		{"+cursor, +secret", loose},
		{"don't -test", loose},
		{"C++ -java", loose},
		{"#define -test", loose},
		{"Foo* *Service", loose},
		{"full:http.Client", loose},
		{"+refs: Service.Search", loose},
		// An operator joins only the terms next to it.
		{"They are NOT lost", loose},
		{"func main NOT test", loose},
		{"Foo AND defs:Bar Baz", loose},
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
		{"NewClient(", "reference", false, `"NewClient("`},
		{"fix(search): crash", "history", false, `"fix(search): crash"`},
		{"date: 2026", "history", false, `"date: 2026"`},
		{"fix date: parse zones", "history", false, `"fix date: parse zones"`},
		// Definitions are indexed as bare names, and paths as components.
		{"Service.Search", "definition", false, "Service.Search"},
		{"internal/*_test.go", "path", false, "internal/*_test.go"},
		{"internal/mcpserver -test", "path", false, "internal/mcpserver -test"},
		{"*.go +server", "path", false, "*.go +server"},
		{"internal/mcpserver query", "path", false, `"internal/mcpserver query"`},
		{"Foo.Bar -test*", "definition", false, "Foo.Bar -test*"},
		{"http.Client Do", "full_text", true, "http.Client Do"},
	}
	for _, tt := range tests {
		if got, _, _ := normalizeCodeQuery(tt.query, tt.mode, tt.tokenized); got != tt.want {
			t.Errorf("normalizeCodeQuery(%q, %s, %t) = %q, want %q", tt.query, tt.mode, tt.tokenized, got, tt.want)
		}
	}
	// A lone * matches everything.
	for _, mode := range []string{"full_text", "definition", "reference", "path", "history"} {
		if got, autoQuoted, loose := normalizeCodeQuery(" * ", mode, false); got != "*" || autoQuoted || loose {
			t.Errorf("%s: got %q, autoQuoted = %t, loose = %t, want * unchanged", mode, got, autoQuoted, loose)
		}
	}
	if _, _, loose := normalizeCodeQuery("http.Client Do", "full_text", true); loose {
		t.Error("tokenized query was reported as loose, although the caller asked for that")
	}
	// Quoting a qualified name would miss its uses through a variable.
	for _, query := range []string{"Service.Search", "Service::Search", "Service->Search", "Service#Search"} {
		if got, _, loose := normalizeCodeQuery(query, "reference", false); got != query || !loose {
			t.Errorf("reference query = %q, loose = %t, want %q and loose", got, loose, query)
		}
	}
}

func TestSearchReportsHowTheQueryWasRead(t *testing.T) {
	tests := []struct {
		query, sent, code string
	}{
		{"func (s *Service) search", `"func (s *Service) search"`, "AUTO_QUOTED_QUERY"},
		{"git commit -m", "git commit -m", "LOOSE_WORD_SEARCH"},
		{"defs:Foo", "defs:Foo", "INLINE_FIELDS_PICK_FILES"},
	}
	for _, tt := range tests {
		backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}}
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

func TestLooseWarningAdviceFitsMode(t *testing.T) {
	for mode, want := range map[string]string{
		"full_text":  "put it in double quotes",
		"definition": "search for the last part alone",
		"reference":  "search for the last part alone",
	} {
		service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "http.Client -test", Mode: mode})
		if err != nil {
			t.Fatalf("SearchCode returned error: %v", err)
		}
		if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0].Message, want) {
			t.Errorf("%s warnings = %+v, want one that contains %q", mode, out.Warnings, want)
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

func TestInlineFields(t *testing.T) {
	for query, want := range map[string][]string{
		"date:[20230101 TO 20261231]": {"date:"},
		"foo date: 2026":              {"date:"},
		"foo -path:a +path:b (defs:C": {"path:", "defs:"},
		"candidate:Foo update:bar":    nil,
		`"see date:2026" foo`:         nil,
		"fix date: parse zones":       nil,
		"path::join":                  nil,
	} {
		if got := inlineFields(query, false); !slices.Equal(got, want) {
			t.Errorf("inlineFields(%q) = %q, want %q", query, got, want)
		}
	}
}

// splitTerms splits exclusions such as ` -a -(+b -c)` at the outermost level.
func splitTerms(exclusions string) []string {
	var terms []string
	depth, start := 0, 0
	for i, c := range exclusions {
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ' ' && depth == 0 && strings.HasPrefix(exclusions[i:], " -"):
			if i > 0 {
				terms = append(terms, exclusions[start:i])
			}
			start = i + 2
		}
	}
	return append(terms, exclusions[start:])
}

// excludePaths is applyPathExclude for path_exclude as an agent writes it.
func excludePaths(t *testing.T, query, pathPrefix, pathExclude, mode string) (string, string) {
	t.Helper()
	values, err := pathExcludeValues(pathExclude)
	if err != nil {
		t.Fatalf("pathExcludeValues(%q): %v", pathExclude, err)
	}
	return applyPathExclude(query, pathPrefix, values, mode, false)
}

func TestApplyPathExclude(t *testing.T) {
	tests := []struct {
		exclude string
		want    string // the exclusions, as sent in OpenGrok's path field
	}{
		{"", ""},
		{"  ", ""},
		// A plain word excludes every name that contains it.
		{"test", " -*test*"},
		{"  service   test ", " -*service* -*test*"},
		{"query_test", " -*query_test*"},
		{"TEST", " -*test*"},
		{"AND", " -*and*"},
		// With a slash or a dot, whole names must match: internal/mcpserver leaves out
		// neither internal/mcpserver.go nor internal/mcpserver_old/.
		{"internal/mcpserver", ` -(+"internal/mcpserver" -"internal/mcpserver.")`},
		{"/internal/mcpserver/", ` -(+"internal/mcpserver" -"internal/mcpserver.")`},
		{"./internal", ` -((+"internal" -"internal.") OR "internal internal"~99)`},
		{"../internal/x", ` -(+"internal/x" -"internal/x.")`},
		// A name can also be both directory and file, as in server/server.go.
		{"vendor/", ` -((+"vendor" -"vendor.") OR "vendor vendor"~99)`},
		{"/vendor/", ` -((+"vendor" -"vendor.") OR "vendor vendor"~99)`},
		{"server/", ` -((+"server" -"server.") OR "server server"~99)`},
		{"server/**", ` -((+"server" -"server.") OR "server server"~99)`},
		{"**/server/**", ` -((+"server" -"server.") OR "server server"~99)`},
		{"_build/", ` -((+"_build" -"_build.") OR "_build _build"~99)`},
		{"_build/-x.go", ` -(+"_build/-x.go" -"_build/-x.go.")`},
		{"server.go", ` -(+"server.go" -"server.go.")`},
		{".github/", ` -((+".github" -".github.") OR ".github .github"~99)`},
		{".github/agents", ` -(+".github/agents" -".github/agents.")`},
		// OpenGrok indexes the dot before an extension as a name of its own, so
		// an extension does not match a directory with the same name.
		{"*.go", ` -(+". go" -". go.")`},
		{"*.pb.go", ` -(+". pb.go" -". pb.go.")`},
		{"*.AND", ` -(+". and" -". and.")`},
		{"client.*", ` -"client."`},
		// A leading dot starts a hidden name or a file extension.
		{".go", ` -((+".go" -".go.") OR ".go .go"~99) -(+". go" -". go.")`},
		{".test.ts", ` -(+".test.ts" -".test.ts.") -(+". test.ts" -". test.ts.")`},
		{".git*", ` -.git*`},
		{".env.*", ` -".env." -". env."`},
		// .* means hidden names, and must not match the dot before an extension.
		{"internal/.*", ` -(+((+"internal" -"internal.") OR "internal internal"~99) +.?*)`},
		{"**/.*", ` -.?*`},
		{".*", ` -.?*`},
		// A phrase cannot hold wildcards, so these need one term per part.
		{"_test.go", ` -(+*_test +". go" -". go.")`},
		{"*_test.go", ` -(+*_test +". go" -". go.")`},
		{"_test.*", ` -*_test`},
		{"internal/*_test.go", ` -(+((+"internal" -"internal.") OR "internal internal"~99) +*_test +". go" -". go.")`},
		{"server/*.go", ` -(+((+"server" -"server.") OR "server server"~99) +". go" -". go.")`},
		{"docs/**/*.md", ` -(+((+"docs" -"docs.") OR "docs docs"~99) +". md" -". md.")`},
		{"**/testdata/**", ` -((+"testdata" -"testdata.") OR "testdata testdata"~99)`},
		{".github/*.yml", ` -(+((+".github" -".github.") OR ".github .github"~99) +". yml" -". yml.")`},
		{"*_test", ` -*_test`},
		{"mock*", ` -mock*`},
		// Lists in braces stand for several values.
		{"*.{js,go}", ` -(+". js" -". js.") -(+". go" -". go.")`},
		{"{test,mock}", ` -*test* -*mock*`},
		{"{a,b{c,d}}/x", ` -(+"a/x" -"a/x.") -(+"bc/x" -"bc/x.") -(+"a/x" -"a/x.") -(+"bd/x" -"bd/x.")`},
		{"/{a,b}/", ` -((+"a" -"a.") OR "a a"~99) -((+"b" -"b.") OR "b b"~99)`},
		{"{id}", ` -*\{id\}*`},
		// Values are never read as Lucene syntax.
		{"a:b", ` -*a\:b*`},
		{"[id]", ` -*\[id\]*`},
		{"app/[id]", ` -(+"app/[id]" -"app/[id].")`},
		{`x"y/z\`, ` -(+"x\"y/z\\" -"x\"y/z\\.")`},
		{`"internal/x"`, ` -(+"internal/x" -"internal/x.")`},
		{"-path:x)", ` -*\-path\:x\)*`},
		{"/", ""},
		{"*", ""},
		{"/.*/", ""},
	}
	for _, tt := range tests {
		// Only full text accepts a field name in the query. Elsewhere the
		// exclusions go to the separate path field.
		for _, mode := range []string{"definition", "reference", "history"} {
			query, path := excludePaths(t, "foo", "src/", tt.exclude, mode)
			if query != "foo" || path != "src/"+tt.want {
				t.Errorf("%s, exclude %q: query = %q, path = %q, want path %q", mode, tt.exclude, query, path, "src/"+tt.want)
			}
		}
		if query, path := excludePaths(t, "foo", "src/", tt.exclude, "path"); query != "foo"+tt.want || path != "src/" {
			t.Errorf("path, exclude %q: query = %q, path = %q, want query %q", tt.exclude, query, path, "foo"+tt.want)
		}
		want := "foo"
		if tt.want != "" {
			want += " -path:" + strings.Join(splitTerms(tt.want), " -path:")
		}
		if query, path := excludePaths(t, "foo", "src/", tt.exclude, "full_text"); query != want || path != "src/" {
			t.Errorf("full_text, exclude %q: query = %q, path = %q, want query %q", tt.exclude, query, path, want)
		}
	}
}

func TestPathExcludeReachesOpenGrokInEveryMode(t *testing.T) {
	for _, tt := range []struct{ mode, query, path string }{
		{"full_text", `foo -path:*test* -path:(+"internal/x" -"internal/x.")`, `"src/"`},
		{"path", `+(foo) +("src/") -*test* -(+"internal/x" -"internal/x.")`, `"src/"`},
		{"definition", "foo", `"src/" -*test* -(+"internal/x" -"internal/x.")`},
		{"reference", "foo", `"src/" -*test* -(+"internal/x" -"internal/x.")`},
		{"history", "foo", `"src/" -*test* -(+"internal/x" -"internal/x.")`},
	} {
		backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 100, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1}}}}
		service := NewService(testConfig(), backend)
		input := SearchCodeInput{Project: "platform", Query: "foo", Mode: tt.mode, PathPrefix: "src/", PathExclude: "test internal/x", PageSize: 1}
		out, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatalf("%s: SearchCode returned error: %v", tt.mode, err)
		}
		if out.NextCursor == nil {
			t.Fatalf("%s: no next_cursor", tt.mode)
		}
		input.Cursor = out.NextCursor
		if _, err := service.SearchCode(context.Background(), input); err != nil {
			t.Fatalf("%s: second page returned error: %v", tt.mode, err)
		}
		if _, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Project: "platform", Query: "foo", Mode: tt.mode, PathPrefix: "src/", PathExclude: "test internal/x"}); err != nil {
			t.Fatalf("%s: SearchAndRead returned error: %v", tt.mode, err)
		}
		if len(backend.searchRequests) != 3 {
			t.Fatalf("%s: %d searches, want 3", tt.mode, len(backend.searchRequests))
		}
		for _, req := range backend.searchRequests {
			if req.Query != tt.query || req.PathPrefix != tt.path {
				t.Errorf("%s: sent query %q and path %q, want %q and %q", tt.mode, req.Query, req.PathPrefix, tt.query, tt.path)
			}
		}
	}
}

func TestPathExcludeKeepsRegexPaths(t *testing.T) {
	// OpenGrok reads a path as a regex only when it starts and ends with a slash.
	if _, path := excludePaths(t, "foo", "/.*server.*/", "test", "reference"); path != "/.*server.*/ -*test* -//" {
		t.Errorf("path = %q", path)
	}
	if query, _ := excludePaths(t, "/cursor.*/", "", "test", "path"); query != "/cursor.*/ -*test* -//" {
		t.Errorf("query = %q", query)
	}
	for _, regexes := range []string{"/openg.*/ OR /mcps.*/", "/openg.*/ -/mcps.*/", `/a\/b.*/`} {
		if _, path := excludePaths(t, "foo", regexes, "test", "reference"); path != regexes+" -*test* -//" {
			t.Errorf("path = %q", path)
		}
		if query, _ := excludePaths(t, regexes, "", "/x.*/", "path"); query != regexes+" -/x.*/ -//" {
			t.Errorf("query = %q", query)
		}
	}
	if _, path := excludePaths(t, "foo", "/internal/mcpserver/", "test", "reference"); path != "/internal/mcpserver/ -*test*" {
		t.Errorf("path = %q", path)
	}
	if _, path := excludePaths(t, "foo", "/.*server.*/", "", "reference"); path != "/.*server.*/" {
		t.Errorf("path = %q", path)
	}
}

func TestPathExcludeAcceptsRegexes(t *testing.T) {
	const regex = "/.*(test|mock).*/"
	for _, tt := range []struct{ mode, base, want string }{
		{"definition", "", "/.*/ -" + regex + " -//"},
		{"definition", "src/api", `/.*/ src\/api -` + regex + " -//"},
		{"definition", "a OR b", "/.*/ (a OR b) -" + regex + " -//"},
		{"definition", "/s.*/", "/s.*/ -" + regex + " -//"},
		{"path", "src/api", `/.*/ src\/api -` + regex + " -//"},
		{"full_text", "foo", "foo -path:" + regex},
	} {
		query, path := excludePaths(t, "foo", tt.base, regex, tt.mode)
		got := path
		if tt.mode != "definition" {
			got, _ = excludePaths(t, tt.base, "", regex, tt.mode)
		} else if query != "foo" {
			t.Errorf("%s: query = %q", tt.mode, query)
		}
		if got != tt.want {
			t.Errorf("%s with %q = %q, want %q", tt.mode, tt.base, got, tt.want)
		}
	}
	// A directory between slashes is not a regex.
	if _, path := excludePaths(t, "foo", "", "/vendor/", "definition"); path != `-((+"vendor" -"vendor.") OR "vendor vendor"~99)` {
		t.Errorf("path = %q", path)
	}
}

// legacyBackend rejects a leading wildcard, as OpenGrok did by default before 1.4.
type legacyBackend struct{ *fakeBackend }

func (b legacyBackend) Search(ctx context.Context, req opengrok.SearchRequest) (opengrok.SearchResult, error) {
	result, err := b.fakeBackend.Search(ctx, req)
	if regexp.MustCompile(`(?:^|[\s:+-])[*?]\S`).MatchString(req.Query + " " + req.PathPrefix) {
		return opengrok.SearchResult{}, &opengrok.StatusError{Code: http.StatusBadRequest}
	}
	return result, err
}

func TestPathExcludeWorksWithoutLeadingWildcards(t *testing.T) {
	for _, tt := range []struct{ mode, exclude, query, path string }{
		{"full_text", "test", "foo -path:/.*test.*/", `"src/"`},
		{"full_text", "_a-b?.go", `foo -path:(+/.*_a\-b./ +". go" -". go.")`, `"src/"`},
		{"path", "test", `/.*/ +(foo) +("src\/") -/.*test.*/ -//`, `"src/"`},
		{"reference", "test vendor/", "foo", `/.*/ "src\/" -/.*test.*/ -((+"vendor" -"vendor.") OR "vendor vendor"~99) -//`},
	} {
		backend := &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 100, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1}}}}
		service := NewService(testConfig(), legacyBackend{backend})
		input := SearchCodeInput{Project: "platform", Query: "foo", Mode: tt.mode, PathPrefix: "src/", PathExclude: tt.exclude, PageSize: 1}
		out, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatalf("%s, %q: %v", tt.mode, tt.exclude, err)
		}
		input.Cursor = out.NextCursor
		if _, err := service.SearchCode(context.Background(), input); err != nil {
			t.Fatalf("%s, %q, second page: %v", tt.mode, tt.exclude, err)
		}
		// The rejected search, its retry, and a second page that needs none.
		if len(backend.searchRequests) != 3 {
			t.Fatalf("%s, %q: %d searches, want 3", tt.mode, tt.exclude, len(backend.searchRequests))
		}
		for _, req := range backend.searchRequests[1:] {
			if req.Query != tt.query || req.PathPrefix != tt.path {
				t.Errorf("%s, %q: sent query %q and path %q, want %q and %q", tt.mode, tt.exclude, req.Query, req.PathPrefix, tt.query, tt.path)
			}
		}
	}
}

func TestPathExcludeRetriesOnlyForWildcards(t *testing.T) {
	for exclude, want := range map[string]int{"": 1, "vendor/": 1, "*.go": 1, "test": 2} {
		backend := &fakeBackend{searchErr: &opengrok.StatusError{Code: http.StatusBadRequest}}
		service := NewService(testConfig(), backend)
		for range 2 {
			backend.searchRequests = nil
			_, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "foo AND", PathExclude: exclude})
			var parserErr *queryParserError
			if !errors.As(err, &parserErr) {
				t.Errorf("%q: err = %v, want a query parser error", exclude, err)
			}
			if len(backend.searchRequests) != want {
				t.Errorf("%q: %d searches, want %d", exclude, len(backend.searchRequests), want)
			}
		}
	}
}

func TestPathExcludeWarningNamesEveryProject(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"app-test", "web", "web-test"}
	service := NewService(cfg, &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}})
	all := true
	for _, input := range []SearchCodeInput{
		{Query: "foo", PathExclude: "test", AllowAllProjects: &all},
		{Query: "foo", PathExclude: "test", Projects: []string{"app-test", "web", "web-test"}},
		{Query: "foo", PathExclude: "/.*-(TEST|x)/", Projects: []string{"web", "app-test", "web-test"}},
	} {
		out, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Warnings) != 1 || out.Warnings[0].Code != "PATH_EXCLUDE_MATCHES_PROJECT" ||
			!strings.Contains(out.Warnings[0].Message, `"app-test", "web-test"`) {
			t.Errorf("warnings = %+v, want both projects named", out.Warnings)
		}
	}
}

func TestPathExcludeWarnsWhenItMatchesTheProject(t *testing.T) {
	for _, tt := range []struct {
		project, exclude string
		want             bool
	}{
		{"opengrok-go-mcp", "mcp", true},
		{"opengrok-go-mcp", "vendor MCP", true},
		{"opengrok-go-mcp", "*-mcp", true},
		{"opengrok-go-mcp", "opengrok-go-mcp/", true},
		{"opengrok-go-mcp", "cmd/opengrok-go-mcp", false},
		{"opengrok-go-mcp", "mcp/", false},
		{"opengrok-go-mcp", "test", false},
		{"opengrok-go-mcp", "*_mcp.go", false},
		{"go", ".go", false},
		{"go", "*.go", false},
		{"go", "go", true},
		{"my.app", "*.app", true},
		{"my.app", "my.*", true},
		{"my.app", "app/", true},
		{"go", "_test.go", false},
		{"my.app", "my.app", true},
		{"my.app", "my/", false},
		// The project name alone satisfies the wildcard, so all Go files are gone.
		{"opengrok-go-mcp", "opengrok*.go", true},
		{"opengrok-go-mcp", "*-mcp.go", true},
		{"opengrok-go-mcp", "cmd/o*/*.go", true},
		{"opengrok-go-mcp", "opengrok-go-mcp/*.go", false},
		{"opengrok-go-mcp", "vendor/*.go", false},
		{"my.app", "app.go", false},
		{"my.app", "", false},
	} {
		cfg := testConfig()
		cfg.Projects = nil
		service := NewService(cfg, &fakeBackend{})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Project: tt.project, Query: "foo", PathExclude: tt.exclude})
		if err != nil {
			t.Fatalf("%s, %q: %v", tt.project, tt.exclude, err)
		}
		read, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Project: tt.project, Query: "foo", PathExclude: tt.exclude})
		if err != nil {
			t.Fatalf("%s, %q: %v", tt.project, tt.exclude, err)
		}
		for _, warnings := range [][]Warning{out.Warnings, read.Warnings} {
			got := slices.ContainsFunc(warnings, func(w Warning) bool { return w.Code == "PATH_EXCLUDE_MATCHES_PROJECT" })
			if got != tt.want {
				t.Errorf("project %q, path_exclude %q: warned = %v, want %v", tt.project, tt.exclude, got, tt.want)
			}
		}
	}
}

func TestPathExcludeWarnsWhenTheProjectNameSatisfiesAWildcard(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1}})
	out, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "foo", PathExclude: "plat*.go plat*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want one", out.Warnings)
	}
	for _, want := range []string{`path_exclude ("plat*") also matches`, `path_exclude ("plat*.go")`, `"platform"`} {
		if !strings.Contains(out.Warnings[0].Message, want) {
			t.Errorf("message = %q, want %s", out.Warnings[0].Message, want)
		}
	}
}

func TestPathExcludeRejectsWhatItCannotDo(t *testing.T) {
	for exclude, want := range map[string]string{
		"vendor/ !test":                      `"!test"`,
		"{a,!b}":                             `"!b"`,
		`"!test"`:                            `!test`,
		strings.Repeat("{a,b}", 30):          "too many",
		strings.Repeat("{a,b}", 6) + " test": "too many",
	} {
		backend := &fakeBackend{}
		service := NewService(testConfig(), backend)
		_, err := service.SearchCode(context.Background(), SearchCodeInput{Project: "platform", Query: "foo", PathExclude: exclude})
		if !IsCode(err, "INVALID_PATH_EXCLUDE") || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want INVALID_PATH_EXCLUDE with %s", exclude, err, want)
		}
		if _, err := service.SearchAndRead(context.Background(), SearchAndReadInput{Project: "platform", Query: "foo", PathExclude: exclude}); !IsCode(err, "INVALID_PATH_EXCLUDE") {
			t.Errorf("%q: search-and-read err = %v", exclude, err)
		}
		if len(backend.searchRequests) != 0 {
			t.Errorf("%q: sent %d searches", exclude, len(backend.searchRequests))
		}
	}
}

func TestLimitPath(t *testing.T) {
	for _, test := range []struct{ query, prefix, want string }{
		{"*_test", "", "*_test"},
		{"*_test", "internal/", "+(*_test) +(internal/)"},
		{"a OR b", "src", "+(a OR b) +(src)"},
		{"/.*test/", "internal/", `/.*/ +(/.*test/) +(internal\/) -//`},
	} {
		if got := limitPath(test.query, test.prefix); got != test.want {
			t.Errorf("limitPath(%q, %q) = %q, want %q", test.query, test.prefix, got, test.want)
		}
	}
}

func TestExactPath(t *testing.T) {
	for prefix, want := range map[string]string{
		"internal/cursor/cursor.go": `"internal/cursor/cursor.go"`,
		"/src/":                     `"/src/"`,
		"./src":                     `"src"`,
		".github":                   `".github"`,
		"src/*":                     "src/*",
		`"src/api"`:                 `"src/api"`,
		"src OR lib":                "src OR lib",
		" ":                         "",
	} {
		if got := exactPath(prefix); got != want {
			t.Errorf("exactPath(%q) = %q, want %q", prefix, got, want)
		}
	}
}
