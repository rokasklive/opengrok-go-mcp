// SPDX-License-Identifier: Apache-2.0

package opengrok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestListProjectsSendsRequestAndDecodesProjects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %q, want %q", r.Method, http.MethodGet)
		}
		if r.URL.Path != "/api/v1/projects/indexed" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/projects/indexed")
		}

		writeJSON(t, w, []string{"platform", "infra"})
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1/", server.Client())

	projects, err := client.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}

	want := []string{"platform", "infra"}
	if !slices.Equal(projects, want) {
		t.Fatalf("ListProjects() = %#v, want %#v", projects, want)
	}
}

func TestSearchSendsQueryAndDecodesResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %q, want %q", r.Method, http.MethodGet)
		}
		if r.URL.Path != "/api/v1/search" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/search")
		}

		query := r.URL.Query()
		assertQueryValue(t, query, "full", "simulateDepletion")
		assertQueryValue(t, query, "projects", "platform")
		assertQueryValue(t, query, "maxresults", "20")
		assertQueryValue(t, query, "start", "0")
		assertQueryValue(t, query, "sort", "lastmodtime")

		response := map[string]any{
			"resultCount":   1,
			"startDocument": 3,
			"endDocument":   4,
			"results": map[string]any{
				"/platform/src/services/engine.go": []map[string]string{
					{
						"line":       "func <b>simulateDepletion</b>() {}",
						"lineNumber": "42",
						"tag":        "func",
					},
				},
			},
		}
		writeJSON(t, w, response)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	result, err := client.Search(context.Background(), SearchRequest{
		Projects: []string{"platform"},
		Query:    "simulateDepletion",
		Mode:     ModeFullText,
		Limit:    20,
		Offset:   0,
		Sort:     SortByDate,
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}

	if result.TotalHits != 1 {
		t.Fatalf("TotalHits = %d, want %d", result.TotalHits, 1)
	}
	if result.Start != 3 {
		t.Fatalf("Start = %d, want %d", result.Start, 3)
	}
	if result.End != 4 {
		t.Fatalf("End = %d, want %d", result.End, 4)
	}
	if len(result.Hits) != 1 {
		t.Fatalf("len(Hits) = %d, want %d", len(result.Hits), 1)
	}

	hit := result.Hits[0]
	if hit.Project != "platform" {
		t.Fatalf("Hit.Project = %q, want %q", hit.Project, "platform")
	}
	if hit.FilePath != "src/services/engine.go" {
		t.Fatalf("Hit.FilePath = %q, want %q", hit.FilePath, "src/services/engine.go")
	}
	if hit.LineNumber != 42 {
		t.Fatalf("Hit.LineNumber = %d, want %d", hit.LineNumber, 42)
	}
	if *hit.Snippet != "func simulateDepletion() {}" {
		t.Fatalf("Hit.Snippet = %q, want %q", *hit.Snippet, "func simulateDepletion() {}")
	}
	if hit.Tag != "func" {
		t.Fatalf("Hit.Tag = %q, want %q", hit.Tag, "func")
	}
}

