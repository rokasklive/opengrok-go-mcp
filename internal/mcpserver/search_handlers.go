// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func (s *Service) SearchCode(ctx context.Context, input SearchCodeInput) (SearchOutput, error) {
	mode := input.Mode
	if mode == "" {
		mode = defaultSearchMode
	}

	tokenized := input.Tokenized != nil && *input.Tokenized
	normalized, autoQuoted, loose := normalizeCodeQuery(input.Query, mode, tokenized)

	responseMode, err := s.resolveResponseMode(input.ResponseMode)
	if err != nil {
		return emptySearchOutput(mode, normalized), err
	}

	output, err := s.search(ctx, searchRequest{
		project:          input.Project,
		projects:         input.Projects,
		query:            normalized,
		userQuery:        strings.TrimSpace(input.Query),
		autoQuoted:       autoQuoted,
		loose:            loose,
		mode:             mode,
		pathPrefix:       input.PathPrefix,
		pathExclude:      input.PathExclude,
		fileType:         input.FileType,
		pageSize:         input.PageSize,
		cursor:           cursorValue(input.Cursor),
		includeLinks:     input.IncludeLinks,
		includeSnippets:  input.IncludeSnippets,
		maxHitsPerFile:   input.MaxHitsPerFile,
		sort:             input.Sort,
		expandContext:    s.shouldExpandContext(input.ExpandContext),
		expandContextSet: input.ExpandContext != nil,
		allowAllProjects: input.AllowAllProjects != nil && *input.AllowAllProjects,
		responseMode:     responseMode,
		contextBudget:    input.ContextBudget,
	})
	return compactOutput(output), err
}

func (s *Service) SearchSymbolDefinitions(ctx context.Context, input SymbolSearchInput) (SearchOutput, error) {
	output, err := s.searchDefinitions(ctx, input)
	return compactOutput(output), err
}

// searchDefinitions returns every field, also with response_mode=compact.
func (s *Service) searchDefinitions(ctx context.Context, input SymbolSearchInput) (SearchOutput, error) {
	responseMode, err := s.resolveResponseMode(input.ResponseMode)
	if err != nil {
		return emptySearchOutput(string(opengrok.ModeDefinition), input.Symbol), err
	}

	return s.search(ctx, searchRequest{
		project:          input.Project,
		projects:         input.Projects,
		query:            input.Symbol,
		pathPrefix:       input.PathPrefix,
		pathExclude:      input.PathExclude,
		mode:             string(opengrok.ModeDefinition),
		pageSize:         input.PageSize,
		cursor:           cursorValue(input.Cursor),
		includeLinks:     input.IncludeLinks,
		includeSnippets:  input.IncludeSnippets,
		maxHitsPerFile:   input.MaxHitsPerFile,
		sort:             input.Sort,
		symbol:           input.Symbol,
		expandContext:    s.shouldExpandContext(input.ExpandContext),
		expandContextSet: input.ExpandContext != nil,
		allowAllProjects: input.AllowAllProjects != nil && *input.AllowAllProjects,
		responseMode:     responseMode,
		contextBudget:    input.ContextBudget,
	})
}

func (s *Service) SearchSymbolReferences(ctx context.Context, input SymbolSearchInput) (SearchOutput, error) {
	output, err := s.searchReferences(ctx, input)
	return compactOutput(output), err
}

// searchReferences returns every field, also with response_mode=compact.
func (s *Service) searchReferences(ctx context.Context, input SymbolSearchInput) (SearchOutput, error) {
	responseMode, err := s.resolveResponseMode(input.ResponseMode)
	if err != nil {
		return emptySearchOutput(string(opengrok.ModeReference), input.Symbol), err
	}

	return s.search(ctx, searchRequest{
		project:          input.Project,
		projects:         input.Projects,
		query:            input.Symbol,
		pathPrefix:       input.PathPrefix,
		pathExclude:      input.PathExclude,
		mode:             string(opengrok.ModeReference),
		pageSize:         input.PageSize,
		cursor:           cursorValue(input.Cursor),
		includeLinks:     input.IncludeLinks,
		includeSnippets:  input.IncludeSnippets,
		maxHitsPerFile:   input.MaxHitsPerFile,
		sort:             input.Sort,
		symbol:           input.Symbol,
		expandContext:    s.shouldExpandContext(input.ExpandContext),
		expandContextSet: input.ExpandContext != nil,
		allowAllProjects: input.AllowAllProjects != nil && *input.AllowAllProjects,
		responseMode:     responseMode,
		contextBudget:    input.ContextBudget,
	})
}

