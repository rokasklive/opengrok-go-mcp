// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"strings"
)

func (s *Service) SearchAndRead(ctx context.Context, input SearchAndReadInput) (SearchAndReadOutput, error) {
	mode := input.Mode
	if mode == "" {
		mode = defaultSearchMode
	}

	tokenized := input.Tokenized != nil && *input.Tokenized
	normalized, autoQuoted, loose := normalizeCodeQuery(input.Query, mode, tokenized)
	finalQuery, pathPrefix := applyPathExclude(normalized, input.PathPrefix, input.PathExclude, mode)

	responseMode, err := s.resolveResponseMode(input.ResponseMode)
	if err != nil {
		return SearchAndReadOutput{}, err
	}

	// A page often holds several lines of the same file; fetch each file once.
	fetched := make(map[fileKey]fileFetchResult)
	searchOutput, err := s.search(ctx, searchRequest{
		project:         input.Project,
		projects:        input.Projects,
		query:           finalQuery,
		userQuery:       strings.TrimSpace(input.Query),
		autoQuoted:      autoQuoted,
		loose:           loose,
		mode:            mode,
		pathPrefix:      pathPrefix,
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
	failedReads := 0
	cappedWindows := 0
	for _, result := range results {
		if result.AttributionUncertain || result.LineNumber <= 0 {
			readResults = append(readResults, compoundSearchHit(result, ResultContext{}))
			continue
		}
		key := fileKey{project: result.Project, filePath: result.FilePath}
		read, ok := fetched[key]
		if !ok {
			read.content, read.err = s.backend.FileContent(ctx, result.Project, result.FilePath)
			fetched[key] = read
		}
		if read.err != nil {
			failedReads++
			continue
		}
		window, capped, stale := s.searchHitWindow(&result, read.content, before, after)
		if stale {
			warnings.addStaleSearchHit()
		}
		if capped {
			cappedWindows++
		}
		readResults = append(readResults, compoundSearchHit(result, window))
	}

	if failedReads > 0 {
		warnings.add(warnFileReadFailed, fmt.Sprintf("Failed to read %d result files; results may be incomplete.", failedReads))
	}
	if cappedWindows > 0 {
		warnings.add(warnContextWindowCapped, fmt.Sprintf(
			"%d context windows were capped at %d lines; lines_before/lines_after beyond that are not returned. "+
				"Read the file around a specific line_number to see more of it.",
			cappedWindows, maxContextWindowLines,
		))
	}
	warnings.merge(searchOutput.WarningFields)

	return SearchAndReadOutput{
		Project:       searchOutput.Project,
		Mode:          searchOutput.Mode,
		Query:         searchOutput.Query,
		TotalHits:     searchOutput.TotalHits,
		ResultsOnPage: len(readResults),
		Results:       readResults,
		PageSize:      searchOutput.PageSize,
		NextCursor:    searchOutput.NextCursor,
		WarningFields: warnings.fields(),
		Diagnostics:   searchOutput.Diagnostics,
	}, nil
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
		ResourceURI:          result.ResourceURI,
	}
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
	defOutput, err := s.SearchSymbolDefinitions(ctx, SymbolSearchInput{
		Project:          input.Project,
		Projects:         input.Projects,
		Symbol:           input.Symbol,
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

	var definition *SearchAndReadResult
	staleDefinition := false
	if len(defOutput.Results) > 0 {
		defResult := defOutput.Results[0]
		if defResult.AttributionUncertain || defResult.LineNumber <= 0 {
			def := compoundSearchHit(defResult, ResultContext{})
			definition = &def
		} else {
			content, err := s.backend.FileContent(ctx, defResult.Project, defResult.FilePath)
			if err == nil {
				window, _, stale := s.searchHitWindow(&defResult, content, budget.ContextBefore, budget.ContextAfter)
				staleDefinition = stale
				def := compoundSearchHit(defResult, window)
				definition = &def
			}
		}
	}

	refOutput, err := s.SearchSymbolReferences(ctx, referenceInput)
	if err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	warnings := newWarningSet()
	if definition == nil {
		warnings.add(warnNoDefinitionFound, fmt.Sprintf("No definition found for symbol %q.", input.Symbol))
	}
	warnings.merge(refOutput.WarningFields)
	if staleDefinition {
		warnings.addStaleSearchHit()
	}
	if definition != nil && definition.AttributionUncertain {
		warnings.addUncertainAttribution()
	}

	return FindSymbolAndReferencesOutput{
		Symbol:        input.Symbol,
		Definition:    definition,
		References:    refOutput.Results,
		TotalHits:     refOutput.TotalHits,
		ResultsOnPage: len(refOutput.Results),
		TotalRefs:     refOutput.TotalHits,
		PageSize:      refOutput.PageSize,
		NextCursor:    refOutput.NextCursor,
		WarningFields: warnings.fields(),
		Diagnostics:   refOutput.Diagnostics,
	}, nil
}