func TestSearchAllProjectsDerivesProjectFromResultPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/search")
		}
		if got := r.URL.Query()["projects"]; len(got) != 0 {
			t.Fatalf("projects query = %#v, want absent", got)
		}

		writeJSON(t, w, map[string]any{
			"resultCount":   1,
			"startDocument": 0,
			"endDocument":   1,
			"results": map[string]any{
				"/platform/src/Engine.swift": []map[string]any{
					{
						"line":       "final class Engine {}",
						"lineNumber": 42,
					},
				},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	result, err := client.Search(context.Background(), SearchRequest{
		Query: "Engine",
		Mode:  ModeFullText,
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Hits) != 1 {
		t.Fatalf("len(Hits) = %d, want 1", len(result.Hits))
	}

	hit := result.Hits[0]
	if hit.Project != "platform" {
		t.Fatalf("Hit.Project = %q, want %q", hit.Project, "platform")
	}
	if hit.FilePath != "src/Engine.swift" {
		t.Fatalf("Hit.FilePath = %q, want %q", hit.FilePath, "src/Engine.swift")
	}
}

func TestNormalizePathUsesLongestProjectPrefix(t *testing.T) {
	project, filePath, source, uncertain := normalizePath("/app-tools/src/Main.go", []string{"app", "app-tools"}, "app")
	if project != "app-tools" || filePath != "src/Main.go" || source != "matched_prefix" || uncertain {
		t.Fatalf("normalizePath() = (%q, %q, %q, %v), want app-tools/src/Main.go matched_prefix certain", project, filePath, source, uncertain)
	}
}

func TestNormalizePathMarksMultiProjectUnknownPathUncertain(t *testing.T) {
	project, filePath, source, uncertain := normalizePath("src/Main.go", []string{"app", "infra"}, "app")
	if project != "" || filePath != "src/Main.go" || source != "unknown" || !uncertain {
		t.Fatalf("normalizePath() = (%q, %q, %q, %v), want uncertain unknown unassigned path", project, filePath, source, uncertain)
	}
}

func TestNormalizePathAllowsSingleProjectUnprefixedPath(t *testing.T) {
	project, filePath, source, uncertain := normalizePath("src/Main.go", []string{"app"}, "fallback")
	if project != "app" || filePath != "src/Main.go" || source != "first_project_fallback" || uncertain {
		t.Fatalf("normalizePath() = (%q, %q, %q, %v), want single project first_project_fallback attribution", project, filePath, source, uncertain)
	}
}

func TestNormalizePathReturnsSource(t *testing.T) {
	tests := []struct {
		name           string
		path           string
		projects       []string
		defaultProject string
		wantProject    string
		wantFilePath   string
		wantSource     string
		wantUncertain  bool
	}{
		{
			name:           "matched_prefix",
			path:           "/platform/src/main.go",
			projects:       []string{"platform"},
			defaultProject: "",
			wantProject:    "platform",
			wantFilePath:   "src/main.go",
			wantSource:     "matched_prefix",
			wantUncertain:  false,
		},
		{
			name:           "path_first_segment",
			path:           "/platform/src/main.go",
			projects:       []string{},
			defaultProject: "",
			wantProject:    "platform",
			wantFilePath:   "src/main.go",
			wantSource:     "path_first_segment",
			wantUncertain:  false,
		},
		{
			name:           "default_project_fallback",
			path:           "main.go",
			projects:       []string{},
			defaultProject: "platform",
			wantProject:    "platform",
			wantFilePath:   "main.go",
			wantSource:     "default_project_fallback",
			wantUncertain:  false,
		},
		{
			name:           "first_project_fallback",
			path:           "src/main.go",
			projects:       []string{"platform"},
			defaultProject: "",
			wantProject:    "platform",
			wantFilePath:   "src/main.go",
			wantSource:     "first_project_fallback",
			wantUncertain:  false,
		},
		{
			name:           "unknown_multi_project",
			path:           "src/main.go",
			projects:       []string{"platform", "infra"},
			defaultProject: "",
			wantProject:    "",
			wantFilePath:   "src/main.go",
			wantSource:     "unknown",
			wantUncertain:  true,
		},
		{
			name:           "unknown_no_projects_no_default",
			path:           "main.go",
			projects:       []string{},
			defaultProject: "",
			wantProject:    "",
			wantFilePath:   "main.go",
			wantSource:     "unknown",
			wantUncertain:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, filePath, source, uncertain := normalizePath(tt.path, tt.projects, tt.defaultProject)
			if project != tt.wantProject {
				t.Fatalf("project = %q, want %q", project, tt.wantProject)
			}
			if filePath != tt.wantFilePath {
				t.Fatalf("filePath = %q, want %q", filePath, tt.wantFilePath)
			}
			if source != tt.wantSource {
				t.Fatalf("source = %q, want %q", source, tt.wantSource)
			}
			if uncertain != tt.wantUncertain {
				t.Fatalf("uncertain = %v, want %v", uncertain, tt.wantUncertain)
			}
		})
	}
}

func TestSearchIncludesAttributionSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/search")
		}

		writeJSON(t, w, map[string]any{
			"resultCount":   1,
			"startDocument": 0,
			"endDocument":   1,
			"results": map[string]any{
				"/platform/src/Engine.swift": []map[string]any{
					{
						"line":       "final class Engine {}",
						"lineNumber": 42,
					},
				},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	result, err := client.Search(context.Background(), SearchRequest{
		Projects: []string{"platform"},
		Query:    "Engine",
		Mode:     ModeFullText,
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if len(result.Hits) != 1 {
		t.Fatalf("len(Hits) = %d, want 1", len(result.Hits))
	}

	hit := result.Hits[0]
	if hit.AttributionSource != "matched_prefix" {
		t.Fatalf("AttributionSource = %q, want %q", hit.AttributionSource, "matched_prefix")
	}
}

func TestSearchModeMapping(t *testing.T) {
	tests := []struct {
		name  string
		mode  Mode
		param string
	}{
		{name: "definition", mode: ModeDefinition, param: "def"},
		{name: "reference", mode: ModeReference, param: "symbol"},
		{name: "path", mode: ModePath, param: "path"},
		{name: "history", mode: ModeHistory, param: "hist"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/search" {
					t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/search")
				}
				assertQueryValue(t, r.URL.Query(), tt.param, "needle")
				writeJSON(t, w, emptySearchResponse())
			}))
			defer server.Close()

			client := NewClient(server.URL+"/api/v1", server.Client())

			_, err := client.Search(context.Background(), SearchRequest{
				Projects: []string{"platform"},
				Query:    "needle",
				Mode:     tt.mode,
			})
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
		})
	}
}

