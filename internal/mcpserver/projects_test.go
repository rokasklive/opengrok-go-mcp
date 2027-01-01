// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/cache"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestListProjectsReturnsResourceURIs(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "tools"}
	service := NewService(cfg, &fakeBackend{})

	output, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects returned error: %v", err)
	}

	if len(output.Projects) != 2 {
		t.Fatalf("projects length = %d, want 2", len(output.Projects))
	}
	if output.Projects[0].ResourceURI != "opengrok://project/platform" {
		t.Fatalf("resource URI = %q, want project URI", output.Projects[0].ResourceURI)
	}
	if output.Projects[0].ProjectURL == "" {
		t.Fatal("project URL is empty, want stable search URL")
	}
}

func TestListProjectsUsesConfiguredProjects(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "tools"}
	cfg.ProjectSource = config.ProjectSourceConfigured
	service := NewService(cfg, &fakeBackend{})

	output, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects returned error: %v", err)
	}

	got := []string{}
	for _, project := range output.Projects {
		got = append(got, project.Project)
	}
	if !slices.Equal(got, []string{"platform", "tools"}) {
		t.Fatalf("projects = %#v, want configured projects", got)
	}
}

func TestListProjectsSnapshotMatchesSearchValidation(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "tools"}
	cfg.ProjectSource = config.ProjectSourceAPI
	cfg.DefaultProject = "platform"
	service := NewService(cfg, &fakeBackend{})

	output, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects returned error: %v", err)
	}
	listed := make(map[string]bool)
	for _, item := range output.Projects {
		listed[item.Project] = true
		if err := service.validateConfiguredProjects([]string{item.Project}); err != nil {
			t.Fatalf("listed project %q rejected by validation: %v", item.Project, err)
		}
	}

	if err := service.validateConfiguredProjects([]string{"unknown"}); err == nil {
		t.Fatal("validateConfiguredProjects() error = nil, want UNKNOWN_PROJECT")
	} else if !IsCode(err, codeUnknownProject) {
		t.Fatalf("validateConfiguredProjects() error = %v, want UNKNOWN_PROJECT", err)
	}
	if listed["unknown"] {
		t.Fatal("unknown project appears in list_projects output")
	}
}

func TestListProjectsFirstPageReturnsPageAndTotal(t *testing.T) {
	projects := make([]string, 120)
	for i := range projects {
		projects[i] = fmt.Sprintf("project-%03d", i)
	}
	cfg := testConfig()
	cfg.Projects = projects
	service := NewService(cfg, &fakeBackend{})

	output, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects returned error: %v", err)
	}

	if output.TotalProjects != 120 {
		t.Fatalf("TotalProjects = %d, want 120", output.TotalProjects)
	}
	if len(output.Projects) != 50 {
		t.Fatalf("projects count = %d, want 50 (first page)", len(output.Projects))
	}
	if output.NextCursor == nil {
		t.Fatal("NextCursor is nil, want non-nil (more pages remain)")
	}
	if output.Projects[0].Project != "project-000" {
		t.Fatalf("first project = %q, want project-000", output.Projects[0].Project)
	}
}

func TestListProjectsSecondPageViaCursorReturnsCorrectOffset(t *testing.T) {
	projects := make([]string, 120)
	for i := range projects {
		projects[i] = fmt.Sprintf("project-%03d", i)
	}
	cfg := testConfig()
	cfg.Projects = projects
	service := NewService(cfg, &fakeBackend{})

	firstPage, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects first page error: %v", err)
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first page NextCursor is nil")
	}

	secondPage, err := service.ListProjects(context.Background(), ListProjectsInput{
		Cursor: firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("ListProjects second page error: %v", err)
	}

	if len(secondPage.Projects) != 50 {
		t.Fatalf("second page count = %d, want 50", len(secondPage.Projects))
	}
	if secondPage.Projects[0].Project != "project-050" {
		t.Fatalf("second page first project = %q, want project-050", secondPage.Projects[0].Project)
	}
	if secondPage.NextCursor == nil {
		t.Fatal("second page NextCursor is nil, want non-nil (page 3 remains)")
	}
}

