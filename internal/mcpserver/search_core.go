// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

type searchRequest struct {
	project         string
	projects        []string
	query           string
	userQuery       string // trimmed, pre-normalization user query; used for warnings. Empty on the symbol path.
	autoQuoted      bool   // true when normalizeCodeQuery wrapped the query in quotes
	loose           bool   // true when normalizeCodeQuery found Lucene syntax that matches words separately
	mode            string
	pathPrefix      string
	pathExclude     string // search applies it to query or pathPrefix
	fileType        string
	pageSize        int
	cursor          string
	includeLinks    *bool
	includeSnippets *bool
	maxHitsPerFile  int
	// maxLines caps the lines returned per page below pageSize without
	// shrinking the file window, so the surplus stays reachable through the
	// cursor. search_and_read sets it from max_results; 0 means pageSize.
	maxLines      int
	sort          string
	symbol        string
	expandContext bool
	// expandContextSet records that the caller passed expand_context
	// explicitly, as opposed to it being derived from the agent profile.
	expandContextSet bool
	allowAllProjects bool
	responseMode     string
	contextBudget    string
	// fetched is set by callers that read every file on the page anyway. It
	// lifts the file and time limits on locating hits, and receives the files
	// read here.
	fetched map[fileKey]fileFetchResult
}

func (s *Service) search(ctx context.Context, req searchRequest) (SearchOutput, error) {
	query, pathPrefix := req.query, req.pathPrefix
	excludes, err := pathExcludeValues(req.pathExclude)
	if err != nil {
		return emptySearchOutput(req.mode, req.query), err
	}
	req.query, req.pathPrefix = applyPathExclude(query, pathPrefix, excludes, req.mode, false)

	if err := validateResponseMode(req.responseMode); err != nil {
		return emptySearchOutput(req.mode, req.query), err
	}

	sortOrder, backendSort, err := parseSort(req.sort)
	if err != nil {
		return emptySearchOutput(req.mode, req.query), err
	}

	budget, err := s.resolveBudgetTier(req.contextBudget)
	if err != nil {
		return emptySearchOutput(req.mode, req.query), err
	}

	projects, err := s.resolveSearchProjects(req.project, req.projects, req.allowAllProjects)
	if err != nil {
		return emptySearchOutput(req.mode, req.query), err
	}
	project := firstProject(projects)

	pageSize := s.pageSize(req.pageSize)
	maxHitsPerFile := req.maxHitsPerFile
	offset := 0
	lineOffset := 0
	if req.cursor != "" {
		state, err := cursor.Decode(req.cursor)
		if err != nil {
			return emptySearchOutput(req.mode, req.query), invalidCursorError()
		}

		expected := cursor.State{
			Project:    project,
			Projects:   projects,
			Query:      req.query,
			Mode:       req.mode,
			PathPrefix: req.pathPrefix,
			FileType:   req.fileType,
			Sort:       sortOrder,
		}
		if err := state.Validate(expected); err != nil {
			return emptySearchOutput(req.mode, req.query), invalidCursorError()
		}

		offset = state.Offset
		pageSize = s.pageSize(state.PageSize)
		lineOffset = state.LineOffset
		maxHitsPerFile = state.MaxHitsPerFile
	}

	backendRequest := opengrok.SearchRequest{
		Projects:   projects,
		Query:      req.query,
		Mode:       opengrok.Mode(req.mode),
		PathPrefix: req.pathPrefix,
		FileType:   req.fileType,
		Limit:      pageSize,
		Offset:     offset,
	}
	if s.cfg.Capabilities.ServerSideSort {
		backendRequest.Sort = backendSort
	}
	// OpenGrok before 1.4 rejects a leading wildcard by default, but accepts the
	// same exclusion as a regex. That form is not the default because it needs
	// a much longer query in the path field.
	regexRequest := backendRequest
	regexRequest.Query, regexRequest.PathPrefix = applyPathExclude(query, pathPrefix, excludes, req.mode, true)
	hasWildcards := regexRequest.Query != backendRequest.Query || regexRequest.PathPrefix != backendRequest.PathPrefix
	if hasWildcards && s.wildcardsRejected.Load() {
		backendRequest, hasWildcards = regexRequest, false
	}
	result, err := s.backend.Search(ctx, backendRequest)
	if hasWildcards && isQueryParserStatus(err) && s.unsupportedModeError(req.mode) == nil {
		if retried, retryErr := s.backend.Search(ctx, regexRequest); retryErr == nil {
			result, err = retried, nil
			s.wildcardsRejected.Store(true)
		}
	}
	if err != nil {
		if isQueryParserStatus(err) {
			// OpenGrok answers 400 both for a malformed query and for a search
			// mode the instance does not serve at all. When startup probing
			// already found the mode unavailable, the query is not the problem
			// and query-syntax advice actively misleads the caller.
			if modeErr := s.unsupportedModeError(req.mode); modeErr != nil {
				return emptySearchOutput(req.mode, req.query), modeErr
			}
			return emptySearchOutput(req.mode, req.query), newQueryParserError(req.query, queryParseHint(query, req.mode), err)
		}
		return emptySearchOutput(req.mode, req.query), fmt.Errorf("search: %w", err)
	}

	// The file window starting at offset holds every line match in those files.
	// A page returns at most pageSize of them, resuming at lineOffset, so the
	// remainder of a line-dense window is reachable on the next page instead of
	// being skipped when the cursor advances past the window.
	windowHits := result.Hits
	if sortOrder == "path" {
		// Sort the window before it is cut into pages. OpenGrok before 1.14.12
		// picks the right files for it but returns them in no particular order.
		windowHits = sortByPath(windowHits)
	}
	// The per-file cap applies to the whole window before paging. Applied per
	// page instead, a line-dense file resurfaces on every page of its window
	// (one capped line each) and the truncation count includes lines the cap
	// would discard.
	if maxHitsPerFile > 0 {
		windowHits = applyMaxHitsPerFile(windowHits, maxHitsPerFile)
	}
	warnings := newWarningSet()
	if lineOffset > len(windowHits) {
		// The window shrank (reindex, or a changed corpus) — the saved position
		// no longer exists, and silently returning page 1 would look like a loop.
		return emptySearchOutput(req.mode, req.query), invalidCursorError()
	}
	lineCap, lineCapField := pageSize, "page_size"
	if req.maxLines > 0 && req.maxLines < lineCap {
		lineCap, lineCapField = req.maxLines, "max_results"
	}
	hits := windowHits[lineOffset:]
	windowExhausted := true
	if lineCap > 0 && len(hits) > lineCap {
		remaining := len(hits) - lineCap
		hits = hits[:lineCap]
		windowExhausted = false
		warnings.add(warnPageSizeTruncated, fmt.Sprintf(
			"The files on this page hold %d more matching lines than %s (%d) allows. "+
				"They are NOT lost — pass next_cursor to continue through them before the search moves on to further files. "+
				"Raise %s to see more per call.",
			remaining, lineCapField, lineCap, lineCapField,
		))
	}

	// Advance within the window while lines remain; otherwise move to the next
	// file window and restart at its first line.
	nextState := cursor.State{
		Project:        project,
		Projects:       projects,
		Query:          req.query,
		Mode:           req.mode,
		PageSize:       pageSize,
		PathPrefix:     req.pathPrefix,
		FileType:       req.fileType,
		MaxHitsPerFile: maxHitsPerFile,
		Sort:           sortOrder,
	}
	if windowExhausted {
		nextState.Offset = offset + pageSize
		nextState.LineOffset = 0
	} else {
		nextState.Offset = offset
		nextState.LineOffset = lineOffset + len(hits)
	}

	nextCursor, err := s.nextCursor(nextState, result.TotalHits, windowExhausted)
	if err != nil {
		return emptySearchOutput(req.mode, req.query), fmt.Errorf("search cursor: %w", err)
	}

	if req.autoQuoted {
		msg := "Matched the query as an exact phrase, punctuation included — the default, and usually the most precise result for code. Review these hits before changing; set tokenized:true only if you specifically need broader independent-term (bag-of-words) matching."
		if result.TotalHits == 0 {
			msg = "Nothing contains the query as an exact phrase, punctuation included. Try a shorter part of it, such as one identifier, or set tokenized:true to match its words separately. If you meant Lucene syntax, join the parts with AND; the wildcards * and ? only work within one word, as in Trim* or main AND *Service."
		}
		warnings.add(warnAutoQuotedQuery, msg)
	}
	if req.loose {
		advice := "To find literal text, put it in double quotes, as in \"http.Client\" -path:test, and write any quote or backslash inside as \\\" or \\\\."
		if req.mode == string(opengrok.ModeDefinition) || req.mode == string(opengrok.ModeReference) {
			advice = "Symbols are indexed by their own name: search for the last part alone, such as Client instead of http.Client. Quoting the whole name can miss the symbol."
		}
		warnings.add(warnLooseWordSearch, "Sent the query as written. Words that no operator joins, and the parts of a name with punctuation such as http.Client, were matched separately: "+
			"a result line may contain only one of them. -word and NOT word leave out files that contain that word. "+advice)
	}
	searched := projects
	if len(searched) == 0 {
		searched = s.cfg.Projects // every project; empty if they are unknown
	}
	warnings.add(warnPathExcludeProject, projectMatchWarning(excludes, searched))
	warnings.add(warnFieldsAsText, fieldsAsTextWarning(cmp.Or(req.userQuery, query), req.mode, s.cfg.Capabilities.FileHistory))
	// An unrecognized analyzer name is not an error to OpenGrok — it just
	// matches nothing. Without this the caller sees an empty result set and
	// concludes the code does not exist.
	if req.fileType != "" && result.TotalHits == 0 && !knownFileType(req.fileType) {
		warnings.add(warnFileTypeNoMatch, fmt.Sprintf(
			"No hits with file_type %q. file_type is an OpenGrok analyzer name, not a file extension — "+
				"common mistakes are \"go\" (use \"golang\"), \"cs\" (use \"csharp\"), \"py\" (use \"python\"). "+
				"Retry without file_type to confirm the query itself matches.",
			req.fileType,
		))
	}
	if result.TotalHits == 0 {
		phrase := query
		if req.autoQuoted {
			phrase = "" // AUTO_QUOTED_QUERY explains it
		}
		s.warnNoMatches(ctx, warnings, req.mode, phrase, usedFilters(pathPrefix, req.pathExclude, req.fileType))
	}
	if !s.cfg.Capabilities.ServerSideSort {
		const reason = "At startup this OpenGrok server did not change the order of a test search when asked to sort; sorting needs OpenGrok 1.14.5 or later. "
		switch {
		case sortOrder == "date" && result.TotalHits > 1:
			warnings.add(warnSortUnsupported, reason+"Results are in relevance order, not by date.")
		case sortOrder == "path" && result.TotalHits > pageSize:
			warnings.add(warnSortUnsupported, reason+"Results are sorted by path only within each page, and the pages are in relevance order.")
		}
	}
	if result.TotalHits > searchWarnThreshold {
		msg := fmt.Sprintf("Query matched %d files. Consider narrowing with path_prefix, file_type, or a more specific query.", result.TotalHits)
		if req.userQuery != "" && !req.autoQuoted && !req.loose && isMultiWord(req.userQuery) {
			msg += fmt.Sprintf(" For an exact phrase, wrap it in quotes: %q.", req.userQuery)
		}
		warnings.add(warnHighHitCount, msg)
	}

	// response_mode=compact skips expansion by default, but an explicit
	// expand_context=true is a direct request and outranks that default.
	// Without this, expand_context had no effect at all under the economy
	// profile, where compact is the default response mode.
	expanding := req.expandContext && (req.responseMode != "compact" || req.expandContextSet)

	fetched := req.fetched
	if fetched == nil {
		fetched = make(map[fileKey]fileFetchResult)
	}
	hits = s.locatePhraseHits(ctx, hits, project, req, budget, expanding, fetched, warnings)
	results := s.results(hits, project, req.symbol, s.includeLinks(req.includeLinks), warnings)

	totalHits := result.TotalHits

	var expansion *ExpansionDiagnostics
	if expanding {
		results, expansion = s.expandResultContextsWithDiagnostics(ctx, results, budget, fetched, warnings)
		maybeWarnExpansionBudget(warnings, expansion, results)
	}

	if req.includeSnippets != nil && !*req.includeSnippets {
		for i := range results {
			results[i].Snippet = nil
		}
	}

	if req.responseMode == "compact" {
		results = compactResults(results)
		if !req.expandContextSet {
			expansion = nil
		}
	}

	pagination := newPagination(offset, pageSize, totalHits, len(results), nextCursor)
	pagination.TotalHitsUnit = totalHitsFiles
	// A file with many matching lines can fill several pages.
	pagination.TotalPagesIsMinimum = pagination.HasMore

	return SearchOutput{
		Project:       project,
		Mode:          req.mode,
		Query:         req.query,
		Pagination:    pagination,
		Results:       results,
		WarningFields: warnings.fields(),
		Diagnostics:   s.searchDiagnostics(offset, result.Start, pageSize),
		Expansion:     expansion,
	}, nil
}