func TestSearchFileTypeAndPathPrefix(t *testing.T) {
	tests := []struct {
		name     string
		request  SearchRequest
		wantPath string
	}{
		{
			name: "path prefix sets path restriction for non-path mode",
			request: SearchRequest{
				Projects:   []string{"platform"},
				Query:      "simulateDepletion",
				Mode:       ModeFullText,
				PathPrefix: "src/services",
				FileType:   "swift",
			},
			wantPath: "src/services",
		},
		{
			name: "path mode query wins over path prefix",
			request: SearchRequest{
				Projects:   []string{"platform"},
				Query:      "Engine.swift",
				Mode:       ModePath,
				PathPrefix: "src/services",
				FileType:   "swift",
			},
			wantPath: "Engine.swift",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/search" {
					t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/search")
				}
				query := r.URL.Query()
				assertQueryValue(t, query, "type", "swift")
				assertQueryValue(t, query, "path", tt.wantPath)
				writeJSON(t, w, emptySearchResponse())
			}))
			defer server.Close()

			client := NewClient(server.URL+"/api/v1", server.Client())

			_, err := client.Search(context.Background(), tt.request)
			if err != nil {
				t.Fatalf("Search() error = %v, want nil", err)
			}
		})
	}
}

func TestFileContentSendsRequestAndDecodesJSONOrRawText(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		contentType string
		want        string
	}{
		{
			name:        "JSON",
			body:        `{"contents":"one\ntwo\n"}`,
			contentType: "application/json",
			want:        "one\ntwo\n",
		},
		{
			name:        "JSON with charset",
			body:        `{"contents":"one\ntwo\n"}`,
			contentType: "application/json; charset=utf-8",
			want:        "one\ntwo\n",
		},
		{
			name:        "raw text",
			body:        "one\ntwo\n",
			contentType: "text/plain",
			want:        "one\ntwo\n",
		},
		{
			name:        "raw JSON source file",
			body:        "{\"name\": \"pkg\"}\n",
			contentType: "text/plain",
			want:        "{\"name\": \"pkg\"}\n",
		},
		{
			name:        "raw JSON source file with contents key",
			body:        `{"contents":"spoof"}`,
			contentType: "text/plain",
			want:        `{"contents":"spoof"}`,
		},
		{
			name:        "JSON-typed source file without envelope",
			body:        "{\"name\": \"pkg\"}\n",
			contentType: "application/json",
			want:        "{\"name\": \"pkg\"}\n",
		},
		{
			name:        "raw null",
			body:        "null",
			contentType: "text/plain",
			want:        "null",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Fatalf("method = %q, want %q", r.Method, http.MethodGet)
				}
				if r.URL.Path != "/api/v1/file/content" {
					t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/file/content")
				}

				query := r.URL.Query()
				if _, ok := query["project"]; ok {
					t.Fatalf("query project = %#v, want absent", query["project"])
				}
				assertQueryValue(t, query, "path", "platform/src/Engine.swift")

				w.Header().Set("Content-Type", tt.contentType)
				if _, err := w.Write([]byte(tt.body)); err != nil {
					t.Fatalf("Write() error = %v", err)
				}
			}))
			defer server.Close()

			client := NewClient(server.URL+"/api/v1", server.Client())

			got, err := client.FileContent(context.Background(), "platform", "src/Engine.swift")
			if err != nil {
				t.Fatalf("FileContent() error = %v, want nil", err)
			}
			if got != tt.want {
				t.Fatalf("FileContent() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFileContentFallsBackToRawWebURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/file/content":
			http.Error(w, "forbidden", http.StatusUnauthorized)
		case "/source/raw/platform/src/Engine.swift":
			if gotAuth := r.Header.Get("Authorization"); gotAuth != "Basic basic-token-value" {
				t.Fatalf("Authorization = %q, want Basic header", gotAuth)
			}
			if _, err := w.Write([]byte("one\ntwo\n")); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
		default:
			t.Fatalf("path = %q, want file API or raw web URL", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithWebBaseURL(server.URL+"/source"),
		WithBasicAuthToken("basic-token-value"),
	)

	got, err := client.FileContent(context.Background(), "platform", "src/Engine.swift")
	if err != nil {
		t.Fatalf("FileContent() error = %v, want nil", err)
	}
	if got != "one\ntwo\n" {
		t.Fatalf("FileContent() = %q, want raw content", got)
	}
}

func TestDoGETAcceptsResponseAtMaximumSize(t *testing.T) {
	body := bytes.Repeat([]byte("x"), maxResponseBytes)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(body); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client())
	got, _, _, err := client.doGET(context.Background(), server.URL, "/", "api")
	if err != nil {
		t.Fatalf("doGET() error = %v, want nil", err)
	}
	if len(got) != maxResponseBytes {
		t.Fatalf("doGET() body length = %d, want %d", len(got), maxResponseBytes)
	}
}

func TestListProjectsRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(bytes.Repeat([]byte("x"), maxResponseBytes+1)); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())
	_, err := client.ListProjects(context.Background())
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("ListProjects() error = %v, want response limit error", err)
	}
}

