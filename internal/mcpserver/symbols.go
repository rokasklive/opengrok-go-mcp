// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// Naming the symbols on a page needs one request per file, so it reads a
// limited number of them for a limited time.
const (
	maxSymbolFiles    = 100
	symbolNameTimeout = 5 * time.Second
)

var (
	plainSymbol    = regexp.MustCompile(`^[\p{L}_$][\p{L}\p{N}_$]*$`)
	wildcardSymbol = regexp.MustCompile(`^[\p{L}\p{N}_$*?]+$`)
)

type namedSymbol struct {
	hit             opengrok.Hit
	line            int // index of the hit
	name            string
	kind            string
	argumentOfOther bool // an argument on a line that also defines something else
}

func (s *Service) ListSymbols(ctx context.Context, input ListSymbolsInput) (ListSymbolsOutput, error) {
	projects, err := s.resolveSearchProjects(input.Project, input.Projects, false)
	if err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, err
	}
	project := firstProject(projects)

	pageSize := s.pageSize(input.PageSize)
	offset, lineOffset := 0, 0
	hasCursor := input.Cursor != nil && *input.Cursor != ""

	query := input.Symbol
	if query == "" {
		query = "*"
	}

	if hasCursor {
		state, err := cursor.Decode(*input.Cursor)
		if err != nil {
			return ListSymbolsOutput{Symbols: []SymbolItem{}}, invalidCursorError()
		}
		expected := cursor.State{
			Project:    project,
			Projects:   projects,
			Query:      query,
			Mode:       string(opengrok.ModeDefinition),
			PathPrefix: input.PathPrefix,
			FileType:   input.FileType,
		}
		if err := state.Validate(expected); err != nil {
			return ListSymbolsOutput{Symbols: []SymbolItem{}}, invalidCursorError()
		}
		offset = state.Offset
		lineOffset = state.LineOffset
		pageSize = s.pageSize(state.PageSize)
	}

	result, err := s.backend.Search(ctx, opengrok.SearchRequest{
		Projects:   projects,
		Query:      query,
		Mode:       opengrok.ModeDefinition,
		PathPrefix: input.PathPrefix,
		FileType:   input.FileType,
		Limit:      pageSize,
		Offset:     offset,
	})
	if err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, fmt.Errorf("list symbols: %w", err)
	}

	if lineOffset > len(result.Hits) {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, invalidCursorError() // the index changed
	}

	named, unnamed := s.nameSymbols(ctx, query, project, result.Hits[lineOffset:])
	if err := ctx.Err(); err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, fmt.Errorf("list symbols: %w", err)
	}

	includeSnippets := input.IncludeSnippets == nil || *input.IncludeSnippets
	includeLinks := s.includeLinks(input.IncludeLinks)

	// The parameters of a function are definitions on its line too.
	named = slices.DeleteFunc(named, func(symbol namedSymbol) bool {
		if input.Kind != "" {
			return !sameKind(symbol.kind, input.Kind)
		}
		return symbol.argumentOfOther
	})
	// The next page starts at a line, because the number of symbols on a line
	// depends on whether its file could be read. A line is not split, so one that
	// defines more symbols than page_size gets a page of its own.
	onPage := len(named)
	if onPage > pageSize {
		onPage = pageSize
		for onPage > 0 && named[onPage-1].line == named[pageSize].line {
			onPage--
		}
		if onPage == 0 {
			for onPage < len(named) && named[onPage].line == named[0].line {
				onPage++
			}
		}
	}
	remaining := named[onPage:]

	symbols := make([]SymbolItem, 0, onPage)
	for _, symbol := range named[:onPage] {
		h := symbol.hit
		fileLinks := s.links.File(h.Project, h.FilePath, h.LineNumber)

		item := SymbolItem{
			Name:        symbol.name,
			Project:     h.Project,
			FilePath:    h.FilePath,
			Kind:        symbol.kind,
			LineNumber:  h.LineNumber,
			ResourceURI: fileLinks.ResourceURI,
		}
		if includeSnippets {
			item.Snippet = h.Snippet
		}
		if includeLinks {
			item.DisplayURL = fileLinks.DisplayURL
		}
		symbols = append(symbols, item)
	}

	nextState := cursor.State{
		Project:    project,
		Projects:   projects,
		Query:      query,
		Mode:       string(opengrok.ModeDefinition),
		Offset:     offset + pageSize,
		PageSize:   pageSize,
		PathPrefix: input.PathPrefix,
		FileType:   input.FileType,
	}
	if len(remaining) > 0 {
		nextState.Offset, nextState.LineOffset = offset, lineOffset+remaining[0].line
	}
	nextCursor, err := s.nextCursor(nextState, result.TotalHits, len(remaining) == 0)
	if err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, fmt.Errorf("list symbols cursor: %w", err)
	}

	warnings := newWarningSet()
	if !hasCursor {
		s.warnPageSizeCapped(warnings, input.PageSize)
	}
	if len(remaining) > 0 {
		warnings.add(warnPageSizeTruncated, fmt.Sprintf(
			"The files on this page define %d more symbols than page_size (%d) allows. "+
				"They are NOT lost — pass next_cursor to continue through them before the list moves on to further files.",
			len(remaining), pageSize,
		)+s.raiseHint("page_size", pageSize))
	}
	if result.TotalHits > listSymbolsWarnThreshold {
		warnings.add(warnLargeSymbolList, fmt.Sprintf(
			"Query matched definitions in %d files. At page_size %d, full enumeration would require at least %d more calls. Provide path_prefix or kind to narrow.",
			result.TotalHits, pageSize, (result.TotalHits-1)/pageSize,
		))
	}
	if input.Kind != "" && nextCursor != nil {
		warnings.add(warnKindFilterPageLocal, fmt.Sprintf(
			"total_hits (%d) counts files with definitions, before the %q kind filter; OpenGrok cannot filter by ctags kind server-side, so the global count of %q definitions across pages is unknown. This page contains %d matching %q definitions. Follow next_cursor to see them all, or narrow with path_prefix.",
			result.TotalHits, input.Kind, input.Kind, len(symbols), input.Kind,
		))
	}

	if unnamed > 0 {
		warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
			"The definitions of some files could not be read, so %d matching lines have no symbol name. Their kind is a guess: a function with parameters may be listed as argument, and a kind filter may miss it. Use a smaller page_size or a narrower path_prefix, or read the file.",
			unnamed,
		))
	}

	warnings.add(warnFieldsAsText, fieldsAsTextWarning(query, false, string(opengrok.ModeDefinition), false))
	if result.TotalHits == 0 {
		s.warnNoMatches(ctx, warnings, string(opengrok.ModeDefinition), query, input.PathPrefix, "", input.FileType)
	}

	out := ListSymbolsOutput{
		Symbols:       symbols,
		Pagination:    newPagination(offset, pageSize, result.TotalHits, len(symbols), nextCursor),
		WarningFields: warnings.fields(),
	}
	out.TotalHitsUnit = totalHitsFiles
	// See search: a file with many symbols can fill several pages.
	out.TotalPagesIsMinimum = out.HasMore || hasCursor
	if input.Kind != "" {
		out.KindFilterActive = true
		out.KindMatchesOnPage = len(symbols)
		out.TotalHitsScope = "pre_kind_filter"
	}
	return out, nil
}

