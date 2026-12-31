// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"slices"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/cache"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

var _ Backend = (*CachingBackend)(nil)

// CachingBackend wraps a Backend with an in-memory TTL cache. A new login clears
// it, so an answer to a request from before that is not stored.
type CachingBackend struct {
	backend Backend
	cache   *cache.Cache
	maxSize int
}

// NewCachingBackend creates a caching wrapper around the given backend.
func NewCachingBackend(backend Backend, cache *cache.Cache, maxSize int) *CachingBackend {
	return &CachingBackend{backend: backend, cache: cache, maxSize: maxSize}
}

func (c *CachingBackend) checkEviction() {
	c.cache.TrimToSize(c.maxSize)
}

// ListProjects returns the list of projects, caching the result.
func (c *CachingBackend) ListProjects(ctx context.Context) ([]string, error) {
	const key = "projects:list"
	if val, ok := c.cache.Get(key); ok {
		if projects, ok := val.([]string); ok {
			return cloneStrings(projects), nil
		}
	}

	cleared := c.cache.Cleared()
	projects, err := c.backend.ListProjects(ctx)
	if err != nil {
		return nil, err
	}

	c.cache.SetSince(cleared, key, cloneStrings(projects))
	c.checkEviction()
	return cloneStrings(projects), nil
}

// ListFiles returns files for a project path, caching the result.
func (c *CachingBackend) ListFiles(ctx context.Context, project string, path string) ([]opengrok.FileEntry, error) {
	entries, _, err := c.ListFilesWithMetadata(ctx, project, path)
	return entries, err
}

type cachedFileList struct {
	entries   []opengrok.FileEntry
	truncated bool
}

// ListFilesWithMetadata preserves the truncation signal for callers that
// understand it while still satisfying the legacy Backend method.
func (c *CachingBackend) ListFilesWithMetadata(
	ctx context.Context,
	project string,
	path string,
) ([]opengrok.FileEntry, bool, error) {
	key := "files:" + project + "\x00" + path
	if val, ok := c.cache.Get(key); ok {
		if result, ok := val.(cachedFileList); ok {
			return cloneFileEntries(result.entries), result.truncated, nil
		}
	}

	cleared := c.cache.Cleared()
	entries, truncated, err := listFilesWithMetadata(ctx, c.backend, project, path)
	if err != nil {
		return nil, false, err
	}

	c.cache.SetSince(cleared, key, cachedFileList{
		entries:   cloneFileEntries(entries),
		truncated: truncated,
	})
	c.checkEviction()
	return cloneFileEntries(entries), truncated, nil
}

// Search is not cached because results are too variable.
func (c *CachingBackend) Search(ctx context.Context, req opengrok.SearchRequest) (opengrok.SearchResult, error) {
	return c.backend.Search(ctx, req)
}

type freshContentKey struct{}

// withFreshContent makes FileContent skip the cached content and replace it.
func withFreshContent(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshContentKey{}, true)
}

// FileContent returns file content, caching the result.
func (c *CachingBackend) FileContent(ctx context.Context, project string, filePath string) (string, error) {
	key := "content:" + project + "\x00" + filePath
	if val, ok := c.cache.Get(key); ok && ctx.Value(freshContentKey{}) == nil {
		if content, ok := val.(string); ok {
			return content, nil
		}
	}

	cleared := c.cache.Cleared()
	content, err := c.backend.FileContent(ctx, project, filePath)
	if err != nil {
		return "", err
	}

	c.cache.SetSince(cleared, key, content)
	c.checkEviction()
	return content, nil
}

// FileDefinitions returns the definitions of a file, caching the result.
func (c *CachingBackend) FileDefinitions(ctx context.Context, project string, filePath string) ([]opengrok.Definition, error) {
	key := "defs:" + project + "\x00" + filePath
	if val, ok := c.cache.Get(key); ok {
		if definitions, ok := val.([]opengrok.Definition); ok {
			return slices.Clone(definitions), nil
		}
	}

	cleared := c.cache.Cleared()
	definitions, err := c.backend.FileDefinitions(ctx, project, filePath)
	if err != nil {
		return nil, err
	}

	c.cache.SetSince(cleared, key, slices.Clone(definitions))
	c.checkEviction()
	return definitions, nil
}

// Annotation is not cached: a large file has an entry with the commit text for
// every line, and few reads ask for it.
func (c *CachingBackend) Annotation(ctx context.Context, project string, filePath string) ([]opengrok.AnnotatedLine, error) {
	return c.backend.Annotation(ctx, project, filePath)
}

// History is not cached, because each page is a small request of its own.
func (c *CachingBackend) History(ctx context.Context, project string, filePath string, start int, limit int, withFiles bool) (opengrok.History, error) {
	return c.backend.History(ctx, project, filePath, start, limit, withFiles)
}

// IndexTime is cached by the service, also when this cache is off.
func (c *CachingBackend) IndexTime(ctx context.Context) (time.Time, error) {
	return c.backend.IndexTime(ctx)
}

func cloneStrings(values []string) []string {
	return append([]string{}, values...)
}

func cloneFileEntries(entries []opengrok.FileEntry) []opengrok.FileEntry {
	cloned := make([]opengrok.FileEntry, len(entries))
	for i, entry := range entries {
		cloned[i] = entry
		if entry.Size != nil {
			size := *entry.Size
			cloned[i].Size = &size
		}
	}
	return cloned
}