// Callers ask for less if a response is too large, which does not help with an error.
func TestOversizedErrorKeepsItsStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(bytes.Repeat([]byte("x"), maxResponseBytes+1))
	}))
	defer server.Close()

	_, err := NewClient(server.URL+"/api/v1", server.Client()).History(context.Background(), "platform", "", 0, 1, true)
	var status *StatusError
	if !errors.As(err, &status) || status.Code != http.StatusForbidden || errors.Is(err, ErrResponseTooLarge) {
		t.Errorf("error = %v, want the status 403", err)
	}
}

func TestFileContentRawFallbackReturnsJSONSourceVerbatim(t *testing.T) {
	const packageJSON = "{\"contents\": \"spoof\", \"name\": \"pkg\"}\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/file/content":
			http.Error(w, "not found", http.StatusNotFound)
		case "/source/raw/platform/package.json":
			w.Header().Set("Content-Type", "application/json")
			if _, err := w.Write([]byte(packageJSON)); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
		default:
			t.Fatalf("path = %q, want file API or raw web URL", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithWebBaseURL(server.URL+"/source"))

	got, err := client.FileContent(context.Background(), "platform", "package.json")
	if err != nil {
		t.Fatalf("FileContent() error = %v, want nil", err)
	}
	if got != packageJSON {
		t.Fatalf("FileContent() = %q, want raw file verbatim", got)
	}
}

func TestFileContentRawFallbackRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/file/content":
			http.Error(w, "not found", http.StatusNotFound)
		case "/source/raw/platform/src/Engine.swift":
			if _, err := w.Write(bytes.Repeat([]byte("x"), maxResponseBytes+1)); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
		default:
			t.Fatalf("path = %q, want API or raw web path", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithWebBaseURL(server.URL+"/source"),
	)
	content, err := client.FileContent(context.Background(), "platform", "src/Engine.swift")
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("FileContent() error = %v, want response limit error", err)
	}
	if content != "" {
		t.Fatalf("FileContent() = %q, want empty content on oversized response", content)
	}
}

func TestNon2xxResponseReturnsErrorWithoutLeakingAuthToken(t *testing.T) {
	const apiToken = "api-token-value"
	const basicToken = "basic-token-value"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithAPIToken(apiToken),
		WithBasicAuthToken(basicToken),
	)

	_, err := client.ListProjects(context.Background())
	if err == nil {
		t.Fatal("ListProjects() error = nil, want error")
	}

	if strings.Contains(err.Error(), apiToken) || strings.Contains(err.Error(), basicToken) {
		t.Fatalf("error %q leaked auth token", err.Error())
	}
}

func TestAPITokenOptionSetsBearerAuthorizationHeader(t *testing.T) {
	server := authHeaderServer(t, "Bearer api-token-value")
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithAPIToken("api-token-value"))

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}
}

func TestBasicAuthTokenOptionSetsBasicAuthorizationHeader(t *testing.T) {
	server := authHeaderServer(t, "Basic basic-token-value")
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("basic-token-value"))

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}
}

func TestBasicAuthTokenOptionAcceptsCompleteAuthorizationHeader(t *testing.T) {
	server := authHeaderServer(t, "Basic basic-token-value")
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken("Basic basic-token-value"))

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}
}

func TestBasicAuthTokenOptionTrimsWhitespace(t *testing.T) {
	server := authHeaderServer(t, "Basic basic-token-value")
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithBasicAuthToken(" basic-token-value\n"))

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}
}

func TestDebugOptionLogsAPICalls(t *testing.T) {
	server := authHeaderServer(t, "")
	defer server.Close()

	logs := []string{}
	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithDebugLogger(func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}),
	)

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}

	joinedLogs := strings.Join(logs, "\n")
	for _, want := range []string{
		"opengrok api request method=GET",
		"/api/v1/projects/indexed",
		"opengrok api response method=GET",
		"status=200 OK",
	} {
		if !strings.Contains(joinedLogs, want) {
			t.Fatalf("debug logs = %q, want to contain %q", joinedLogs, want)
		}
	}
	if strings.Contains(joinedLogs, "Authorization") {
		t.Fatalf("debug logs = %q, want no Authorization header", joinedLogs)
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
}

func assertQueryValue(t *testing.T, values url.Values, key string, want string) {
	t.Helper()

	got := values[key]
	if !slices.Contains(got, want) {
		t.Fatalf("query %q = %#v, want to contain %q", key, got, want)
	}
}

func emptySearchResponse() map[string]any {
	return map[string]any{
		"resultCount":   0,
		"startDocument": 0,
		"endDocument":   0,
		"results":       map[string]any{},
	}
}

func authHeaderServer(t *testing.T, wantAuth string) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/indexed" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/projects/indexed")
		}
		gotAuth := r.Header.Get("Authorization")
		if gotAuth != wantAuth {
			t.Fatalf("Authorization = %q, want %q", gotAuth, wantAuth)
		}

		writeJSON(t, w, []string{})
	}))
}

func TestLastAuthorizationOptionWins(t *testing.T) {
	server := authHeaderServer(t, "Basic basic-token-value")
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithAPIToken("api-token-value"),
		WithBasicAuthToken("basic-token-value"),
	)

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil", err)
	}
}

