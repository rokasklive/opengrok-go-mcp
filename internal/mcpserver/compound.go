// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

func (s *Service) SearchAndRead(ctx context.Context, input SearchAndReadInput) (SearchAndReadOutput, error) {
	mode := input.Mode
	if mode == "" {
		mode = defaultSearchMode
	}

	tokenized := input.Tokenized != nil && *input.Tokenized
	normalized, autoQuoted, loose := normalizeCodeQuery(input.Query, mode, tokenized)

	responseMode, err := s.resolveResponseMode(input.ResponseMode)
	if err != nil {
		return SearchAndReadOutput{}, err
	}

	// A page often holds several lines of the same file; fetch each file once.
	fetched := make(map[fileKey]fileFetchResult)
	searchOutput, err := s.search(ctx, searchRequest{
		project:         input.Project,
		projects:        input.Projects,
		query:           normalized,
		userQuery:       strings.TrimSpace(input.Query),
		autoQuoted:      autoQuoted,
		loose:           loose,
		mode:            mode,
		pathPrefix:      input.PathPrefix,
		pathExclude:     input.PathExclude,
		fileType:        input.FileType,
		pageSize:        input.PageSize,
		cursor:          cursorValue(input.Cursor),
		includeLinks:    input.IncludeLinks,
		includeSnippets: input.IncludeSnippets,
		maxHitsPerFile:  0,
		// max_results caps the page inside search, before next_cursor is
		// minted, so results past the cap stay reachable on the next page.
		maxLines:         input.MaxResults,
		sort:             "",
		expandContext:    false,
		allowAllProjects: input.AllowAllProjects != nil && *input.AllowAllProjects,
		responseMode:     responseMode,
		contextBudget:    input.ContextBudget,
		fetched:          fetched,
	})
	if err != nil {
		return SearchAndReadOutput{}, err
	}

	budget, err := s.resolveBudgetTier(input.ContextBudget)
	if err != nil {
		return SearchAndReadOutput{}, err
	}

	// Same semantics as get_file_context: 0 means the budget default and
	// negative values mean no context lines on that side.
	before := contextWindow(input.LinesBefore, budget.ContextBefore)
	after := contextWindow(input.LinesAfter, budget.ContextAfter)

	results := searchOutput.Results

	readResults := make([]SearchAndReadResult, 0, len(results))
	warnings := newWarningSet()
	var missing []fileKey
	for _, result := range results {
		key := fileKey{project: result.Project, filePath: result.FilePath}
		if _, ok := fetched[key]; !ok && !result.AttributionUncertain && result.LineNumber > 0 && !slices.Contains(missing, key) {
			missing = append(missing, key)
		}
	}
	s.fetchFiles(ctx, missing, fetched)
	// Phrase lookup reports the reads that failed there.
	failedReads := 0
	for _, key := range missing {
		if fetched[key].err != nil {
			failedReads++
		}
	}
	cappedWindows := 0
	for _, result := range results {
		if result.AttributionUncertain || result.LineNumber <= 0 {
			readResults = append(readResults, compoundSearchHit(result, ResultContext{}))
			continue
		}
		read := fetched[fileKey{project: result.Project, filePath: result.FilePath}]
		if read.err != nil {
			readResults = append(readResults, compoundSearchHit(result, ResultContext{}))
			continue
		}
		window, capped, stale := s.searchHitWindow(&result, read.content, before, after, warnings)
		if stale {
			warnings.addStaleSearchHit()
		}
		if capped {
			cappedWindows++
		}
		readResults = append(readResults, compoundSearchHit(result, window))
	}

	s.joinWindows(readResults, fetched, warnings)
	s.limitReadResults(readResults, searchOutput.Project, searchOutput.compact, warnings, searchOutput.Query, searchOutput.NextCursor, searchOutput.Projects)

	if failedReads > 0 {
		unit := "file"
		if failedReads > 1 {
			unit = "files"
		}
		warnings.add(warnFileReadFailed, fmt.Sprintf(
			"Could not read %d result %s. Hits with empty content and zero window bounds come from the index alone. Verify the current source before citing them.",
			failedReads, unit,
		))
	}
	if cappedWindows > 0 {
		warnings.add(warnContextWindowCapped, fmt.Sprintf(
			"%d context windows were capped at %d lines; lines_before/lines_after beyond that are not returned. "+
				"Read the file around a specific line_number to see more of it.",
			cappedWindows, maxContextWindowLines,
		))
	}
	warnings.merge(searchOutput.WarningFields)
	warningFields := warnings.fields()
	if searchOutput.compact {
		compactReadResults(searchOutput.Project, readResults)
		warningFields.Warning = nil
	}

	return SearchAndReadOutput{
		Project:          searchOutput.Project,
		Projects:         searchOutput.Projects,
		Mode:             searchOutput.Mode,
		Query:            searchOutput.Query,
		TotalHits:        searchOutput.TotalHits,
		TotalHitsUnit:    totalHitsFiles,
		TotalResults:     searchOutput.TotalResults,
		RemainingInFiles: searchOutput.RemainingInFiles,
		ResultsOnPage:    len(readResults),
		Results:          readResults,
		PageSize:         searchOutput.PageSize,
		NextCursor:       searchOutput.NextCursor,
		WarningFields:    warningFields,
		Diagnostics:      searchOutput.Diagnostics,
	}, nil
}