func TestListProjectsLastPageHasNoNextCursor(t *testing.T) {
	projects := make([]string, 60)
	for i := range projects {
		projects[i] = fmt.Sprintf("project-%03d", i)
	}
	cfg := testConfig()
	cfg.Projects = projects
	service := NewService(cfg, &fakeBackend{})

	firstPage, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("first ListProjects error: %v", err)
	}
	if firstPage.NextCursor == nil {
		t.Fatal("first page NextCursor is nil, expected more pages")
	}

	lastPage, err := service.ListProjects(context.Background(), ListProjectsInput{
		Cursor: firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("last ListProjects error: %v", err)
	}

	if len(lastPage.Projects) != 10 {
		t.Fatalf("last page count = %d, want 10", len(lastPage.Projects))
	}
	if lastPage.NextCursor != nil {
		t.Fatal("last page NextCursor is non-nil, want nil (no more pages)")
	}
}

func TestListProjectsInvalidCursorReturnsError(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{})
	badCursor := "not-a-valid-cursor!!!"

	_, err := service.ListProjects(context.Background(), ListProjectsInput{
		Cursor: &badCursor,
	})
	if err == nil {
		t.Fatal("ListProjects error is nil, want INVALID_CURSOR")
	}
	if !IsCode(err, "INVALID_CURSOR") {
		t.Fatalf("ListProjects error = %v, want INVALID_CURSOR", err)
	}
}

func TestListFilesReportsBackendTruncation(t *testing.T) {
	backend := &fakeBackend{
		fileEntries:       []opengrok.FileEntry{{Path: "src/main.go"}},
		fileListTruncated: true,
	}
	service := NewService(testConfig(), backend)

	output, err := service.ListFiles(context.Background(), ListFilesInput{})
	if err != nil {
		t.Fatalf("ListFiles error = %v", err)
	}
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal ListFiles output: %v", err)
	}
	if !strings.Contains(string(data), `"truncated":true`) {
		t.Fatalf("ListFiles output = %s, want truncated=true", data)
	}
	if output.Warning == nil {
		t.Fatal("ListFiles warning is nil, want truncation warning")
	}
}

func TestListFilesPopulatesPagination(t *testing.T) {
	backend := &fakeBackend{
		fileEntries: []opengrok.FileEntry{
			{Path: "src/a.go"},
			{Path: "src/b.go"},
			{Path: "src/c.go"},
		},
	}
	cfg := testConfig()
	cfg.DefaultProject = "platform"
	service := NewService(cfg, backend)

	output, err := service.ListFiles(context.Background(), ListFilesInput{PageSize: 2})
	if err != nil {
		t.Fatalf("ListFiles returned error: %v", err)
	}
	if output.TotalHits != 3 {
		t.Fatalf("TotalHits = %d, want 3", output.TotalHits)
	}
	if output.TotalPages != 2 {
		t.Fatalf("TotalPages = %d, want 2 (3 files / page size 2)", output.TotalPages)
	}
	if !output.HasMore {
		t.Fatal("HasMore = false, want true")
	}
}

func TestListFilesAcceptsPathSpellings(t *testing.T) {
	backend := &fakeBackend{fileEntries: []opengrok.FileEntry{{Path: "src/a.go"}, {Path: "src/b.go"}}}
	service := NewService(testConfig(), backend)

	first, err := service.ListFiles(context.Background(), ListFilesInput{Path: "src", PageSize: 1})
	if err != nil || first.NextCursor == nil {
		t.Fatalf("ListFiles(src) = %+v, %v, want a next page", first, err)
	}
	for _, spelling := range []string{"src", "src/", "/src/", "./src", "src//"} {
		page, err := service.ListFiles(context.Background(), ListFilesInput{Path: spelling, Cursor: first.NextCursor})
		if err != nil {
			t.Errorf("ListFiles(%q) error = %v", spelling, err)
			continue
		}
		if backend.fileListPath != "src" || page.Path != "src" || len(page.Files) != 1 || page.Files[0].Path != "src/b.go" {
			t.Errorf("ListFiles(%q) asked for %q and returned %+v", spelling, backend.fileListPath, page)
		}
	}
	for _, root := range []string{"", ".", "/", "./"} {
		if _, err := service.ListFiles(context.Background(), ListFilesInput{Path: root}); err != nil || backend.fileListPath != "" {
			t.Errorf("ListFiles(%q) asked for %q, error = %v, want the root", root, backend.fileListPath, err)
		}
	}
	// The client refuses these, so they must reach it as they are.
	for _, outside := range []string{"../infra", "src/../../infra"} {
		if _, err := service.ListFiles(context.Background(), ListFilesInput{Path: outside}); err != nil || backend.fileListPath != "../infra" {
			t.Errorf("ListFiles(%q) asked for %q, error = %v", outside, backend.fileListPath, err)
		}
	}
}

