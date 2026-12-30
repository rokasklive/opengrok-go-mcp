// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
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
			// Count the fetch once. Phrase lookup reports its own failed reads.
			if !ok {
				failedReads++
			}
			readResults = append(readResults, compoundSearchHit(result, ResultContext{}))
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

	return SearchAndReadOutput{
		Project:       searchOutput.Project,
		Mode:          searchOutput.Mode,
		Query:         searchOutput.Query,
		TotalHits:     searchOutput.TotalHits,
		TotalHitsUnit: totalHitsFiles,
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

const (
	// definitionPageSize is how many definitions find looks at. OpenGrok
	// returns them in one request.
	definitionPageSize = 100
	// maxOtherDefinitions caps other_definitions.
	maxOtherDefinitions = 10
)

// withoutArguments returns the results that define symbol. OpenGrok gives a line
// one tag, so "argument" can mean a parameter with this name or type, but also a
// method such as "func (e *Error) Error()". The definitions of the file tell.
// unchecked counts the lines left out because those could not be read.
func (s *Service) withoutArguments(ctx context.Context, symbol string, results []Result) (kept []Result, unchecked int) {
	var files []fileKey
	index := map[fileKey]int{}
	for _, r := range results {
		key := fileKey{project: r.Project, filePath: r.FilePath}
		if _, ok := index[key]; !ok && r.Kind == "argument" && !r.AttributionUncertain {
			index[key] = len(files)
			files = append(files, key)
		}
	}
	definitions := s.definitionsByLine(ctx, files)

	for _, r := range results {
		if r.Kind == "argument" {
			var onLine []opengrok.Definition
			known := false
			if i, ok := index[fileKey{project: r.Project, filePath: r.FilePath}]; ok && !r.AttributionUncertain {
				onLine, known = definitions[i][r.LineNumber], definitions[i] != nil
			}
			if !known {
				unchecked++
				continue
			}
			i := slices.IndexFunc(onLine, func(d opengrok.Definition) bool {
				ok, _ := path.Match(symbol, d.Symbol)
				return ok && d.Type != "argument"
			})
			if i < 0 {
				continue
			}
			r.Kind = onLine[i].Type
		}
		kept = append(kept, r)
	}
	return kept, unchecked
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
	candidates, unchecked := s.withoutArguments(ctx, input.Symbol, defOutput.Results)
	if unchecked > 0 {
		warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
			"OpenGrok tags %d matching lines as argument, and the definitions of their files could not be read to check them. They are left out, but one may define %q. A definition search returns them.",
			unchecked, input.Symbol))
	}
	if len(candidates) > 0 {
		defResult := candidates[0]
		var window ResultContext
		if !defResult.AttributionUncertain && defResult.LineNumber > 0 {
			content, err := s.backend.FileContent(ctx, defResult.Project, defResult.FilePath)
			if err != nil {
				warnings.add(warnFileReadFailed, "Could not read the definition file. The indexed definition is included without a source window. Verify the current source before citing the line.")
			} else {
				window, _, staleDefinition = s.searchHitWindow(&defResult, content, budget.ContextBefore, budget.ContextAfter)
			}
		}
		def := compoundSearchHit(defResult, window)
		definition = &def
	}

	refOutput, err := s.SearchSymbolReferences(ctx, referenceInput)
	if err != nil {
		return FindSymbolAndReferencesOutput{}, err
	}

	if definition == nil {
		message := fmt.Sprintf("No definition found for symbol %q.", input.Symbol)
		if defOutput.NextCursor != nil {
			message = fmt.Sprintf("No definition of %q among the first %d matches, which are all parameters. A definition search can page through the rest.", input.Symbol, len(defOutput.Results))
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
			"%q has at least %d definitions, and definition is only the first. OpenGrok has more matches than find looks at. Check that it is the one you mean: other_definitions holds %d more, and a definition search pages through all of them.",
			input.Symbol, len(candidates), len(others)))
	case len(candidates) > 1:
		warnings.add(warnAmbiguousSymbol, fmt.Sprintf(
			"%q has %d definitions, and definition is only the first. Check in other_definitions, which holds %d more, that it is the one you mean. A definition search returns all of them.",
			input.Symbol, len(candidates), len(others)))
	}
	warnings.merge(refOutput.WarningFields)
	if staleDefinition {
		warnings.addStaleSearchHit()
	}
	if definition != nil && definition.AttributionUncertain {
		warnings.addUncertainAttribution()
	}

	return FindSymbolAndReferencesOutput{
		Symbol:     input.Symbol,
		Definition: definition,

		DefinitionCount:  len(candidates),
		OtherDefinitions: others,

		References:    refOutput.Results,
		TotalHits:     refOutput.TotalHits,
		TotalHitsUnit: totalHitsFiles,
		ResultsOnPage: len(refOutput.Results),
		TotalRefs:     refOutput.TotalHits,
		TotalRefsUnit: totalHitsFiles,
		PageSize:      refOutput.PageSize,
		NextCursor:    refOutput.NextCursor,
		WarningFields: warnings.fields(),
		Diagnostics:   refOutput.Diagnostics,
	}, nil
}
