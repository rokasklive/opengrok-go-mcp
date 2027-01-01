// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/links"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	codeInvalidCursor        = "INVALID_CURSOR"
	codeProjectRequired      = "PROJECT_REQUIRED"
	codeUnknownProject       = "UNKNOWN_PROJECT"
	codeUnknownOperation     = "UNKNOWN_OPERATION"
	codeInvalidResponseMode  = "INVALID_RESPONSE_MODE"
	codeInvalidContextBudget = "INVALID_CONTEXT_BUDGET"
	codeInvalidLineRange     = "INVALID_LINE_RANGE"

	defaultSearchMode = string(opengrok.ModeFullText)
	defaultBefore     = 30
	defaultAfter      = 60

	filePageSize             = 500
	projectsPageSize         = 50
	searchWarnThreshold      = 500
	listSymbolsWarnThreshold = 100
)

type Backend interface {
	ListProjects(ctx context.Context) ([]string, error)
	ListFiles(ctx context.Context, project string, path string) ([]opengrok.FileEntry, error)
	Search(ctx context.Context, req opengrok.SearchRequest) (opengrok.SearchResult, error)
	FileContent(ctx context.Context, project string, filePath string) (string, error)
	FileDefinitions(ctx context.Context, project string, filePath string) ([]opengrok.Definition, error)
	IndexTime(ctx context.Context) (time.Time, error)
	History(ctx context.Context, project string, filePath string, start int, limit int, withFiles bool) (opengrok.History, error)
	Annotation(ctx context.Context, project string, filePath string) ([]opengrok.AnnotatedLine, error)
}

type fileListMetadataBackend interface {
	ListFilesWithMetadata(ctx context.Context, project string, path string) ([]opengrok.FileEntry, bool, error)
}

func listFilesWithMetadata(
	ctx context.Context,
	backend Backend,
	project string,
	path string,
) ([]opengrok.FileEntry, bool, error) {
	if backend, ok := backend.(fileListMetadataBackend); ok {
		return backend.ListFilesWithMetadata(ctx, project, path)
	}

	entries, err := backend.ListFiles(ctx, project, path)
	return entries, false, err
}

type Service struct {
	cfg        config.Config
	backend    Backend
	links      links.Builder
	memoryBank *MemoryBank
	// cursorScope ties cursors to a saved server.
	cursorScope string
	// wildcardsRejected is set once OpenGrok turns out to reject a leading
	// wildcard, so that later searches do not have to try it first.
	wildcardsRejected atomic.Bool
	// fileRead is set once a file was read from this server, so that a later
	// missing-file error no longer blames the web address.
	fileRead atomic.Bool

	indexUpdated checkedTime

	newestCommitMu sync.Mutex
	newestCommits  map[string]*checkedTime // by project
	historySlots   chan struct{}           // limits the lookups for newestCommits that run at once
}

// checkedTime is the last answer to a lookup, or "" if there is none, and when the last
// lookup was made.
type checkedTime struct {
	mu         sync.Mutex // held during a lookup that callers wait for
	value      string
	noHistory  bool // OpenGrok answered that the project has none
	checked    time.Time
	refreshing bool
}

// readFile reads a file, and remembers that this server answered a read. A
// missing file later then does not send the agent to check the web address,
// which the read itself showed to be right.
func (s *Service) readFile(ctx context.Context, project, filePath string) (string, error) {
	content, err := s.backend.FileContent(ctx, project, filePath)
	if err == nil {
		s.fileRead.Store(true)
	}

	return content, err
}

type Error struct {
	Code       string
	Message    string
	Suggestion string
	Details    map[string]any
}

func (e *Error) Error() string {
	return e.Message
}

func IsCode(err error, code string) bool {
	var serviceErr *Error
	if errors.As(err, &serviceErr) {
		return serviceErr.Code == code
	}

	return false
}

func NewService(cfg config.Config, backend Backend) *Service {
	defaults := config.Default()
	cfg.MaxLineLength = cmp.Or(cfg.MaxLineLength, defaults.MaxLineLength)
	cfg.MaxReplyBytes = cmp.Or(cfg.MaxReplyBytes, defaults.MaxReplyBytes)
	s := &Service{
		cfg:         cfg,
		backend:     backend,
		links:       links.NewBuilder(cfg.OpenGrokWebBaseURL, cfg.EnableRawLinks).WithResourceRoot(cfg.Saved.ResourceRoot),
		memoryBank:  NewMemoryBank(),
		cursorScope: cfg.CursorScope(),
	}
	s.historySlots = make(chan struct{}, s.contextFetchConcurrency())
	return s
}
