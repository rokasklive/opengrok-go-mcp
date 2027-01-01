// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	outlinePageSize    = 100
	outlinePageSizeMax = 500
)

type FileOutlineInput struct {
	Project  string  `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	FilePath string  `json:"file_path" jsonschema:"REQUIRED. Project-relative path, such as the file_path of a search result"`
	Kind     string  `json:"kind,omitempty" jsonschema:"optional ctags kind filter, e.g. class, func, method; differs by language: a Go method is a func; func and function match each other"`
	PageSize int     `json:"page_size,omitempty" jsonschema:"maximum definitions per page; default 100, maximum 500"`
	Cursor   *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
}

type OutlineItem struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Signature  string `json:"signature,omitempty"`
	Receiver   string `json:"receiver,omitempty"` // the type of a Go method, such as *Service
	LineNumber int    `json:"line_number"`
}

type FileOutlineOutput struct {
	Project     string        `json:"project"`
	FilePath    string        `json:"file_path"`
	Definitions []OutlineItem `json:"definitions"`
	Pagination
	Truncated   bool     `json:"truncated"`
	Citation    Citation `json:"citation"`
	ResourceURI string   `json:"resource_uri"`
	WarningFields
}

// GetFileOutline lists the definitions of one file.
func (s *Service) GetFileOutline(ctx context.Context, input FileOutlineInput) (FileOutlineOutput, error) {
	projects, err := s.resolveProjects(input.Project, nil, false)
	if err != nil {
		return FileOutlineOutput{}, err
	}
	project := projects[0]
	filePath, err := requiredFilePath(input.FilePath)
	if err != nil {
		return FileOutlineOutput{}, err
	}
	cursorKey := "outline:" + input.Kind + ":" + filePath
	offset, pageSize, err := s.pageOf(input.Cursor, project, cursorKey, input.PageSize, outlinePageSize, outlinePageSizeMax)
	if err != nil {
		return FileOutlineOutput{}, err
	}

	all, err := s.backend.FileDefinitions(ctx, project, filePath)
	if err != nil {
		return FileOutlineOutput{}, s.fileError(ctx, project, filePath, err)
	}
	definitions := slices.DeleteFunc(slices.Clone(all), func(d opengrok.Definition) bool {
		if input.Kind == "" {
			return d.Type == "argument"
		}
		return !sameKind(d.Type, input.Kind)
	})

	total := len(definitions)
	start := min(offset, total)
	page := definitions[start:min(start+pageSize, total)]
	items := make([]OutlineItem, 0, len(page))
	for _, d := range page {
		item := OutlineItem{Name: d.Symbol, Kind: d.Type, LineNumber: d.Line, Signature: signatureOf(d)}
		if match := goReceiver.FindStringSubmatch(d.Text); match != nil {
			item.Receiver = match[1]
		}
		items = append(items, item)
	}
	nextCursor, err := s.nextPage(project, cursorKey, start+len(page), pageSize, total)
	if err != nil {
		return FileOutlineOutput{}, err
	}

	warnings := newWarningSet()
	if nextCursor != nil {
		warnings.add(warnOutlineTruncated, fmt.Sprintf(
			"This page has %d of %d definitions. Pass next_cursor for more, or set kind to narrow.", len(page), total))
	}
	if total == 0 {
		message := "OpenGrok has no definitions for this path. ctags may not support the language of the file, or the path is a directory, which has no outline." + s.pathAdvice()
		if len(all) > 0 {
			kinds := map[string]bool{}
			for _, d := range all {
				kind, _, _ := strings.Cut(d.Type, " in ")
				kinds[kind] = true
			}
			message = fmt.Sprintf("Nothing to list, but the file has definitions of kind %s. Set kind to one of them.",
				strings.Join(slices.Sorted(maps.Keys(kinds)), ", "))
		}
		warnings.add(warnNoDefinitionFound, message)
	}
	fileLinks := s.links.File(project, filePath, 0)
	return FileOutlineOutput{
		Project:       project,
		FilePath:      filePath,
		Definitions:   items,
		Pagination:    newPagination(start, pageSize, total, len(items), nextCursor),
		Truncated:     nextCursor != nil,
		Citation:      s.sourceCitation(path.Base(filePath), fileLinks.DisplayURL, 0),
		ResourceURI:   fileLinks.ResourceURI,
		WarningFields: s.warningFields(warnings),
	}, nil
}

// goReceiver finds the type in "func (s *Service) Run() error {".
var goReceiver = regexp.MustCompile(`^func \((?:[\p{L}_][\p{L}\p{N}_]*\s+)?([^()]+)\)\s*[\p{L}_]`)

// quotedLiteral is a string. A single quote can also start a lifetime in Rust.
var quotedLiteral = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")

// signatureOf returns the parameters of a definition. OpenGrok 1.14.14 has the owning
// type in Signature for fields and Go methods, so those of a function are taken from its
// source line. If they go on in the next line, they end with an ellipsis.
func signatureOf(d opengrok.Definition) string {
	if strings.HasPrefix(d.Signature, "(") {
		signature, _ := shorten(d.Signature, maxLocatedSnippetBytes)
		return signature
	}
	kind, _, _ := strings.Cut(d.Type, " in ")
	if !slices.Contains([]string{"func", "function", "method", "constructor"}, kind) {
		return ""
	}
	start := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(d.Symbol) + `\s*\(`).FindStringIndex(d.Text)
	if start == nil {
		return ""
	}
	rest := d.Text[start[1]-1:]
	rest = strings.ToValidUTF8(rest[:min(len(rest), maxLocatedSnippetBytes)], "")
	// Parentheses in a literal, such as an annotation or a default value, do not count.
	code := quotedLiteral.ReplaceAllStringFunc(rest, func(literal string) string { return strings.Repeat(" ", len(literal)) })
	depth := 0
	for i, r := range code {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			return rest[:i+1]
		}
	}
	return strings.TrimSpace(rest) + "…"
}

func requiredFilePath(filePath string) (string, error) {
	filePath = strings.Trim(filePath, "/")
	if filePath == "" {
		return "", &Error{Code: codeInvalidFilePath, Message: "file_path is required.", Suggestion: "Pass a path relative to the project root, as a search returned it."}
	}
	return filePath, nil
}

// pageOf returns the offset and size of the requested page. key ties a cursor
// to the operation and its arguments.
func (s *Service) pageOf(value *string, project, key string, requested, defaultSize, maxSize int) (offset, size int, err error) {
	if value != nil && *value != "" {
		state, err := cursor.DecodeFileList(s.cursorScope, *value)
		if err != nil || state.Project != project || state.Path != key {
			return 0, 0, invalidCursorError()
		}
		return state.Offset, min(state.PageSize, maxSize), nil
	}
	if requested <= 0 {
		requested = defaultSize
	}
	return 0, min(requested, maxSize), nil
}

// nextPage returns the cursor for the page at offset, or nil after the last one.
func (s *Service) nextPage(project, key string, offset, size, total int) (*string, error) {
	if offset >= total {
		return nil, nil
	}
	encoded, err := cursor.EncodeFileList(s.cursorScope, cursor.FileListState{Project: project, Path: key, Offset: offset, PageSize: size})
	if err != nil {
		return nil, fmt.Errorf("next page cursor: %w", err)
	}
	return &encoded, nil
}