func TestFlexibleLineNumberAcceptsJSONNumber(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{
			"resultCount":   1,
			"startDocument": 0,
			"endDocument":   0,
			"results": map[string]any{
				"/src/Engine.swift": []map[string]any{
					{
						"line":       "func run() {}",
						"lineNumber": 7,
					},
				},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	result, err := client.Search(context.Background(), SearchRequest{
		Projects: []string{"platform"},
		Query:    "run",
		Mode:     ModeFullText,
	})
	if err != nil {
		t.Fatalf("Search() error = %v, want nil", err)
	}
	if result.Hits[0].LineNumber != 7 {
		t.Fatalf("LineNumber = %d, want %d", result.Hits[0].LineNumber, 7)
	}
	if result.Hits[0].FilePath != "src/Engine.swift" {
		t.Fatalf("FilePath = %q, want %q", result.Hits[0].FilePath, "src/Engine.swift")
	}
	if result.Hits[0].Project != "platform" {
		t.Fatalf("Project = %q, want %q", result.Hits[0].Project, "platform")
	}
}

func TestNewClientDefaultsHTTPClient(t *testing.T) {
	client := NewClient("http://example.com", nil)

	if client == nil {
		t.Fatal("NewClient() = nil, want client")
	}
}

func TestListFilesSendsRequestAndDecodesEntries(t *testing.T) {
	// Captured from a real OpenGrok, see evals/README.md.
	fixtures := map[string]string{
		"platform":     "list_platform_root.json",
		"platform/src": "list_platform_src.json",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want %q", r.Method, http.MethodGet)
		}
		if r.URL.Path != "/api/v1/list" {
			t.Errorf("path = %q, want %q", r.URL.Path, "/api/v1/list")
		}
		listing, err := os.ReadFile("../../evals/testdata/opengrok/" + fixtures[r.URL.Query().Get("path")])
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(listing)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	root, err := client.ListFiles(context.Background(), "platform", "")
	if err != nil {
		t.Fatalf("ListFiles() error = %v, want nil", err)
	}
	if len(root) != 3 {
		t.Fatalf("len(root) = %d, want 3 without .git", len(root))
	}
	if dir := root[1]; dir.Path != "src" || !dir.IsDirectory || dir.Size != nil {
		t.Errorf("directory = %+v", dir)
	}
	size := int64(85)
	readme := FileEntry{Path: "README.md", NumLines: 4, Loc: 2, Date: 1767261600000, Size: &size, Description: root[2].Description}
	if !reflect.DeepEqual(root[2], readme) {
		t.Errorf("file = %+v, want %+v", root[2], readme)
	}

	src, err := client.ListFiles(context.Background(), "platform", "src")
	if err != nil {
		t.Fatalf("ListFiles(src) error = %v, want nil", err)
	}
	if len(src) == 0 || src[0].Path != "src/Engine.java" {
		t.Errorf("ListFiles(src) = %+v, want src/Engine.java first", src)
	}

	if _, err := client.ListFiles(context.Background(), "platform", "../infra"); !errors.Is(err, ErrInvalidFilePath) {
		t.Errorf("ListFiles(../infra) error = %v, want ErrInvalidFilePath", err)
	}
}

func TestListFilesErrorReturnsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	_, err := client.ListFiles(context.Background(), "platform", "src")
	if err == nil {
		t.Fatal("ListFiles() error = nil, want error")
	}
}

func TestRetryAfterHTTP500Succeeds(t *testing.T) {
	var mu sync.Mutex
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		count := callCount
		callCount++
		mu.Unlock()
		if count == 0 {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		writeJSON(t, w, []string{"platform"})
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond}),
	)

	projects, err := client.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects() error = %v, want nil after retry", err)
	}
	if len(projects) != 1 || projects[0] != "platform" {
		t.Fatalf("ListProjects() = %#v, want [platform]", projects)
	}
	if callCount != 2 {
		t.Fatalf("callCount = %d, want 2 (one failure + one retry)", callCount)
	}
}

func TestRetryAfterHTTP429Succeeds(t *testing.T) {
	var mu sync.Mutex
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		count := callCount
		callCount++
		mu.Unlock()
		if count == 0 {
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		writeJSON(t, w, []string{"platform"})
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond}),
	)

	projects, err := client.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects() error = %v, want nil after retry", err)
	}
	if len(projects) != 1 || projects[0] != "platform" {
		t.Fatalf("ListProjects() = %#v, want [platform]", projects)
	}
	if callCount != 2 {
		t.Fatalf("callCount = %d, want 2 (one failure + one retry)", callCount)
	}
}

func TestNoRetryForHTTP401(t *testing.T) {
	var mu sync.Mutex
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		callCount++
		mu.Unlock()
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond}),
	)

	_, err := client.ListProjects(context.Background())
	if err == nil {
		t.Fatal("ListProjects() error = nil, want error for 401")
	}
	if callCount != 1 {
		t.Fatalf("callCount = %d, want 1 (no retry for 4xx except 429)", callCount)
	}
}

