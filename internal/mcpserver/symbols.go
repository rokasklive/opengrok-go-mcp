// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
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

var plainSymbol = regexp.MustCompile(`^[\p{L}_$][\p{L}\p{N}_$]*$`)

type namedSymbol struct {
	hit    opengrok.Hit
	line   int // index of the hit
	name   string
	kind   string
	hidden bool // an argument, listed only on request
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

	pathFilter, excludes, err := symbolPathFilter(input.PathPrefix, input.PathExclude, false)
	if err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, err
	}

	if hasCursor {
		state, err := cursor.Decode(s.cursorScope, *input.Cursor)
		if err != nil {
			return ListSymbolsOutput{Symbols: []SymbolItem{}}, invalidCursorError()
		}
		expected := cursor.State{
			Project:    project,
			Projects:   projects,
			Query:      query,
			Mode:       string(opengrok.ModeDefinition),
			PathPrefix: pathFilter,
			FileType:   input.FileType,
		}
		if err := state.Validate(expected); err != nil {
			return ListSymbolsOutput{Symbols: []SymbolItem{}}, invalidCursorError()
		}
		offset = state.Offset
		lineOffset = state.LineOffset
		pageSize = s.pageSize(state.PageSize)
	}

	request := opengrok.SearchRequest{
		Projects:   projects,
		Query:      query,
		Mode:       opengrok.ModeDefinition,
		PathPrefix: pathFilter,
		FileType:   input.FileType,
		Limit:      pageSize,
		Offset:     offset,
	}
	regexRequest := request
	if regexRequest.PathPrefix, _, err = symbolPathFilter(input.PathPrefix, input.PathExclude, true); err != nil {
		return ListSymbolsOutput{Symbols: []SymbolItem{}}, err
	}
	result, err := s.searchExcluding(ctx, request, regexRequest)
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
	kept := map[int]bool{} // lines
	for _, symbol := range named {
		kept[symbol.line] = kept[symbol.line] || !symbol.hidden
	}
	named = slices.DeleteFunc(named, func(symbol namedSymbol) bool {
		if input.Kind != "" {
			return !sameKind(symbol.kind, input.Kind)
		}
		return symbol.hidden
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
	cutSnippet := false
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
		if includeSnippets && h.Snippet != nil {
			text, cut := shortenSnippet(*h.Snippet, h.MatchStart, s.lineLimit())
			item.Snippet, cutSnippet = &text, cutSnippet || cut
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
		PathPrefix: pathFilter,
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
	if cutSnippet {
		s.warnLinesShortened(warnings)
	}
	s.warnTextOmitted(warnings, s.limitSymbols(symbols, query, nextCursor, projects), "page_size")
	if len(remaining) > 0 {
		warnings.add(warnPageSizeTruncated, fmt.Sprintf(
			"The files on this page define %d more symbols than page_size (%d) allows. "+
				"They are NOT lost — pass next_cursor to continue through them before the list moves on to further files.",
			len(remaining), pageSize,
		)+s.raiseHint("page_size", pageSize))
	}
	if result.TotalHits > listSymbolsWarnThreshold && !hasCursor {
		warnings.add(warnLargeSymbolList, s.largeSymbolListWarning(result.TotalHits, pageSize, input))
	}
	if input.Kind == "" {
		lines := result.Hits[lineOffset:]
		if len(remaining) > 0 {
			lines = lines[:remaining[0].line]
		}
		omitted := make([]bool, len(lines))
		for i := range lines {
			omitted[i] = !kept[i]
		}
		addOmittedWarnings(warnings, query, lines, omitted, false, len(symbols) == 0 && nextCursor != nil)
	}
	if input.Kind != "" && nextCursor != nil {
		warnings.add(warnKindFilterPageLocal, fmt.Sprintf(
			"total_hits (%d) counts files with definitions, before the %q kind filter; OpenGrok cannot filter by ctags kind server-side, so the global count of %q definitions across pages is unknown. This page contains %d matching %q definitions. Follow next_cursor to see them all, or narrow with path_prefix.",
			result.TotalHits, input.Kind, input.Kind, len(symbols), input.Kind,
		))
	}

	switch {
	case unnamed > 0 && plainSymbol.MatchString(query):
		warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
			uncheckedLines+" They may define the symbol, or be only a parameter or a field of it. Check the source before you cite one as a definition.",
			unnamed,
		))
	case unnamed > 0:
		warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
			"The definitions of some files could not be read, so %d matching lines have no symbol name. Their kind is a guess: a function with parameters may be listed as argument, and a kind filter may miss it. Use a smaller page_size or a narrower path_prefix, or read the file.",
			unnamed,
		))
	}

	if len(symbols) > 0 && symbolMatcher(query) == nil {
		warnings.add(warnSymbolNamesMissing, "The query has syntax that this server cannot compare with names, so symbols can include others that are defined on a matching line. Check name.")
	}

	searched := projects
	if len(searched) == 0 {
		searched = s.cfg.Projects
	}
	warnings.add(warnPathExcludeProject, projectMatchWarning(excludes, searched))
	warnings.add(warnFieldsAsText, fieldsAsTextWarning(query, false, string(opengrok.ModeDefinition), false))
	if result.TotalHits == 0 {
		s.warnNoMatches(ctx, warnings, searched, s.usesDefaultProject(input.Project, input.Projects, false), string(opengrok.ModeDefinition), query, input.PathPrefix, input.PathExclude, input.FileType)
	}

	if !hasCursor {
		found := make([]string, len(symbols))
		for i, symbol := range symbols {
			found[i] = symbol.Project
		}
		s.warnOldCopy(ctx, warnings, found)
	}

	out := ListSymbolsOutput{
		Symbols:       symbols,
		Pagination:    newPagination(offset, pageSize, result.TotalHits, len(symbols), nextCursor),
		WarningFields: s.warningFields(warnings),
	}
	out.TotalHitsUnit = totalHitsFiles
	if !out.HasMore && !hasCursor {
		out.TotalResults = warnings.totalResults(len(symbols))
	}
	out.RemainingInFiles = len(remaining)
	// See search: a file with many symbols can fill several pages.
	out.TotalPagesIsMinimum = out.HasMore || hasCursor
	if len(remaining) > 0 || lineOffset > 0 {
		out.splitPage()
	}
	if input.Kind != "" {
		out.KindFilterActive = true
		out.KindMatchesOnPage = &onPage
		out.TotalHitsScope = "pre_kind_filter"
	}
	return out, nil
}