// joinWindows returns lines that several results of a file have in common only once.
// Windows that overlap become one, in the first of the results.
func (s *Service) joinWindows(results []SearchAndReadResult, fetched map[fileKey]fileFetchResult, warnings *warningSet) {
	files := map[fileKey][]int{}
	for i, r := range results {
		if r.StartLine > 0 {
			key := fileKey{project: r.Project, filePath: r.FilePath}
			files[key] = append(files[key], i)
		}
	}
	for key, indexes := range files {
		slices.SortFunc(indexes, func(a, b int) int { return cmp.Compare(results[a].StartLine, results[b].StartLine) })
		for len(indexes) > 0 {
			start, end, n := results[indexes[0]].StartLine, results[indexes[0]].EndLine, 1
			for n < len(indexes) && results[indexes[n]].StartLine <= end {
				end = max(end, results[indexes[n]].EndLine)
				n++
			}
			if n > 1 {
				first := slices.Min(indexes[:n])
				matches := map[int]lineMatch{}
				for _, i := range indexes[:n] {
					r := &results[i]
					matches[r.LineNumber] = r.match
					r.StartLine, r.EndLine = start, end
					r.Content, r.SameContentAsLine = "", results[first].LineNumber
				}
				results[first].Content = s.sourceWindow(fileLines(fetched[key].content), start, end, matches, warnings)
				results[first].SameContentAsLine = 0
			}
			indexes = indexes[n:]
		}
	}
}

func compoundSearchHit(result Result, window ResultContext) SearchAndReadResult {
	return SearchAndReadResult{
		ResultID:             result.ResultID,
		Project:              result.Project,
		FilePath:             result.FilePath,
		AttributionUncertain: result.AttributionUncertain,
		AttributionWarning:   result.AttributionWarning,
		AttributionSource:    result.AttributionSource,
		LineNumber:           result.LineNumber,
		Kind:                 result.Kind,
		Symbol:               result.Symbol,
		Snippet:              result.Snippet,
		Content:              window.Content,
		StartLine:            window.StartLine,
		EndLine:              window.EndLine,
		Citation:             result.Citation,
		DisplayURL:           result.DisplayURL,
		RawURL:               result.RawURL,
		ResourceURI:          result.ResourceURI,
		OtherFiles:           result.OtherFiles,
		match:                result.match,
	}
}

const (
	// definitionPageSize is how many definitions find looks at. OpenGrok
	// returns them in one request.
	definitionPageSize = 100
	// maxOtherDefinitions caps other_definitions.
	maxOtherDefinitions = 10
)

// typeKinds are the ctags kinds of types in the languages that OpenGrok knows.
var typeKinds = strings.Fields("class struct interface enum union trait type typedef typealias alias talias record annotation object protocol")