func (s *Service) validateSymbolReferenceCursor(input SymbolSearchInput) error {
	if _, err := s.resolveResponseMode(input.ResponseMode); err != nil {
		return err
	}

	value := cursorValue(input.Cursor)
	if value == "" {
		return nil
	}

	projects, err := s.resolveSearchProjects(
		input.Project,
		input.Projects,
		input.AllowAllProjects != nil && *input.AllowAllProjects,
	)
	if err != nil {
		return err
	}

	pathFilter, _, err := symbolPathFilter(input.PathPrefix, input.PathExclude, false)
	if err != nil {
		return err
	}

	state, err := cursor.Decode(s.cursorScope, value)
	if err != nil {
		return invalidCursorError()
	}

	expected := cursor.State{
		Project:    firstProject(projects),
		Projects:   projects,
		Query:      input.Symbol,
		Mode:       string(opengrok.ModeReference),
		PathPrefix: pathFilter,
	}
	if err := state.Validate(expected); err != nil {
		return invalidCursorError()
	}

	return nil
}

func (s *Service) SearchCrossProjectReferences(ctx context.Context, input CrossProjectReferencesInput) (CrossProjectReferencesOutput, error) {
	symbolSearchInput := SymbolSearchInput{
		Projects:         input.Projects,
		Symbol:           input.Symbol,
		PathPrefix:       input.PathPrefix,
		PathExclude:      input.PathExclude,
		PageSize:         input.PageSize,
		Cursor:           input.Cursor,
		IncludeLinks:     input.IncludeLinks,
		ExpandContext:    input.ExpandContext,
		MaxHitsPerFile:   input.MaxHitsPerFile,
		Sort:             input.Sort,
		AllowAllProjects: input.AllowAllProjects,
		ResponseMode:     input.ResponseMode,
		ContextBudget:    input.ContextBudget,
	}
	searchOutput, err := s.searchReferences(ctx, symbolSearchInput)
	if err != nil {
		return CrossProjectReferencesOutput{}, err
	}

	groups := make([]ProjectReferenceGroup, 0)
	groupMap := make(map[string]int)
	for _, result := range searchOutput.Results {
		idx, ok := groupMap[result.Project]
		if !ok {
			idx = len(groups)
			groupMap[result.Project] = idx
			groups = append(groups, ProjectReferenceGroup{
				Project: result.Project,
				Results: []Result{},
			})
		}
		groups[idx].Results = append(groups[idx].Results, result)
		groups[idx].Total++
	}

	if searchOutput.compact {
		for _, group := range groups {
			compactResults(group.Project, group.Results)
		}
		searchOutput.Warning = nil
	}

	return CrossProjectReferencesOutput{
		Symbol:           input.Symbol,
		Projects:         groups,
		TotalHits:        searchOutput.TotalHits,
		TotalHitsUnit:    totalHitsFiles,
		TotalResults:     searchOutput.TotalResults,
		RemainingInFiles: searchOutput.RemainingInFiles,
		ResultsOnPage:    len(searchOutput.Results),
		PageSize:         searchOutput.PageSize,
		NextCursor:       searchOutput.NextCursor,
		WarningFields:    searchOutput.WarningFields,
		Diagnostics:      searchOutput.Diagnostics,
	}, nil
}

func (s *Service) SearchImplementations(ctx context.Context, input ImplementationSearchInput) (SearchOutput, error) {
	symbolInput := SymbolSearchInput{
		Project:          input.Project,
		Projects:         input.Projects,
		Symbol:           input.Symbol,
		PathPrefix:       input.PathPrefix,
		PathExclude:      input.PathExclude,
		PageSize:         input.PageSize,
		Cursor:           input.Cursor,
		IncludeLinks:     input.IncludeLinks,
		ExpandContext:    input.ExpandContext,
		MaxHitsPerFile:   input.MaxHitsPerFile,
		Sort:             input.Sort,
		AllowAllProjects: input.AllowAllProjects,
		ResponseMode:     input.ResponseMode,
		ContextBudget:    input.ContextBudget,
	}
	output, err := s.searchReferences(ctx, symbolInput)
	if err != nil {
		return output, err
	}
	warnings := newWarningSet()
	warnings.add(warnBestEffortImpl, "OpenGrok does not provide language-semantic implementation mapping; results are candidate references from symbol usage.")
	warnings.merge(output.WarningFields)
	output.WarningFields = warnings.fields()
	// Results are best-effort candidate references, not exhaustive.
	output.BestEffort = &[]bool{true}[0]
	return compactOutput(output), nil
}