// definitionsByLine returns the definitions of each file by line, or nil for a
// file whose definitions could not be read in time.
func (s *Service) definitionsByLine(ctx context.Context, files []fileKey) []map[int][]opengrok.Definition {
	ctx, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), symbolNameTimeout)
	defer cancel()
	definitions := make([]map[int][]opengrok.Definition, len(files))
	s.fetchEach(min(len(files), maxSymbolFiles), func(i int) {
		if ctx.Err() != nil {
			return
		}
		found, err := s.backend.FileDefinitions(ctx, files[i].project, files[i].filePath)
		if err != nil {
			return
		}
		definitions[i] = map[int][]opengrok.Definition{}
		for _, d := range found {
			definitions[i][d.Line] = append(definitions[i][d.Line], d)
		}
	})
	return definitions
}

// nameSymbols returns the symbols that query matches on the lines of hits, and
// the number of hits whose definitions are unknown. A search result has no
// symbol name and only one kind per line, which for a function with parameters
// is that of a parameter. The definitions of the file have both.
func (s *Service) nameSymbols(ctx context.Context, query string, project string, hits []opengrok.Hit) (symbols []namedSymbol, unnamed int) {
	hits = slices.Clone(hits)
	var files []fileKey
	index := map[fileKey]int{}
	for i := range hits {
		if hits[i].Project == "" {
			hits[i].Project = project
		}
		// The project is a guess, and its file may be a different one.
		if hits[i].AttributionUncertain {
			continue
		}
		key := fileKey{project: hits[i].Project, filePath: hits[i].FilePath}
		if _, ok := index[key]; !ok {
			index[key] = len(files)
			files = append(files, key)
		}
	}

	// A search for one name returns the kind of that symbol.
	if plainSymbol.MatchString(query) {
		for i, h := range hits {
			symbols = append(symbols, namedSymbol{hit: h, line: i, name: query, kind: h.Tag})
		}
		return symbols, 0
	}

	definitions := s.definitionsByLine(ctx, files)

	for i, h := range hits {
		var onLine []opengrok.Definition
		if !h.AttributionUncertain {
			onLine = definitions[index[fileKey{project: h.Project, filePath: h.FilePath}]][h.LineNumber]
		}
		if len(onLine) == 0 {
			unnamed++
			symbols = append(symbols, namedSymbol{hit: h, line: i, kind: h.Tag})
			continue
		}
		matching := onLine
		if wildcardSymbol.MatchString(query) {
			matching = slices.DeleteFunc(slices.Clone(onLine), func(d opengrok.Definition) bool {
				ok, _ := path.Match(query, d.Symbol)
				return !ok
			})
			if len(matching) == 0 {
				matching = onLine
			}
		}
		hasOther := slices.ContainsFunc(matching, func(d opengrok.Definition) bool { return d.Type != "argument" })
		for _, d := range matching {
			symbols = append(symbols, namedSymbol{
				hit: h, line: i, name: d.Symbol, kind: d.Type,
				argumentOfOther: hasOther && d.Type == "argument",
			})
		}
	}
	return symbols, unnamed
}

// sameKind compares ctags kinds. OpenGrok adds the scope to some, as in
// "method in Engine", and languages differ in how they spell function.
func sameKind(kind, want string) bool {
	normalize := func(kind string) string {
		kind, _, _ = strings.Cut(kind, " in ")
		if kind == "function" {
			return "func"
		}
		return kind
	}
	return kind == want || normalize(kind) == normalize(want)
}