// projectMatchWarning explains which projects path_exclude affects by name. It is
// empty when there are none.
func projectMatchWarning(excludes, projects []string) string {
	whole, partial := matchProjects(excludes, projects)
	var messages []string
	if len(whole.values) > 0 {
		messages = append(messages, fmt.Sprintf(
			"path_exclude (%s) also matches the names of whole projects, so nothing from them is returned: %s. "+
				"To leave out only part of a project, use a whole directory or file name with a slash or dot, such as test/ or main_test.go.",
			quotedList(whole.values), quotedList(whole.projects),
		))
	}
	if len(partial.values) > 0 {
		messages = append(messages, fmt.Sprintf(
			"path_exclude (%s) has a wildcard that also matches the names of projects: %s. "+
				"There, every path that matches the rest of the value was left out, for example all .go files for name*.go. "+
				"Use a wildcard that does not match the project name.",
			quotedList(partial.values), quotedList(partial.projects),
		))
	}
	return strings.Join(messages, " ")
}

// quotedList names up to maxNamedFiles items.
func quotedList(items []string) string {
	quoted := make([]string, min(len(items), maxNamedFiles))
	for i := range quoted {
		quoted[i] = strconv.Quote(items[i])
	}
	list := strings.Join(quoted, ", ")
	if more := len(items) - len(quoted); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// unsupportedModeError returns a capability error when the requested search
// mode was found unavailable during startup probing, and nil otherwise.
func (s *Service) unsupportedModeError(mode string) *Error {
	var available bool
	switch opengrok.Mode(mode) {
	case opengrok.ModeReference:
		available = s.cfg.Capabilities.SearchSymbolReferences
	case opengrok.ModeDefinition:
		available = s.cfg.Capabilities.SearchSymbolDefinitions
	default:
		return nil
	}
	if available {
		return nil
	}

	return &Error{
		Code: codeSearchModeUnsupported,
		Message: fmt.Sprintf(
			"This OpenGrok instance does not serve %q searches; startup capability probing found the mode unavailable.",
			mode,
		),
		Suggestion: "The query is not the problem — no query will succeed in this mode here. " +
			"Use operation=code (full-text) and filter with path_prefix, or check opengrok://capabilities for what this instance supports.",
	}
}

func (s *Service) searchDiagnostics(offset int, start int, maxResults int) *Diagnostics {
	if !s.cfg.Diagnostics {
		return nil
	}
	return &Diagnostics{
		OffsetUsed:         offset,
		OpenGrokStart:      start,
		OpenGrokMaxResults: maxResults,
	}
}