func TestContextCancellationStopsBackoff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 5, BaseDelay: 10 * time.Second}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := client.ListProjects(ctx)
	if err == nil {
		t.Fatal("ListProjects() error = nil, want context error")
	}
	if !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("error = %v, want context canceled", err)
	}
}

func TestRetryDebugLoggingDoesNotLeakAuthToken(t *testing.T) {
	const apiToken = "secret-api-token-12345"

	var mu sync.Mutex
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		count := callCount
		callCount++
		mu.Unlock()
		// Return 500 on first call to trigger retry logging
		if count == 0 {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		writeJSON(t, w, []string{"platform"})
	}))
	defer server.Close()

	logs := []string{}
	client := NewClient(
		server.URL+"/api/v1",
		server.Client(),
		WithAPIToken(apiToken),
		WithRetryPolicy(RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond}),
		WithDebugLogger(func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}),
	)

	if _, err := client.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects() error = %v, want nil after retry", err)
	}

	joinedLogs := strings.Join(logs, "\n")
	if strings.Contains(joinedLogs, apiToken) {
		t.Fatalf("debug logs leaked API token:\n%s", joinedLogs)
	}
	if !strings.Contains(joinedLogs, "retry") {
		t.Fatalf("debug logs = %q, want retry log entries", joinedLogs)
	}
}

func TestListFilesEmptyPathListsProjectRoot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/list" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/list")
		}
		// path should be just "platform" without trailing slash
		got := r.URL.Query().Get("path")
		if got != "platform" {
			t.Fatalf("query path = %q, want %q", got, "platform")
		}

		writeJSON(t, w, []FileEntry{})
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	entries, err := client.ListFiles(context.Background(), "platform", "")
	if err != nil {
		t.Fatalf("ListFiles() error = %v, want nil", err)
	}
	if len(entries) != 0 {
		t.Fatalf("len(entries) = %d, want 0", len(entries))
	}
}

func TestListFilesTruncatesAtMaxEntries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %q, want %q", r.Method, http.MethodGet)
		}
		if r.URL.Path != "/api/v1/list" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/list")
		}

		entries := make([]FileEntry, 5005)
		for i := range entries {
			entries[i] = FileEntry{
				Path:     fmt.Sprintf("file_%d.go", i),
				NumLines: i,
			}
		}
		writeJSON(t, w, entries)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	entries, err := client.ListFiles(context.Background(), "testproject", "")
	if err != nil {
		t.Fatalf("ListFiles() error = %v, want nil", err)
	}

	if len(entries) != 5000 {
		t.Fatalf("len(entries) = %d, want 5000", len(entries))
	}
}

func TestListFilesWithMetadataReportsTruncation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entries := make([]FileEntry, maxFileListEntries+1)
		for i := range entries {
			entries[i] = FileEntry{Path: fmt.Sprintf("file_%d.go", i)}
		}
		writeJSON(t, w, entries)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())
	entries, truncated, err := client.ListFilesWithMetadata(context.Background(), "testproject", "")
	if err != nil {
		t.Fatalf("ListFilesWithMetadata() error = %v, want nil", err)
	}
	if len(entries) != maxFileListEntries {
		t.Fatalf("len(entries) = %d, want %d", len(entries), maxFileListEntries)
	}
	if !truncated {
		t.Fatal("truncated = false, want true")
	}
}

func TestListFilesTruncationDoesNotPanicWithoutDebugLogging(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("ListFiles panicked with debugLogf=nil: %v", r)
		}
	}()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/list" {
			t.Fatalf("path = %q, want %q", r.URL.Path, "/api/v1/list")
		}

		entries := make([]FileEntry, 5005)
		for i := range entries {
			entries[i] = FileEntry{
				Path:     fmt.Sprintf("file_%d.go", i),
				NumLines: i,
			}
		}
		writeJSON(t, w, entries)
	}))
	defer server.Close()

	// No WithDebug(true) — debugLogf is nil
	client := NewClient(server.URL+"/api/v1", server.Client())

	entries, err := client.ListFiles(context.Background(), "testproject", "")
	if err != nil {
		t.Fatalf("ListFiles() error = %v, want nil", err)
	}

	if len(entries) != 5000 {
		t.Fatalf("len(entries) = %d, want 5000", len(entries))
	}
}

func TestDoGETNon2xxReturnsStatusError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusUnauthorized)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())
	_, err := client.ListProjects(context.Background())
	if err == nil {
		t.Fatal("ListProjects() error = nil, want error")
	}

	var statusErr *StatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("error type = %T, want *StatusError", err)
	}
	if statusErr.Code != http.StatusUnauthorized {
		t.Fatalf("StatusError.Code = %d, want %d", statusErr.Code, http.StatusUnauthorized)
	}
}

