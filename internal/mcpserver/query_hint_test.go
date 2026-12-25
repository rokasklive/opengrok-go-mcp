// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// A live OpenGrok server rejected every query that has a want here, and accepted
// the others.
func TestQueryParseHint(t *testing.T) {
	for _, tt := range []struct{ mode, query, want string }{
		{"full_text", `foo AND bar(`, `character ( in bar(. To find it as text, use quotes: "bar("`},
		{"full_text", `foo OR bar)`, `character ) in bar)`},
		{"full_text", `foo AND bar()`, `character ( in bar()`},
		{"full_text", `foo AND arr[0]`, `character [ in arr[0]`},
		{"full_text", `if err != nil {`, `character {. To find it as text, use quotes: "if err != nil {"`},
		{"full_text", `foo AND "bar`, `character " in "bar. To find it as text, use quotes: "\"bar"`},
		{"full_text", `foo AND \`, `character \. To find it as text, quote it together`},
		{"full_text", `path:src/main AND foo`, `character / in path:src/main. To find it as text, use quotes: path:"src/main"`},
		{"full_text", `foo AND a:b:c`, `character : in a:b:c`},
		{"full_text", `foo AND bar!`, `character ! in bar!`},
		{"full_text", `foo -`, `character -`},
		{"full_text", `foo AND x^y`, `character ^ in x^y`},
		{"full_text", `foo AND ~x`, `character ~ in ~x`},
		{"full_text", `(foo) ~2`, `character ~ in ~2`},
		{"full_text", `foo AND (a|b)+`, `character + in (a|b)+`},
		{"full_text", `foo AND`, `cause is AND, which is an operator`},
		{"full_text", `OR foo`, `cause is OR, which is an operator`},
		{"full_text", `foo AND OR bar`, `cause is OR, which is an operator`},
		{"full_text", `(foo NOT)`, `cause is NOT, which is an operator`},
		{"reference", `foo(`, `character (. Symbols are indexed by their name alone`},
		{"definition", `a/b`, `character /. Symbols are indexed by their name alone`},
		{"path", `a[b`, `character [ in a[b`},

		{"path", `a/b`, ``},
		{"full_text", `foo AND "bar("`, ``},
		{"full_text", `foo AND bar\(`, ``},
		{"full_text", `foo AND bar(x)`, ``},
		{"full_text", `foo AND /a[b](c/`, ``},
		{"full_text", `src/main/x AND std::vector`, ``},
		{"full_text", `date:[1 TO 2] AND {a TO b}`, ``},
		{"full_text", `foo - bar + x-y`, ``},
		{"full_text", `foo! bar AND x~2 AND "a b"~3 AND y^2.5`, ``},
		{"full_text", `foo ~2 AND bar ^2`, ``},
		{"full_text", `NOT foo AND NOT bar`, ``},
	} {
		got := queryParseHint(tt.query, tt.mode)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("queryParseHint(%q, %s) = %q, want %q", tt.query, tt.mode, got, tt.want)
		}
	}
	if long := queryParseHint("foo AND ("+strings.Repeat("x", 5000), "full_text"); len(long) > 300 {
		t.Errorf("hint for a long query has %d bytes", len(long))
	}
}

func TestQueryParserErrorNamesTheCauseOnce(t *testing.T) {
	backend := &fakeBackend{searchErr: &opengrok.StatusError{Code: http.StatusBadRequest, Path: "/search"}}
	_, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{
		Query: "foo AND bar(", PathExclude: "a/b",
	})
	if err == nil {
		t.Fatal("SearchCode error = nil, want an error")
	}
	text := toolErrorText(mapToolError(err))
	if strings.Count(text, "could not parse") != 1 || !strings.Contains(text, `use quotes: "bar("`) {
		t.Errorf("error text = %q, want one sentence about the failure and the quoted form", text)
	}
}