// typeRank orders types before other definitions.
func typeRank(kind string) int {
	kind, _, _ = strings.Cut(kind, " in ")
	if slices.Contains(typeKinds, kind) {
		return 0
	}
	return 1
}

// fewFilesWarning says how to list the files that use a symbol, if the references in a
// few of them fill the page. It is empty otherwise.
func fewFilesWarning(references SearchOutput, pathExclude string) string {
	files := map[fileKey]bool{}
	for _, r := range references.Results {
		files[fileKey{project: r.Project, filePath: r.FilePath}] = true
	}
	const linesPerFile = 5
	if !references.HasMore || len(files) == 0 || len(references.Results) < linesPerFile*len(files) || references.TotalHits <= len(files) {
		return ""
	}
	message := fmt.Sprintf("The references on this page are in only %d of %d files. To list the files that use the symbol, search for its references with max_hits_per_file 1.", len(files), references.TotalHits)
	if strings.TrimSpace(pathExclude) == "" {
		message += " To leave out files such as tests, set path_exclude."
	}
	return message
}

func (s *Service) FindSymbolAndReferences(ctx context.Context, input FindSymbolAndReferencesInput) (FindSymbolAndReferencesOutput, error) {
	budget, err := s.resolveBudgetTier(input.ContextBudget)
	if err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	referenceInput := SymbolSearchInput{
		Project:          input.Project,
		Projects:         input.Projects,
		Symbol:           input.Symbol,
		PathPrefix:       input.PathPrefix,
		PathExclude:      input.PathExclude,
		PageSize:         input.PageSize,
		Cursor:           input.Cursor,
		IncludeLinks:     input.IncludeLinks,
		IncludeSnippets:  input.IncludeSnippets,
		AllowAllProjects: input.AllowAllProjects,
		ResponseMode:     input.ResponseMode,
		ContextBudget:    input.ContextBudget,
	}
	if err := s.validateSymbolReferenceCursor(referenceInput); err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	// Fetch context once, after selecting the definition to return.
	expandDefinition := false
	defOutput, err := s.searchDefinitions(ctx, SymbolSearchInput{
		Project:          input.Project,
		Projects:         input.Projects,
		Symbol:           input.Symbol,
		PathPrefix:       input.PathPrefix,
		PathExclude:      input.PathExclude,
		PageSize:         definitionPageSize,
		IncludeLinks:     input.IncludeLinks,
		IncludeSnippets:  input.IncludeSnippets,
		ExpandContext:    &expandDefinition,
		AllowAllProjects: input.AllowAllProjects,
		ResponseMode:     input.ResponseMode,
		ContextBudget:    input.ContextBudget,
	})
	if err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	warnings := newWarningSet()
	var definition *SearchAndReadResult
	staleDefinition := false
	// The search has checked these. Those that are left could not be read.
	candidates := slices.DeleteFunc(slices.Clone(defOutput.Results), func(r Result) bool { return r.Kind == "argument" })
	if unchecked := len(defOutput.Results) - len(candidates); unchecked > 0 {
		warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
			uncheckedLines+" They are left out, but one may define %q. A definition search returns them.",
			unchecked, input.Symbol))
	}
	// A name is more often looked up for the type than for a method with the same name.
	slices.SortStableFunc(candidates, func(a, b Result) int { return cmp.Compare(typeRank(a.Kind), typeRank(b.Kind)) })
	if len(candidates) > 0 {
		defResult := candidates[0]
		var window ResultContext
		if !defResult.AttributionUncertain && defResult.LineNumber > 0 {
			content, err := s.readFile(ctx, defResult.Project, defResult.FilePath)
			if err != nil {
				warnings.add(warnFileReadFailed, "Could not read the definition file. The indexed definition is included without a source window. Verify the current source before citing the line.")
			} else {
				window, _, staleDefinition = s.searchHitWindow(&defResult, content, budget.ContextBefore, budget.ContextAfter, warnings)
			}
		}
		def := compoundSearchHit(defResult, window)
		definition = &def
	}

	refOutput, err := s.searchReferences(ctx, referenceInput)
	if err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	if definition == nil {
		message := fmt.Sprintf("No definition found for symbol %q.", input.Symbol)
		if defOutput.NextCursor != nil {
			message = fmt.Sprintf("No verified definition of %q on the first page of matches. A definition search can page through the rest.", input.Symbol)
		}
		if strings.TrimSpace(input.PathPrefix+input.PathExclude) != "" {
			message += " path_prefix and path_exclude limit the definition too, so it may be outside them."
		}
		warnings.add(warnNoDefinitionFound, message)
	}
	var others []DefinitionLocation
	if len(candidates) > 1 {
		for _, r := range candidates[1:min(len(candidates), maxOtherDefinitions+1)] {
			others = append(others, DefinitionLocation{
				Project:              r.Project,
				FilePath:             r.FilePath,
				LineNumber:           r.LineNumber,
				Kind:                 r.Kind,
				Snippet:              r.Snippet,
				AttributionUncertain: r.AttributionUncertain,
			})
		}
	}
	switch {
	case len(candidates) > 0 && defOutput.NextCursor != nil:
		warnings.add(warnAmbiguousSymbol, fmt.Sprintf(
			"%q has at least %d definitions, and definition is only one of them, a type if there is one. OpenGrok has more matches than find looks at. Check that it is the one you mean: other_definitions holds %d more, and a definition search pages through all of them.",
			input.Symbol, len(candidates), len(others)))
	case len(candidates) > 1:
		warnings.add(warnAmbiguousSymbol, fmt.Sprintf(
			"%q has %d definitions, and definition is only one of them, a type if there is one. Check in other_definitions, which holds %d more, that it is the one you mean. A definition search returns all of them.",
			input.Symbol, len(candidates), len(others)))
	}
	if input.Cursor == nil || *input.Cursor == "" {
		warnings.add(warnFewFiles, fewFilesWarning(refOutput, input.PathExclude))
	}
	warnings.merge(refOutput.WarningFields)
	s.limitFound(definition, others, refOutput.Results, refOutput.Project, refOutput.compact, warnings, input.Symbol, refOutput.NextCursor, refOutput.Projects)
	// Of the warnings about the definitions, those count that are about the ones returned.
	returned := candidates[:min(len(candidates), maxOtherDefinitions+1)]
	if slices.ContainsFunc(returned, func(r Result) bool { return r.cut }) {
		s.warnLinesShortened(warnings)
	}
	if slices.ContainsFunc(returned, func(r Result) bool { return r.Snippet == nil }) {
		for _, w := range defOutput.Warnings {
			if w.Code == warnReplyLimited {
				warnings.addOnce(w.Code, w.Message)
			}
		}
	}
	if staleDefinition {
		warnings.addStaleSearchHit()
	}
	if definition != nil && definition.AttributionUncertain {
		warnings.addUncertainAttribution()
	}

	warningFields := warnings.fields()
	if refOutput.compact {
		compactResults(refOutput.Project, refOutput.Results)
		if definition != nil {
			compacted := []SearchAndReadResult{*definition}
			compactReadResults(refOutput.Project, compacted)
			definition = &compacted[0]
		}
		warningFields.Warning = nil
	}

	return FindSymbolAndReferencesOutput{
		Project:    refOutput.Project,
		Projects:   refOutput.Projects,
		Symbol:     input.Symbol,
		Definition: definition,

		DefinitionCount:  len(candidates),
		OtherDefinitions: others,

		References:       refOutput.Results,
		TotalHits:        refOutput.TotalHits,
		TotalHitsUnit:    totalHitsFiles,
		TotalResults:     refOutput.TotalResults,
		RemainingInFiles: refOutput.RemainingInFiles,
		ResultsOnPage:    len(refOutput.Results),
		TotalRefs:        refOutput.TotalHits,
		TotalRefsUnit:    totalHitsFiles,
		PageSize:         refOutput.PageSize,
		NextCursor:       refOutput.NextCursor,
		WarningFields:    warningFields,
		Diagnostics:      refOutput.Diagnostics,
	}, nil
}