func TestCleanSnippet(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "removes match markers",
			in:   "type <b>Config</b> struct {",
			want: "type Config struct {",
		},
		{
			name: "generics",
			in:   "Map&lt;String, List&lt;<b>Foo</b>&gt;&gt; m = a &amp;&amp; b;",
			want: "Map<String, List<Foo>> m = a && b;",
		},
		{
			name: "shell redirect",
			in:   "_git_out=$(git init -q 2&gt;&amp;1) || { echo &quot;<b>Error</b>&quot;",
			want: `_git_out=$(git init -q 2>&1) || { echo "Error"`,
		},
		{
			name: "keeps a literal tag in the source",
			in:   "&lt;b&gt;<b>Config</b>&lt;/b&gt;",
			want: "<b>Config</b>",
		},
		{
			name: "decodes once, so an entity in the source survives",
			in:   "&amp;lt; &amp;amp;",
			want: "&lt; &amp;",
		},
		{
			name: "quotes and non-ASCII in definition hits",
			in:   "c = &apos;x&apos; + &#39;y&#39; // &#269;",
			want: "c = 'x' + 'y' // č",
		},
		{
			name: "marker inside an entity",
			in:   "if a &<b>lt</b>; b &amp;&amp; <b>lt</b>",
			want: "if a < b && lt",
		},
		{
			name: "joins the lines of a multi-line definition",
			in:   "func f(<br/>a int)",
			want: "func f( a int)",
		},
		{
			name: "only strips a leading marker",
			in:   "foo <html> bar",
			want: "foo <html> bar",
		},
		{name: "empty", in: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _, _ := cleanSnippet(tt.in); got == nil || *got != tt.want {
				t.Errorf("cleanSnippet(%q) = %v, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// OpenGrok sends the names of a field and its struct, not the source line.
func TestCleanSnippetDropsTextThatIsNotSource(t *testing.T) {
	if got, _, _ := cleanSnippet("<html>Transportconfig.<b>Config</b>"); got != nil {
		t.Errorf("cleanSnippet() = %q, want nil", *got)
	}
}

// Regression: the results object was decoded straight into a map and ranged
// over, so Go's randomized map iteration reordered hits on every call. Once the
// caller truncated to page_size, identical queries returned different results —
// and no resume-from-offset scheme could work on top of it.
func TestSearchResponsePreservesOpenGrokOrder(t *testing.T) {
	// Keys deliberately NOT in sorted order: relevance order must win.
	body := []byte(`{
	  "resultCount": 3,
	  "startDocument": 0,
	  "endDocument": 2,
	  "results": {
	    "/proj/zeta.go":  [{"line":"a","lineNumber":"1"},{"line":"b","lineNumber":"2"}],
	    "/proj/alpha.go": [{"line":"c","lineNumber":"3"}],
	    "/proj/mid.go":   [{"line":"d","lineNumber":"4"}]
	  }
	}`)

	wantPaths := []string{"zeta.go", "zeta.go", "alpha.go", "mid.go"}

	// Repeat: a single pass could match by luck under map randomization.
	for i := range 50 {
		var response searchResponse
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		result := response.toResult([]string{"proj"}, "proj")

		got := make([]string, 0, len(result.Hits))
		for _, hit := range result.Hits {
			got = append(got, hit.FilePath)
		}
		if !slices.Equal(got, wantPaths) {
			t.Fatalf("iteration %d: hit order = %v, want %v (OpenGrok emission order)", i, got, wantPaths)
		}
	}
}

// A response assembled without going through UnmarshalJSON (as tests do) still
// has to be deterministic, just not relevance-ordered.
func TestSearchResponseFallsBackToSortedOrder(t *testing.T) {
	response := searchResponse{
		ResultCount: 2,
		Results: map[string][]searchHit{
			"/proj/zeta.go":  {{Line: "a", LineNumber: 1}},
			"/proj/alpha.go": {{Line: "b", LineNumber: 2}},
		},
	}

	for range 50 {
		result := response.toResult([]string{"proj"}, "proj")
		if result.Hits[0].FilePath != "alpha.go" {
			t.Fatalf("first hit = %q, want alpha.go (sorted fallback)", result.Hits[0].FilePath)
		}
	}
}

func TestFileContentRejectsParentSegmentsWithoutRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected request to %q: a path with .. segments must be rejected locally", r.URL.String())
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client(), WithWebBaseURL(server.URL+"/source"))

	for _, filePath := range []string{"../other/secret.txt", "src/../../other/secret.txt", "src/.."} {
		_, err := client.FileContent(context.Background(), "platform", filePath)
		if !errors.Is(err, ErrInvalidFilePath) {
			t.Fatalf("FileContent(%q) error = %v, want ErrInvalidFilePath", filePath, err)
		}
	}
}

func TestFileContentAllowsDotDotInsideNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client := NewClient(server.URL+"/api/v1", server.Client())

	got, err := client.FileContent(context.Background(), "platform", "src/..hidden/a..b.txt")
	if err != nil || got != "ok" {
		t.Fatalf("FileContent() = %q, %v, want ok for names that merely contain dots", got, err)
	}
}

