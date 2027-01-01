// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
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
	// query is what the response repeats. req.query gets the path filters too.
	query, pathPrefix := req.query, exactPath(req.pathPrefix)
	excludes, err := pathExcludeValues(req.pathExclude)
	if err != nil {
		return emptySearchOutput(req.mode, query), err
	}
	scoped := query
	if req.mode == string(opengrok.ModePath) {
		scoped = limitPath(query, pathPrefix)
	}
	req.query, req.pathPrefix = applyPathExclude(scoped, pathPrefix, excludes, req.mode, false)

	if err := validateResponseMode(req.responseMode); err != nil {
		return emptySearchOutput(req.mode, query), err
	}

	sortOrder, backendSort, err := parseSort(req.sort)
	if err != nil {
		return emptySearchOutput(req.mode, query), err
	}

	budget, err := s.resolveBudgetTier(req.contextBudget)
	if err != nil {
		return emptySearchOutput(req.mode, query), err
	}

	projects, err := s.resolveSearchProjects(req.project, req.projects, req.allowAllProjects)
	if err != nil {
		return emptySearchOutput(req.mode, query), err
	}
	project := firstProject(projects)

	pageSize := s.pageSize(req.pageSize)
	maxHitsPerFile := req.maxHitsPerFile
	offset := 0
	lineOffset, fileHits := 0, 0
	if req.cursor != "" {
		state, err := cursor.Decode(s.cursorScope, req.cursor)
		if err != nil {
			return emptySearchOutput(req.mode, query), invalidCursorError()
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
			return emptySearchOutput(req.mode, query), invalidCursorError()
		}

		offset = state.Offset
		pageSize = s.pageSize(state.PageSize)
		lineOffset = state.LineOffset
		maxHitsPerFile = state.MaxHitsPerFile
		if state.FileHits != nil {
			fileHits = *state.FileHits
		}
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
	regexRequest := backendRequest
	regexRequest.Query, regexRequest.PathPrefix = applyPathExclude(scoped, pathPrefix, excludes, req.mode, true)
	result, err := s.searchExcluding(ctx, backendRequest, regexRequest)
	if err != nil {
		if isQueryParserStatus(err) {
			// OpenGrok answers 400 both for a malformed query and for a search
			// mode the instance does not serve at all. When startup probing
			// already found the mode unavailable, the query is not the problem
			// and query-syntax advice actively misleads the caller.
			if modeErr := s.unsupportedModeError(req.mode); modeErr != nil {
				return emptySearchOutput(req.mode, query), modeErr
			}
			return emptySearchOutput(req.mode, query), newQueryParserError(req.query, queryParseHint(query, req.mode), err)
		}
		return emptySearchOutput(req.mode, query), fmt.Errorf("search: %w", err)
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
	// Positions are indexes of the whole window, which stay the same when a file
	// that could not be read for one page can be read for the next.
	var omitted, unchecked []bool
	rawHits := windowHits
	isReference := req.mode == string(opengrok.ModeReference)
	if isReference || req.mode == string(opengrok.ModeDefinition) {
		windowHits, omitted, unchecked = s.checkArguments(ctx, query, project, windowHits, isReference)
	}
	isHistory := req.mode == string(opengrok.ModeHistory)
	commitsChecked := false
	if isHistory {
		omitted, commitsChecked = commitsWithoutAllWords(query, windowHits)
	}
	warnings := newWarningSet()
	if req.cursor == "" {
		s.warnPageSizeCapped(warnings, req.pageSize)
	}
	if lineOffset > len(windowHits) {
		// The window shrank (reindex, or a changed corpus) — the saved position
		// no longer exists, and silently returning page 1 would look like a loop.
		return emptySearchOutput(req.mode, query), invalidCursorError()
	}
	lineCap, lineCapField := pageSize, "page_size"
	if req.maxLines > 0 && req.maxLines < lineCap {
		lineCap, lineCapField = req.maxLines, "max_results"
	}
	lines, before := selectLines(windowHits, omitted, maxHitsPerFile, lineOffset, fileHits)
	pageEnd := len(windowHits)
	windowExhausted := true
	cut, remaining := cutPage(windowHits, lines, lineCap, req)
	if remaining > 0 {
		pageEnd, fileHits = lines[cut], before[cut]
		lines = lines[:cut]
		windowExhausted = false
		unit := "matching lines"
		if req.mode == string(opengrok.ModeHistory) {
			unit = "commits"
		}
		warnings.add(warnPageSizeTruncated, fmt.Sprintf(
			"The files on this page hold %d more %s than %s (%d) allows. "+
				"They are NOT lost — pass next_cursor to continue through them before the search moves on to further files.",
			remaining, unit, lineCapField, lineCap,
		)+s.raiseHint(lineCapField, lineCap))
	}
	hits := make([]opengrok.Hit, len(lines))
	for i, line := range lines {
		hits[i] = windowHits[line]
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
		nextState.LineOffset = pageEnd
		if maxHitsPerFile > 0 {
			nextState.FileHits = &fileHits
		}
	}

	nextCursor, err := s.nextCursor(nextState, result.TotalHits, windowExhausted)
	if err != nil {
		return emptySearchOutput(req.mode, query), fmt.Errorf("search cursor: %w", err)
	}

	if lineOffset == 0 {
		warnings.add(warnCommitsLimited, s.commitsLimitedWarning(req, windowHits))
	}
	emptyPage := len(hits) == 0 && nextCursor != nil
	if isHistory && omitted != nil {
		warnings.add(warnCommitsOmitted, commitsOmittedWarning(windowHits[lineOffset:pageEnd], omitted[lineOffset:pageEnd], emptyPage))
	} else if omitted != nil {
		addOmittedWarnings(warnings, query, rawHits[lineOffset:pageEnd], omitted[lineOffset:pageEnd], isReference, emptyPage)
		n := countTrue(unchecked[lineOffset:pageEnd])
		switch {
		case n > 0 && isReference:
			warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
				uncheckedLines+" Their kind may be wrong, and those without a snippet may not contain the symbol.", n))
		case n > 0:
			warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
				uncheckedLines+" They are included, but may be only a parameter or a field of the symbol. Check the source before you cite one as a definition.", n))
		}
	} else if req.includeSnippets == nil || *req.includeSnippets {
		var noText []bool
		hits, noText = s.restoreSnippets(ctx, project, req.query, hits)
		if n := countTrue(noText); n > 0 {
			warnings.add(warnSymbolNamesMissing, fmt.Sprintf(
				"%d results have no snippet, because OpenGrok did not send the source text and the definitions of their files do not have it either. Read the line to see it.", n))
		}
	}
	warnings.add(warnFieldsPickFiles, s.fieldsPickFilesWarning(req, result.TotalHits))

	if req.autoQuoted {
		msg := "Searched for the query as an exact phrase. Set tokenized:true only if its words may be apart."
		if result.TotalHits == 0 {
			msg = "Nothing contains the query as an exact phrase, punctuation included. Try a shorter part of it, such as one identifier, or set tokenized:true to match its words separately. If you meant Lucene syntax, join the parts with AND; the wildcards * and ? only work within one word, as in Trim* or main AND *Service."
		}
		warnings.add(warnAutoQuotedQuery, msg)
	}
	if isHistory {
		if req.cursor == "" {
			warnings.add(warnCommonWords, ignoredWordsWarning(query))
		}
		if !commitsChecked && (isMultiWord(query) || strings.ContainsAny(query, "@&|")) {
			warnings.add(warnLooseWordSearch, "OpenGrok applies the query to the whole history of a file, so a commit may have only some of the words, and NOT or -word leaves out every commit of a file. For commits that have all words, search for the words alone, without other syntax, and set tokenized:true.")
		}
	} else if req.loose {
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
	warnings.add(warnFieldsAsText, fieldsAsTextWarning(cmp.Or(req.userQuery, query), req.autoQuoted, req.mode, s.cfg.Capabilities.FileHistory))
	if result.TotalHits == 0 {
		phrase := query
		if req.autoQuoted {
			phrase = "" // AUTO_QUOTED_QUERY explains it
		}
		s.warnNoMatches(ctx, warnings, searched, s.usesDefaultProject(req.project, req.projects, req.allowAllProjects), req.mode, phrase, pathPrefix, req.pathExclude, req.fileType)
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
	if sortOrder == "date" && s.cfg.Capabilities.ServerSideSort && req.cursor == "" && result.TotalHits > 1 {
		message := "Sorted by the time of each file on the OpenGrok server, newest first. This can be when OpenGrok got the file, not when it was last changed. The results do not have the time."
		if s.cfg.Capabilities.FileHistory {
			message += " For the dates of commits, read the history of a file or directory."
		}
		warnings.add(warnSortFileTime, message)
	}
	if result.TotalHits > searchWarnThreshold {
		msg := fmt.Sprintf("Query matched %d files. Consider narrowing with path_prefix, file_type, or a more specific query.", result.TotalHits)
		if req.userQuery == "" { // symbol searches do not accept file_type
			msg = fmt.Sprintf("Query matched %d files. Consider narrowing with path_prefix or path_exclude.", result.TotalHits)
		}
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
	results := s.results(hits, project, req, s.includeLinks(req.includeLinks), warnings)
	results, shortened := groupCommits(results, req)
	for i := range results {
		// OpenGrok sends this instead of text for a match without a line.
		if r := &results[i]; r.LineNumber <= 0 && r.Snippet != nil && *r.Snippet == "..." {
			r.Snippet = nil
		}
	}
	if shortened > 0 && (req.includeSnippets == nil || *req.includeSnippets) {
		warnings.add(warnMessagesShortened, fmt.Sprintf(
			"%d of the commits on this page were cut at %d characters and end with an ellipsis. The words that matched can be in the part left out.", shortened, maxCommitSnippetLength))
	}

	if (nextCursor != nil || req.cursor != "") && slices.ContainsFunc(results, func(r Result) bool { return r.LineNumber <= 0 && isCommit(req, r.Snippet) }) {
		warnings.add(warnCommitsSpanPages, "OpenGrok pages by file, so a commit here can be on other pages too, and other_files only has its files on this page. "+
			"For all commits with all their files, follow next_cursor until it is null and join results with the same revision. total_hits counts files, not commits."+s.raiseHint(lineCapField, lineCap))
	}

	totalHits := result.TotalHits

	var expansion *ExpansionDiagnostics
	if expanding {
		results, expansion = s.expandResultContextsWithDiagnostics(ctx, results, budget, fetched, warnings)
		if !req.expandContextSet {
			maybeWarnExpansionBudget(warnings, expansion, results)
		}
	}

	if req.includeSnippets != nil && !*req.includeSnippets {
		for i := range results {
			results[i].Snippet = nil
		}
	}

	if slices.ContainsFunc(results, func(r Result) bool { return r.cut && r.Snippet != nil }) {
		s.warnLinesShortened(warnings)
	}
	s.limitResults(results, project, req.responseMode == "compact", warnings, query, nextCursor, projects)

	if req.responseMode == "compact" {
		if req.includeLinks == nil || !*req.includeLinks {
			for i := range results {
				results[i].DisplayURL, results[i].RawURL = "", nil
			}
		}
		if !req.expandContextSet {
			expansion = nil
		}
	}

	if req.cursor == "" {
		found := make([]string, len(results))
		for i, r := range results {
			found[i] = r.Project
		}
		s.warnOldCopy(ctx, warnings, found)
	}

	pagination := newPagination(offset, pageSize, totalHits, len(results), nextCursor)
	pagination.TotalHitsUnit = totalHitsFiles
	if !pagination.HasMore && req.cursor == "" && maxHitsPerFile == 0 {
		pagination.TotalResults = warnings.totalResults(len(results))
	}
	pagination.RemainingInFiles = remaining
	// A file with many matching lines can fill several pages. Only a search that
	// fits on its first page has an exact total.
	pagination.TotalPagesIsMinimum = pagination.HasMore || req.cursor != ""
	if !windowExhausted || lineOffset > 0 {
		pagination.splitPage()
	}

	var several []string
	if len(projects) > 1 { // naming the first one looks as if only that was searched
		project, several = "", projects
	}
	return SearchOutput{
		Project:       project,
		Projects:      several,
		Mode:          req.mode,
		Query:         query,
		Pagination:    pagination,
		Results:       results,
		WarningFields: warnings.fields(),
		Diagnostics:   s.searchDiagnostics(offset, result.Start, pageSize),
		Expansion:     expansion,
		compact:       req.responseMode == "compact",
	}, nil
}

// searchExcluding sends request, or regexRequest, which has the same path
// exclusions as regexes. OpenGrok before 1.4 rejects a leading wildcard by default,
// but accepts a regex. That form is not the default because it needs a much longer
// query in the path field.
func (s *Service) searchExcluding(ctx context.Context, request, regexRequest opengrok.SearchRequest) (opengrok.SearchResult, error) {
	hasWildcards := regexRequest.Query != request.Query || regexRequest.PathPrefix != request.PathPrefix
	if hasWildcards && s.wildcardsRejected.Load() {
		return s.backend.Search(ctx, regexRequest)
	}
	result, err := s.backend.Search(ctx, request)
	if hasWildcards && isQueryParserStatus(err) && s.unsupportedModeError(string(request.Mode)) == nil {
		if retried, retryErr := s.backend.Search(ctx, regexRequest); retryErr == nil {
			s.wildcardsRejected.Store(true)
			return retried, nil
		}
	}
	return result, err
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
