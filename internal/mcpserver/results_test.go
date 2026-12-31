// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func locatedHits(projects ...string) opengrok.SearchResult {
	var hits []opengrok.Hit
	for i, project := range projects {
		hits = append(hits, opengrok.Hit{Project: project, FilePath: "src/Engine.swift", LineNumber: i + 1, Tag: "class", Snippet: strPtr("class Engine"), AttributionSource: "matched_prefix"})
	}
	return opengrok.SearchResult{TotalHits: len(hits), Hits: hits}
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCompactResponseStatesLocationOnce(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{searchResult: locatedHits("platform", "platform")})
	input := SearchCodeInput{Query: "Engine", ResponseMode: "compact"}
	output, err := service.SearchCode(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"file_path":"src/Engine.swift","line_number":1,"kind":"class","snippet":"class Engine","citation":{"url":"https://grok.example.com/source/xref/platform/src/Engine.swift#1"}}`
	if got := toJSON(t, output.Results[0]); got != want {
		t.Errorf("result = %s\nwant %s", got, want)
	}
	if output.Project != "platform" {
		t.Errorf("project = %q, want it at the top level", output.Project)
	}

	links := true
	input.IncludeLinks = &links
	if output, err = service.SearchCode(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if output.Results[0].DisplayURL == "" || output.Results[0].RawURL == nil {
		t.Errorf("include_links=true returned %s", toJSON(t, output.Results[0]))
	}

	input.ResponseMode = "full"
	if output, err = service.SearchCode(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if r := output.Results[0]; r.ResultID == "" || r.Project == "" || r.ResourceURI == "" || r.Citation.Markdown == "" {
		t.Errorf("full result = %s", toJSON(t, r))
	}
}

func TestCompactResponseKeepsDifferentProjects(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "infra"}
	service := NewService(cfg, &fakeBackend{searchResult: locatedHits("platform", "infra")})
	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine", Projects: cfg.Projects, ResponseMode: "compact"})
	if err != nil {
		t.Fatal(err)
	}
	if output.Results[0].Project != "platform" || output.Results[1].Project != "infra" {
		t.Errorf("results = %s, want a project for each", toJSON(t, output.Results))
	}
}

// Every hit on the page is from a project that is not the first one searched.
func TestCompactResponseKeepsAnotherProject(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "infra"}
	service := NewService(cfg, &fakeBackend{searchResult: locatedHits("infra")})
	output, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "Engine", Projects: cfg.Projects, ResponseMode: "compact"})
	if err != nil {
		t.Fatal(err)
	}
	if output.Results[0].Project != "infra" {
		t.Errorf("result = %s, want its project", toJSON(t, output.Results[0]))
	}
}

func TestCompactCompoundResponses(t *testing.T) {
	backend := &fakeBackend{searchResult: locatedHits("platform", "platform"), fileContent: "class Engine\nclass Engine\n"}
	service := NewService(testConfig(), backend)
	ctx := context.Background()

	read, err := service.SearchAndRead(ctx, SearchAndReadInput{Query: "Engine", ResponseMode: "compact"})
	if err != nil {
		t.Fatal(err)
	}
	find, err := service.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Symbol: "Engine", ResponseMode: "compact"})
	if err != nil {
		t.Fatal(err)
	}
	cross, err := service.SearchCrossProjectReferences(ctx, CrossProjectReferencesInput{Symbol: "Engine", Projects: []string{"platform"}, ResponseMode: "compact"})
	if err != nil {
		t.Fatal(err)
	}
	if read.Results[0].Content == "" || find.Definition.Content == "" {
		t.Errorf("source is missing: %+v, %+v", read.Results[0], find.Definition)
	}
	if find.Project != "platform" || cross.Projects[0].Project != "platform" {
		t.Errorf("projects = %q, %q", find.Project, cross.Projects[0].Project)
	}
	links := true
	linked, err := service.SearchAndRead(ctx, SearchAndReadInput{Query: "Engine", ResponseMode: "compact", IncludeLinks: &links})
	if err != nil {
		t.Fatal(err)
	}
	if linked.Results[0].DisplayURL == "" || linked.Results[0].RawURL == nil || read.Results[0].DisplayURL != "" {
		t.Errorf("links = %+v, want them only on request", linked.Results[0])
	}
	for name, hits := range map[string]any{"read": read.Results, "definition": find.Definition, "references": find.References, "cross": cross.Projects[0].Results} {
		got := toJSON(t, hits)
		for _, field := range []string{"result_id", "resource_uri", "markdown", `"project"`, `"symbol"`, "attribution_source", "null"} {
			if strings.Contains(got, field) {
				t.Errorf("%s has %s: %s", name, field, got)
			}
		}
		if !strings.Contains(got, `"citation":{"url":"https://`) {
			t.Errorf("%s has no citation: %s", name, got)
		}
	}
	if find.Warning != nil || len(find.Warnings) == 0 {
		t.Errorf("warnings = %+v, want only the list", find.WarningFields)
	}
}