func TestFileContentRawFallbackEscapesPath(t *testing.T) {
	for _, filePath := range []string{"docs/what?.md", "src/C#/a.cs", "a/100%done.txt", "dir with space/x.txt"} {
		t.Run(filePath, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/file/content":
					http.Error(w, "not found", http.StatusNotFound)
				case r.URL.Path == "/source/raw/platform/"+filePath && r.URL.RawQuery == "":
					_, _ = w.Write([]byte("raw " + filePath))
				default:
					t.Errorf("request path = %q query = %q, want /source/raw/platform/%s", r.URL.Path, r.URL.RawQuery, filePath)
					http.Error(w, "unexpected", http.StatusBadRequest)
				}
			}))
			defer server.Close()

			client := NewClient(server.URL+"/api/v1", server.Client(), WithWebBaseURL(server.URL+"/source"))

			got, err := client.FileContent(context.Background(), "platform", filePath)
			if err != nil {
				t.Fatalf("FileContent() error = %v, want raw fallback content", err)
			}
			if got != "raw "+filePath {
				t.Fatalf("FileContent() = %q, want %q", got, "raw "+filePath)
			}
		})
	}
}

func TestFileDefinitions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file/defs" || r.URL.Query().Get("path") != "platform/src/a b.go" {
			t.Errorf("request = %s", r.URL)
		}
		fmt.Fprint(w, `[{"symbol":"text","type":"argument","line":17,"lineStart":11},
			{"symbol":"Parse","type":"func","signature":"(text string)","text":"func Parse(text string) {","line":17,"lineStart":5,"namespace":null},
			{"symbol":"query","type":"package","signature":null,"line":3,"lineStart":8}]`)
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client())

	got, err := client.FileDefinitions(context.Background(), "platform", "src/a b.go")
	want := []Definition{{"query", "package", "", "", 3, 8}, {"Parse", "func", "(text string)", "func Parse(text string) {", 17, 5}, {"text", "argument", "", "", 17, 11}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("FileDefinitions() = %+v, %v, want %+v", got, err, want)
	}
	if _, err := client.FileDefinitions(context.Background(), "platform", "../secret"); !errors.Is(err, ErrInvalidFilePath) {
		t.Errorf("error = %v, want ErrInvalidFilePath", err)
	}
}

func TestAnnotation(t *testing.T) {
	status, body := 200, `[{"revision":"a","author":"Ada","description":"changeset: a","version":"1/1"}]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/annotation" || r.URL.Query().Get("path") != "platform/src/a.go" {
			t.Errorf("request = %s", r.URL)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client())

	got, err := client.Annotation(context.Background(), "platform", "src/a.go")
	if err != nil || !slices.Equal(got, []AnnotatedLine{{"a", "Ada", "changeset: a"}}) {
		t.Errorf("Annotation() = %+v, %v", got, err)
	}
	status, body = http.StatusNoContent, ""
	if got, err := client.Annotation(context.Background(), "platform", "src/a.go"); err != nil || len(got) != 0 {
		t.Errorf("Annotation() = %+v, %v, want nothing for 204", got, err)
	}
	if _, err := client.Annotation(context.Background(), "platform", "../a"); !errors.Is(err, ErrInvalidFilePath) {
		t.Errorf("error = %v, want ErrInvalidFilePath", err)
	}
}

func TestHistory(t *testing.T) {
	status, body := 200, `{"entries":[{"revision":"a","date":1000,"author":"Ada","tags":null,"message":"m","files":["/platform/src/a.go"]}],"start":5,"count":2,"total":6}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Path + "?" + r.URL.RawQuery; got != "/history?max=2&path=platform%2Fsrc%2Fa.go&start=5&withFiles=true" {
			t.Errorf("request = %s", got)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client())

	got, err := client.History(context.Background(), "platform", "src/a.go", 5, 2, true)
	if err != nil || got.Total != 6 || !reflect.DeepEqual(got.Entries, []HistoryEntry{{"a", 1000, "Ada", "m", []string{"/platform/src/a.go"}}}) {
		t.Errorf("History() = %+v, %v", got, err)
	}
	status, body = http.StatusNoContent, ""
	if got, err := client.History(context.Background(), "platform", "src/a.go", 5, 2, true); err != nil || got.Total != 0 {
		t.Errorf("History() = %+v, %v, want nothing for 204", got, err)
	}
	if _, err := client.History(context.Background(), "platform", "../a", 5, 2, true); !errors.Is(err, ErrInvalidFilePath) {
		t.Errorf("error = %v, want ErrInvalidFilePath", err)
	}
}

func TestIndexTime(t *testing.T) {
	body := `"2026-12-30T17:11:19.193+00:00"`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/system/indextime" {
			t.Errorf("request = %s", r.URL)
		}
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	client := NewClient(server.URL, server.Client())

	got, err := client.IndexTime(context.Background())
	if want := time.Date(2026, 12, 30, 17, 11, 19, 193e6, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("IndexTime() = %v, %v, want %v", got, err, want)
	}
	body = "<html>"
	if _, err := client.IndexTime(context.Background()); err == nil {
		t.Error("IndexTime() error = nil for a page that is not JSON")
	}
}