func TestListFilesMissingDirectoryExplainsPath(t *testing.T) {
	service := NewService(testConfig(), &fakeBackend{
		fileListErr: &opengrok.StatusError{Code: 404, Status: "404 Not Found", Path: "/list"},
	})
	_, err := service.ListFiles(context.Background(), ListFilesInput{Path: "platform/src"})
	body := mapToolError(err)
	if body.ErrorCode != codeFileNotFound || !strings.Contains(body.Message, "without the project name") {
		t.Errorf("error = %+v, want %s that explains the path", body, codeFileNotFound)
	}
}

// treeBackend lists a directory tree. A directory without an entry fails.
type treeBackend struct {
	fakeBackend
	tree  map[string][]opengrok.FileEntry
	block bool // wait for the deadline in every directory below the root

	calls, active, maxActive atomic.Int64
}

func (b *treeBackend) ListFilesWithMetadata(ctx context.Context, _ string, path string) ([]opengrok.FileEntry, bool, error) {
	b.calls.Add(1)
	active := b.active.Add(1)
	defer b.active.Add(-1)
	for seen := b.maxActive.Load(); active > seen && !b.maxActive.CompareAndSwap(seen, active); seen = b.maxActive.Load() {
	}
	if path != "" {
		time.Sleep(100 * time.Microsecond) // let the other requests overlap
	}
	if b.block && path != "" {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	entries, ok := b.tree[path]
	if !ok {
		return nil, false, &opengrok.StatusError{Code: 403, Path: "/list"}
	}
	return entries, false, nil
}

func TestProjectOverviewCountsNestedDirectories(t *testing.T) {
	backend := &treeBackend{tree: map[string][]opengrok.FileEntry{
		"":        {{Path: "src", IsDirectory: true}, {Path: "secret", IsDirectory: true}, {Path: "README.md", NumLines: 10}},
		"src":     {{Path: "src/api", IsDirectory: true}, {Path: "src/main.go", NumLines: 30}},
		"src/api": {{Path: "src/api/api.go", NumLines: 50}, {Path: "src/api/api.java", NumLines: 10}},
	}}
	output, err := NewService(testConfig(), backend).GetProjectOverview(context.Background(), ProjectOverviewInput{})
	if err != nil {
		t.Fatal(err)
	}
	if output.TotalFiles != 4 || output.TotalDirs != 3 || len(output.TopDirs) != 2 || len(output.TopFiles) != 1 {
		t.Errorf("overview = %+v, want 4 files, 3 dirs, 2 top dirs and 1 top file", output)
	}
	want := []LanguageStat{{"Go", 2, 80, 80}, {"Java", 1, 10, 10}, {"Markdown", 1, 10, 10}}
	if !slices.Equal(output.Languages, want) {
		t.Errorf("languages = %+v, want %+v", output.Languages, want)
	}
	if !output.Truncated || output.Warning == nil || !strings.Contains(*output.Warning, "1 of the 3 directories") {
		t.Errorf("truncated = %v, warning = %v, want the unreadable directory reported", output.Truncated, output.Warning)
	}
}

func TestProjectOverviewLimitsDirectoriesAndTopEntries(t *testing.T) {
	tree := map[string][]opengrok.FileEntry{}
	for i := range maxOverviewDirs + 10 {
		dir := fmt.Sprintf("d%03d", i)
		tree[""] = append(tree[""], opengrok.FileEntry{Path: dir, IsDirectory: true})
		tree[dir] = []opengrok.FileEntry{{Path: dir + "/a.go", NumLines: 1}}
	}
	backend := &treeBackend{tree: tree}
	cfg := testConfig()
	service := NewService(cfg, NewCachingBackend(backend, cache.New(time.Minute), 1000))
	output, err := service.GetProjectOverview(context.Background(), ProjectOverviewInput{})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := service.GetProjectOverview(context.Background(), ProjectOverviewInput{}); err != nil || again.TotalFiles != output.TotalFiles {
		t.Errorf("cached overview = %+v, %v, want the same totals", again, err)
	}
	if got := backend.calls.Load(); got != maxOverviewDirs+1 {
		t.Errorf("requests = %d, want %d for both calls", got, maxOverviewDirs+1)
	}
	if got := backend.maxActive.Load(); got < 2 || got > int64(cfg.ContextFetchConcurrency) {
		t.Errorf("concurrent requests = %d, want 2 to %d", got, cfg.ContextFetchConcurrency)
	}
	if output.TotalFiles != maxOverviewDirs || output.TotalDirs != maxOverviewDirs+10 || len(output.TopDirs) != maxTopEntries {
		t.Errorf("files = %d, dirs = %d, top dirs = %d", output.TotalFiles, output.TotalDirs, len(output.TopDirs))
	}
	if !output.Truncated || len(output.Warnings) != 2 {
		t.Errorf("truncated = %v, warnings = %+v, want one for each limit", output.Truncated, output.Warnings)
	}
}

func TestProjectOverviewStopsAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &treeBackend{block: true, tree: map[string][]opengrok.FileEntry{
			"": {{Path: "src", IsDirectory: true}, {Path: "README.md", NumLines: 1}},
		}}
		start := time.Now()
		output, err := NewService(testConfig(), backend).GetProjectOverview(context.Background(), ProjectOverviewInput{})
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed != overviewTimeout {
			t.Errorf("took %s, want %s", elapsed, overviewTimeout)
		}
		if output.TotalFiles != 1 || !output.Truncated {
			t.Errorf("overview = %+v, want the root and truncated", output)
		}
	})
}

