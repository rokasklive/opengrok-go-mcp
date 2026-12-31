// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

type fakeBackend struct {
	projects    []string
	projectsErr error

	searchRequests []opengrok.SearchRequest
	searchResult   opengrok.SearchResult
	searchErr      error

	fileContent   string
	fileContents  map[string]string // key: "project:filePath"
	fileErr       error
	fileErrors    map[string]error // key: "project:filePath"
	panicFileRead bool
	fileBlock     bool // wait for the deadline
	fileProject   string
	filePath      string
	fileCallCount int
	mu            sync.Mutex

	definitions   map[string][]opengrok.Definition // key: "project:filePath"; a file without an entry fails
	defsCallCount atomic.Int64
	defsBlock     bool // wait for the deadline

	annotation      []opengrok.AnnotatedLine
	annotationErr   error
	indexTime       time.Time
	indexTimeErr    error
	indexTimeCalls  int
	history         []opengrok.HistoryEntry
	annotationBlock bool // wait for the deadline

	fileEntries       []opengrok.FileEntry
	fileListProject   string
	fileListPath      string
	fileListErr       error
	fileListTruncated bool
}

func (b *fakeBackend) ListProjects(context.Context) ([]string, error) {
	if b.projectsErr != nil {
		return nil, b.projectsErr
	}
	return b.projects, nil
}

func (b *fakeBackend) Search(_ context.Context, req opengrok.SearchRequest) (opengrok.SearchResult, error) {
	b.searchRequests = append(b.searchRequests, req)
	if b.searchErr != nil {
		return opengrok.SearchResult{Hits: []opengrok.Hit{}}, b.searchErr
	}
	return b.searchResult, nil
}

func (b *fakeBackend) FileContent(ctx context.Context, project string, filePath string) (string, error) {
	if b.panicFileRead {
		panic("file decoder panic")
	}
	if b.fileBlock {
		<-ctx.Done()
		return "", ctx.Err()
	}
	b.mu.Lock()
	b.fileProject = project
	b.filePath = filePath
	b.fileCallCount++
	b.mu.Unlock()
	key := project + ":" + filePath
	if b.fileErrors != nil {
		if err, ok := b.fileErrors[key]; ok {
			return "", err
		}
	}
	if b.fileErr != nil {
		return "", b.fileErr
	}
	if b.fileContents != nil {
		if content, ok := b.fileContents[key]; ok {
			return content, nil
		}
	}
	return b.fileContent, nil
}

func (b *fakeBackend) Annotation(ctx context.Context, _ string, _ string) ([]opengrok.AnnotatedLine, error) {
	if b.annotationBlock {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return b.annotation, b.annotationErr
}

func (b *fakeBackend) History(_ context.Context, _ string, _ string, start int, limit int, withFiles bool) (opengrok.History, error) {
	entries := slices.Clone(b.history[start:min(start+limit, len(b.history))])
	for i := range entries {
		if !withFiles {
			entries[i].Files = nil
		}
	}
	return opengrok.History{Entries: entries, Total: len(b.history)}, nil
}

func (b *fakeBackend) IndexTime(context.Context) (time.Time, error) {
	b.indexTimeCalls++
	return b.indexTime, b.indexTimeErr
}

func (b *fakeBackend) FileDefinitions(ctx context.Context, project string, filePath string) ([]opengrok.Definition, error) {
	b.defsCallCount.Add(1)
	if b.defsBlock {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	definitions, ok := b.definitions[project+":"+filePath]
	if !ok {
		return nil, &opengrok.StatusError{Code: 404, Path: "/file/defs"}
	}
	return definitions, nil
}

func (b *fakeBackend) ListFiles(_ context.Context, project string, path string) ([]opengrok.FileEntry, error) {
	b.fileListProject = project
	b.fileListPath = path
	if b.fileListErr != nil {
		return nil, b.fileListErr
	}
	return b.fileEntries, nil
}

func (b *fakeBackend) ListFilesWithMetadata(ctx context.Context, project string, path string) ([]opengrok.FileEntry, bool, error) {
	entries, err := b.ListFiles(ctx, project, path)
	return entries, b.fileListTruncated, err
}

func connectMCPServer(t *testing.T, server *mcp.Server) (*mcp.ClientSession, func()) {
	t.Helper()

	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server.Connect returned error: %v", err)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		serverSession.Close()
		t.Fatalf("client.Connect returned error: %v", err)
	}

	return clientSession, func() {
		clientSession.Close()
		serverSession.Close()
	}
}

func testConfig() config.Config {
	cfg := config.Default()
	cfg.OpenGrokWebBaseURL = "https://grok.example.com/source"
	cfg.DefaultProject = "platform"
	return cfg
}

func strPtr(s string) *string { return &s }

func boolPtr(b bool) *bool { return &b }

func hasWarning(fields WarningFields, code string) bool {
	for _, w := range fields.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}