// largeSymbolListWarning says how many calls the whole list takes, and what makes
// it fewer. A kind filter does not, because it is applied to each page.
func (s *Service) largeSymbolListWarning(files, pageSize int, input ListSymbolsInput) string {
	calls := func(size int) int { return (files + size - 1) / size }
	message := fmt.Sprintf("Definitions matched in %d files. The whole list takes at least %d calls at page_size %d.", files, calls(pageSize), pageSize)
	if largest := s.cfg.PageSizeMax; calls(pageSize) > 1 && largest > pageSize {
		message += fmt.Sprintf(" With page_size %d it can take as few as %d.", largest, calls(largest))
	}
	if strings.TrimSpace(input.FileType) == "" {
		message += " If you need one language, file_type such as golang leaves out other files."
	}
	if strings.TrimSpace(input.PathPrefix) == "" {
		return message + " To list only a part, set path_prefix."
	}
	return message + " To list a smaller part, use a narrower path_prefix."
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
	for i := range hits {
		if hits[i].Project == "" {
			hits[i].Project = project
		}
	}

	// A search for one name returns the kind of that symbol, except for argument.
	if plainSymbol.MatchString(query) {
		checked, omitted, unchecked := s.checkArguments(ctx, query, project, hits, false)
		for i, h := range checked {
			symbols = append(symbols, namedSymbol{hit: h, line: i, name: query, kind: h.Tag, hidden: omitted[i]})
		}
		return symbols, countTrue(unchecked)
	}

	definitions := s.definitionsOnLines(ctx, project, hits, func(opengrok.Hit) bool { return true })
	matches := symbolMatcher(query)

	for i, h := range hits {
		onLine := definitions[i]
		if len(onLine) == 0 {
			unnamed++
			symbols = append(symbols, namedSymbol{hit: h, line: i, kind: h.Tag})
			continue
		}
		matching := onLine
		found := false
		if matches != nil {
			named := slices.DeleteFunc(slices.Clone(onLine), func(d opengrok.Definition) bool { return !matches(d.Symbol) })
			if found = len(named) > 0; found {
				matching = named
			}
		}
		if h.Snippet == nil {
			restoreSnippet(&h, onLine, matches)
		}
		hasOther := slices.ContainsFunc(onLine, func(d opengrok.Definition) bool { return d.Type != "argument" })
		for _, d := range matching {
			symbols = append(symbols, namedSymbol{
				hit: h, line: i, name: d.Symbol, kind: d.Type,
				hidden: d.Type == "argument" && (hasOther || found && query != "*"),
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