func TestProjectOverviewStopsWhenCancelled(t *testing.T) {
	backend := &treeBackend{block: true, tree: map[string][]opengrok.FileEntry{"": {{Path: "src", IsDirectory: true}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := NewService(testConfig(), backend).GetProjectOverview(ctx, ProjectOverviewInput{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the caller's deadline", err)
	}
}

func TestProjectOverviewReportsBackendTruncation(t *testing.T) {
	backend := &fakeBackend{
		fileEntries:       []opengrok.FileEntry{{Path: "src/main.go"}},
		fileListTruncated: true,
	}
	service := NewService(testConfig(), backend)

	output, err := service.GetProjectOverview(context.Background(), ProjectOverviewInput{})
	if err != nil {
		t.Fatalf("GetProjectOverview error = %v", err)
	}
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal project overview output: %v", err)
	}
	if !strings.Contains(string(data), `"truncated":true`) {
		t.Fatalf("ProjectOverview output = %s, want truncated=true", data)
	}
	if output.Warning == nil {
		t.Fatal("ProjectOverview warning is nil, want truncation warning")
	}
}

func TestListProjectsReturnsCatalogMetadata(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform", "tools"}
	cfg.ProjectSource = config.ProjectSourceAPI
	service := NewService(cfg, &fakeBackend{})

	output, err := service.ListProjects(context.Background(), ListProjectsInput{})
	if err != nil {
		t.Fatalf("ListProjects returned error: %v", err)
	}
	if output.CatalogSource != config.ProjectSourceAPI {
		t.Fatalf("CatalogSource = %q, want api", output.CatalogSource)
	}
	if !output.CatalogIsSnapshot {
		t.Fatal("CatalogIsSnapshot = false, want true")
	}
}

func TestUnknownProjectMessageMentionsSnapshotRestart(t *testing.T) {
	cfg := testConfig()
	cfg.Projects = []string{"platform"}
	cfg.ProjectSource = config.ProjectSourceConfigured
	cfg.DefaultProject = "platform"
	service := NewService(cfg, &fakeBackend{})

	err := service.validateConfiguredProjects([]string{"unknown"})
	if err == nil {
		t.Fatal("validateConfiguredProjects() error = nil, want UNKNOWN_PROJECT")
	}
	if !IsCode(err, codeUnknownProject) {
		t.Fatalf("error = %v, want UNKNOWN_PROJECT", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "snapshot") || !strings.Contains(msg, "restart") {
		t.Fatalf("error message = %q, want snapshot and restart guidance", msg)
	}
}

func TestListProjectsForgedPageSizeCursorDoesNotPanic(t *testing.T) {
	projects := make([]string, 120)
	for i := range projects {
		projects[i] = fmt.Sprintf("project-%03d", i)
	}
	cfg := testConfig()
	cfg.Projects = projects
	service := NewService(cfg, &fakeBackend{})

	forged, err := cursor.EncodeProjects("", cursor.ProjectsState{Offset: 1, PageSize: math.MaxInt})
	if err != nil {
		t.Fatalf("EncodeProjects error: %v", err)
	}

	page, err := service.ListProjects(context.Background(), ListProjectsInput{Cursor: &forged})
	if err != nil {
		t.Fatalf("ListProjects error: %v", err)
	}
	if len(page.Projects) != 50 || page.Projects[0].Project != "project-001" {
		t.Fatalf("page = %d projects starting %q, want 50 starting project-001", len(page.Projects), page.Projects[0].Project)
	}
	if page.NextCursor == nil {
		t.Fatal("NextCursor is nil, want a cursor for the remaining projects")
	}
}

func TestProjectErrorsFitTheSurface(t *testing.T) {
	many := make([]string, maxProjectsInError+2)
	for i := range many {
		many[i] = fmt.Sprintf("p%d", i)
	}
	tools := map[string]string{
		config.ToolSurfaceFull:    "with list_projects, and follow next_cursor.",
		config.ToolSurfaceCompact: "with opengrok_projects, operation=list, and follow next_cursor.",
		config.ToolSurfaceGateway: "with opengrok_call, operation=projects.list and payload={}, and follow next_cursor.",
	}
	for surface, tool := range tools {
		for name, tt := range map[string]struct {
			projects       []string
			def, project   string
			listing        bool
			want, unwanted []string
		}{
			"none selected":           {[]string{"a", "b"}, "", "", true, []string{"Pass project, or projects", "a, b."}, []string{"List all", "default"}},
			"none selected, many":     {many, "", "", true, []string{"p49 and 2 more.", tool}, []string{"p50"}},
			"none selected, unknown":  {nil, "", "", true, []string{"ask the user"}, []string{"Known projects", "List all"}},
			"no tool to list them":    {many, "", "", false, []string{"and 2 more."}, []string{"List all"}},
			"unknown project":         {[]string{"a", "b"}, "", "x", true, []string{`"x"`, "a, b."}, []string{"default"}},
			"unknown, with a default": {[]string{"a", "b"}, "a", "x", true, []string{"a, b.", `Omit project and projects to use the default project "a"`}, nil},
		} {
			cfg := testConfig()
			cfg.ToolSurface, cfg.Projects, cfg.DefaultProject = surface, tt.projects, tt.def
			cfg.Capabilities.ListProjects = tt.listing
			_, err := NewService(cfg, &fakeBackend{}).resolveProjects(tt.project, nil, false)
			if err == nil {
				t.Fatalf("%s, %s: no error", surface, name)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s, %s: %q lacks %q", surface, name, err, want)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("%s, %s: %q contains %q", surface, name, err, unwanted)
				}
			}
		}
	}
}

// The call that project errors recommend must work as written.
func TestGatewayListsProjectsWithEmptyPayload(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceGateway
	cfg.Capabilities = allCapabilities()
	session, closeSession := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{}, "test"))
	defer closeSession()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "opengrok_call", Arguments: map[string]any{"operation": "projects.list", "payload": map[string]any{}},
	})
	if err != nil || result.IsError {
		t.Errorf("result = %+v, error = %v", result, err)
	}
}
