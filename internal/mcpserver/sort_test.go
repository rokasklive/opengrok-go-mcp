// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func sortTestBackend(total int) *fakeBackend {
	hit := func(project, path string, line int) opengrok.Hit {
		return opengrok.Hit{Project: project, FilePath: path, LineNumber: line, Snippet: strPtr("x")}
	}
	return &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: total, Hits: []opengrok.Hit{
		hit("b", "a.go", 1), hit("a", "z.go", 9), hit("a", "z.go", 2), hit("a-b", "c.go", 1),
	}}}
}

func TestSortIsSentToOpenGrok(t *testing.T) {
	for _, tt := range []struct {
		sort        string
		supported   bool
		total       int
		wantBackend string
		wantWarning bool
		wantFirst   string
	}{
		{"", true, 100, "", false, "b"},
		{"relevance", true, 100, "", false, "b"},
		{"date", true, 100, "lastmodtime", false, "b"},
		{"PATH", true, 100, "fullpath", false, "a-b"},
		{"date", false, 3, "", true, "b"},
		{"date", false, 1, "", false, "b"}, // nothing to sort
		{"path", false, 100, "", true, "a-b"},
		{"path", false, 3, "", false, "a-b"}, // one page, so the order is complete
	} {
		cfg := testConfig()
		cfg.Capabilities.ServerSideSort = tt.supported
		backend := sortTestBackend(tt.total)
		output, err := NewService(cfg, backend).SearchCode(context.Background(), SearchCodeInput{
			AllowAllProjects: boolPtr(true), Query: "x", Sort: tt.sort, PageSize: 10,
		})
		if err != nil {
			t.Fatalf("%+v: %v", tt, err)
		}
		if got := backend.searchRequests[0].Sort; got != tt.wantBackend {
			t.Errorf("%+v: backend sort = %q", tt, got)
		}
		if got := hasWarning(output.WarningFields, warnSortUnsupported); got != tt.wantWarning {
			t.Errorf("%+v: SORT_UNSUPPORTED = %t", tt, got)
		}
		if got := output.Results[0].Project; got != tt.wantFirst {
			t.Errorf("%+v: first project = %q", tt, got)
		}
	}
}

func TestSortByPathAcrossPagesOfOneWindow(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities.ServerSideSort = true
	service := NewService(cfg, sortTestBackend(3))
	input := SearchCodeInput{AllowAllProjects: boolPtr(true), Query: "x", Sort: "path", PageSize: 3}

	var got []string
	for {
		output, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		for _, result := range output.Results {
			got = append(got, result.ResultID)
		}
		if output.NextCursor == nil {
			break
		}
		input.Cursor = output.NextCursor

		changed := input
		changed.Sort = "date"
		var toolErr *Error
		if _, err := service.SearchCode(context.Background(), changed); !errors.As(err, &toolErr) || toolErr.Code != codeInvalidCursor {
			t.Fatalf("cursor with another sort: err = %v, want %s", err, codeInvalidCursor)
		}
	}
	// "-" sorts before "/", as in OpenGrok's full paths.
	if want := []string{"a-b:c.go:1", "a:z.go:2", "a:z.go:9", "b:a.go:1"}; !slices.Equal(got, want) {
		t.Errorf("results = %v, want %v", got, want)
	}
}
