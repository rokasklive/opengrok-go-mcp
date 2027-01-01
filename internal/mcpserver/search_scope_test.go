// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestSearchesInSeveralProjectsNameThem(t *testing.T) {
	text := "func Client() {}"
	cfg := testConfig()
	cfg.Projects = []string{"platform", "infra"}
	service := NewService(cfg, &fakeBackend{fileContent: text, searchResult: opengrok.SearchResult{TotalHits: 1,
		Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: &text}}}})
	for _, projects := range [][]string{{"platform", "infra"}, {"infra", "platform"}, {"platform"}} {
		search, err1 := service.SearchCode(t.Context(), SearchCodeInput{Query: "Client", Projects: projects, ResponseMode: "compact"})
		read, err2 := service.SearchAndRead(t.Context(), SearchAndReadInput{Query: "Client", Projects: projects, ResponseMode: "compact"})
		find, err3 := service.FindSymbolAndReferences(t.Context(), FindSymbolAndReferencesInput{Symbol: "Client", Projects: projects, ResponseMode: "compact"})
		if err1 != nil || err2 != nil || err3 != nil {
			t.Fatal(err1, err2, err3)
		}
		wantProject, want, wantInHit := "", projects, "platform"
		if len(projects) == 1 {
			wantProject, want, wantInHit = "platform", nil, ""
		}
		for name, got := range map[string]struct {
			project  string
			projects []string
			inHit    string
		}{
			"search": {search.Project, search.Projects, search.Results[0].Project},
			"read":   {read.Project, read.Projects, read.Results[0].Project},
			"find":   {find.Project, find.Projects, find.References[0].Project},
		} {
			if got.project != wantProject || !slices.Equal(got.projects, want) || got.inHit != wantInHit {
				t.Errorf("%s in %v: %+v", name, projects, got)
			}
		}
	}
}

func TestEmptySearchesSayWhatWasSearched(t *testing.T) {
	many := []string{"platform", "a", "b", "c", "d", "e", "f"}
	yes := true
	for name, test := range map[string]struct {
		known []string
		input SearchCodeInput
		want  string
	}{
		"default, others known":   {[]string{"platform", "infra"}, SearchCodeInput{}, "Only the default project platform was searched, not infra."},
		"default, many others":    {many, SearchCodeInput{}, "not a, b, c, d, e and 1 more."},
		"default, others unknown": {nil, SearchCodeInput{}, "Only the default project platform was searched. If the server has others"},
		"default is the only one": {[]string{"platform"}, SearchCodeInput{}, ""},
		"one named":               {[]string{"platform", "infra"}, SearchCodeInput{Project: "platform"}, ""},
		"several named":           {[]string{"platform", "infra"}, SearchCodeInput{Projects: []string{"infra", "platform"}}, "Searched the projects infra, platform."},
		"all":                     {[]string{"platform", "infra"}, SearchCodeInput{AllowAllProjects: &yes}, "Searched the projects platform, infra."},
	} {
		cfg := testConfig()
		cfg.Projects, cfg.DefaultProject = test.known, "platform"
		service := NewService(cfg, &fakeBackend{})
		test.input.Query = "nothing"
		search, err := service.SearchCode(t.Context(), test.input)
		if err != nil {
			t.Fatal(name, err)
		}
		fields := []WarningFields{search.WarningFields}
		if test.input.AllowAllProjects == nil { // symbol lists do not have it
			list, err := service.ListSymbols(t.Context(), ListSymbolsInput{Symbol: "nothing", Project: test.input.Project, Projects: test.input.Projects})
			if err != nil {
				t.Fatal(name, err)
			}
			fields = append(fields, list.WarningFields)
		}
		for _, field := range fields {
			text := fmt.Sprint(field.Warnings)
			if !strings.Contains(text, test.want) || test.want == "" && strings.Contains(strings.ToLower(text), "searched") {
				t.Errorf("%s: %s, want %q", name, text, test.want)
			}
		}
	}
}

func TestOperationsThatAreOffHaveAnAlternative(t *testing.T) {
	for _, surface := range []string{config.ToolSurfaceCompact, config.ToolSurfaceGateway} {
		for _, search := range []bool{true, false} {
			cfg := testConfig()
			cfg.ToolSurface = surface
			cfg.Capabilities = config.Capabilities{ListProjects: true, SearchCode: search, GetFileContext: true}
			session, done := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{}, "test"))
			for _, operation := range []string{"files", "overview"} {
				call := &mcp.CallToolParams{Name: "opengrok_projects", Arguments: map[string]any{"operation": operation}}
				if surface == config.ToolSurfaceGateway {
					name := map[string]string{"files": "files.list", "overview": "project.overview"}[operation]
					call = &mcp.CallToolParams{Name: "opengrok_call", Arguments: map[string]any{"operation": name, "payload": map[string]any{}}}
				}
				result, err := session.CallTool(t.Context(), call)
				if err != nil || !result.IsError {
					t.Fatalf("%s %s: %v, %+v", surface, operation, err, result)
				}
				text := result.Content[0].(*mcp.TextContent).Text
				if strings.Contains(text, "mode=path") != search {
					t.Errorf("%s %s, search %t: %s", surface, operation, search, text)
				}
			}
			done()
		}
	}
}

func TestAMissingFileIsNotTheWebAddressIfReadsWork(t *testing.T) {
	backend := &fakeBackend{fileErr: &opengrok.StatusError{Code: 404, Path: "/raw/platform/no.go"}}
	service := NewService(testConfig(), backend)
	read := func() string {
		_, err := service.GetFileContext(t.Context(), FileContextInput{Project: "platform", FilePath: "no.go"})
		return fmt.Sprint(err)
	}
	if text := read(); !strings.Contains(text, "WEB_BASE_URL") {
		t.Errorf("no file was read yet: %s", text)
	}
	backend.fileErr, backend.fileContent = nil, "text"
	read()
	backend.fileErr = &opengrok.StatusError{Code: 404, Path: "/raw/platform/no.go"}
	if text := read(); strings.Contains(text, "WEB_BASE_URL") || !strings.Contains(text, "no file no.go") {
		t.Errorf("after a read: %s", text)
	}
}
