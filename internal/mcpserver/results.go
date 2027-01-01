// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/links"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// compactOutput leaves out what repeats in a response with response_mode=compact:
// each hit keeps its path, line, kind, snippet and one URL. A hit without a
// project has that of the whole response.
func compactOutput(output SearchOutput) SearchOutput {
	if output.compact {
		compactResults(output.Project, output.Results)
		output.Warning = nil
	}
	return output
}

func compactResults(project string, results []Result) {
	shared := !slices.ContainsFunc(results, func(r Result) bool { return r.Project != project })
	for i := range results {
		r := &results[i]
		r.ResultID, r.ResourceURI, r.DisplayTitle = "", "", ""
		r.Symbol, r.Metadata = nil, nil
		r.Citation = Citation{URL: r.Citation.URL}
		if r.AttributionUncertain {
			continue // the project is a guess
		}
		r.AttributionSource = ""
		if shared {
			r.Project = ""
		}
	}
}

// compactReadResults does the same for hits with their source.
func compactReadResults(project string, results []SearchAndReadResult) {
	shared := !slices.ContainsFunc(results, func(r SearchAndReadResult) bool { return r.Project != project })
	for i := range results {
		r := &results[i]
		r.ResultID, r.ResourceURI = "", ""
		r.Symbol = nil
		r.Citation = Citation{URL: r.Citation.URL}
		if r.AttributionUncertain {
			continue
		}
		r.AttributionSource = ""
		if shared {
			r.Project = ""
		}
	}
}

// selectLines returns the indexes of the hits from offset on that are not omitted
// and within the limit per file, and for each how many hits of its file come
// before it. fileHits is that number for the hit at offset, from earlier pages.
func selectLines(hits []opengrok.Hit, omitted []bool, maxHitsPerFile, offset, fileHits int) (lines, before []int) {
	keyOf := func(hit opengrok.Hit) fileKey { return fileKey{project: hit.Project, filePath: hit.FilePath} }
	counts := make(map[fileKey]int)
	if offset < len(hits) {
		counts[keyOf(hits[offset])] = fileHits
	}
	for i := offset; i < len(hits); i++ {
		key := keyOf(hits[i])
		if omitted != nil && omitted[i] || maxHitsPerFile > 0 && counts[key] >= maxHitsPerFile {
			continue
		}
		lines, before = append(lines, i), append(before, counts[key])
		counts[key]++
	}
	return lines, before
}

// parseSort validates a sort order. It returns the order in lower case, empty for
// relevance, and the value OpenGrok expects for it.
func parseSort(sortOrder string) (order, backendSort string, err error) {
	switch order = strings.ToLower(sortOrder); order {
	case "", "relevance":
		return "", "", nil
	case "path":
		return order, opengrok.SortByPath, nil
	case "date":
		return order, opengrok.SortByDate, nil
	default:
		return "", "", &Error{
			Code:    codeInvalidSort,
			Message: fmt.Sprintf("Invalid sort order %q; valid values: relevance, path, date", sortOrder),
		}
	}
}

// sortByPath returns the hits in the order of OpenGrok's path sort, which
// compares paths that start with the project.
func sortByPath(hits []opengrok.Hit) []opengrok.Hit {
	sorted := slices.Clone(hits)
	slices.SortStableFunc(sorted, func(a, b opengrok.Hit) int {
		return cmp.Or(
			strings.Compare(a.Project+"/"+a.FilePath, b.Project+"/"+b.FilePath),
			cmp.Compare(a.LineNumber, b.LineNumber),
		)
	})
	return sorted
}

func (s *Service) results(
	hits []opengrok.Hit,
	defaultProject string,
	req searchRequest,
	includeLinks bool,
	warnings *warningSet,
) []Result {
	results := make([]Result, 0, len(hits))
	for _, hit := range hits {
		project := hit.Project
		if project == "" {
			project = defaultProject
		}
		var fileLinks links.FileLinks
		hitCitation := citation(path.Base(hit.FilePath), "", 0)
		if hit.AttributionUncertain {
			warnings.addUncertainAttribution()
		} else {
			fileLinks = s.links.File(project, hit.FilePath, hit.LineNumber)
			hitCitation = citation(displayTitle(hit.FilePath, hit.LineNumber), fileLinks.DisplayURL, hit.LineNumber)
		}

		var resultSymbol *string
		if req.symbol != "" {
			value := req.symbol
			resultSymbol = &value
		}
		var attributionWarning *string
		if hit.AttributionWarning != "" {
			value := hit.AttributionWarning
			attributionWarning = &value
		}

		snippet, match, cut := hit.Snippet, lineMatch{}, false
		if snippet != nil && (hit.LineNumber > 0 || !isCommit(req, snippet)) { // commits have their own limit
			match = lineMatch{column: hit.MatchStart, text: (*snippet)[hit.MatchStart:max(hit.MatchStart, hit.MatchEnd)]}
			text := *snippet
			text, cut = shortenSnippet(text, hit.MatchStart, s.lineLimit())
			snippet = &text
		}

		result := Result{
			match:                match,
			cut:                  cut,
			ResultID:             project + ":" + hit.FilePath + ":" + strconv.Itoa(hit.LineNumber),
			Project:              project,
			FilePath:             hit.FilePath,
			AttributionUncertain: hit.AttributionUncertain,
			AttributionWarning:   attributionWarning,
			AttributionSource:    hit.AttributionSource,
			LineNumber:           hit.LineNumber,
			ColumnNumber:         nil,
			Kind:                 hit.Tag,
			Symbol:               resultSymbol,
			Snippet:              snippet,
			DisplayTitle:         displayTitle(hit.FilePath, hit.LineNumber),
			Citation:             hitCitation,
			ResourceURI:          fileLinks.ResourceURI,
		}
		if includeLinks {
			result.DisplayURL = fileLinks.DisplayURL
			result.RawURL = fileLinks.RawURL
		}

		results = append(results, result)
	}

	return results
}

type fileKey struct {
	project  string
	filePath string
}

type fileFetchResult struct {
	key     fileKey
	content string
	err     error
}

func (s *Service) expandResultContexts(ctx context.Context, results []Result, budget config.BudgetValues) []Result {
	expanded, _ := s.expandResultContextsWithDiagnostics(ctx, results, budget, make(map[fileKey]fileFetchResult), newWarningSet())
	return expanded
}

// expandResultContextsWithDiagnostics attaches source context to results. Files
// already in fetched are reused and count towards the file limit.
func (s *Service) expandResultContextsWithDiagnostics(ctx context.Context, results []Result, budget config.BudgetValues, fetched map[fileKey]fileFetchResult, warnings *warningSet) ([]Result, *ExpansionDiagnostics) {
	diagnostics := &ExpansionDiagnostics{
		Requested:        len(results),
		FetchConcurrency: s.contextFetchConcurrency(),
	}
	if len(results) == 0 {
		return results, diagnostics
	}

	eligibleResults := len(results)
	if budget.MaxExpandedResults >= 0 {
		eligibleResults = min(eligibleResults, budget.MaxExpandedResults)
	}
	diagnostics.SkippedResults = len(results) - eligibleResults

	seen := make(map[fileKey]bool)
	var missing []fileKey
	for _, r := range results[:eligibleResults] {
		if r.AttributionUncertain || r.LineNumber <= 0 {
			continue
		}
		key := fileKey{project: r.Project, filePath: r.FilePath}
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, ok := fetched[key]; !ok {
			missing = append(missing, key)
		}
	}
	if budget.MaxExpandedFiles >= 0 {
		if allowed := max(0, budget.MaxExpandedFiles-len(fetched)); len(missing) > allowed {
			diagnostics.SkippedFiles = len(missing) - allowed
			missing = missing[:allowed]
		}
	}
	s.fetchFiles(ctx, missing, fetched)
	for key := range seen {
		if file, ok := fetched[key]; ok && file.err == nil {
			diagnostics.FetchedFiles++
		}
	}

	for i := range results[:eligibleResults] {
		result := &results[i]
		if result.AttributionUncertain || result.LineNumber <= 0 {
			continue
		}
		key := fileKey{project: result.Project, filePath: result.FilePath}
		file, ok := fetched[key]
		if !ok || file.err != nil {
			continue
		}
		window, _, stale := s.searchHitWindow(result, file.content, budget.ContextBefore, budget.ContextAfter, warnings)
		if stale {
			warnings.addStaleSearchHit()
		}
		if window.StartLine > 0 {
			result.Context = &window
			diagnostics.ExpandedResults++
			diagnostics.ExpandedContextBytes += len(window.Content)
		}
	}
	diagnostics.SkippedResults = len(results) - diagnostics.ExpandedResults

	return results, diagnostics
}

// searchHitWindow keeps indexed coordinates for identification and drops line
// anchors from the evidence links when the current file lacks the indexed line.
func (s *Service) searchHitWindow(result *Result, content string, before, after int, warnings *warningSet) (window ResultContext, capped, stale bool) {
	window, capped = s.extractCappedWindow(content, result.LineNumber, before, after, result.match, warnings)
	stale = result.LineNumber > 0 && window.StartLine == 0
	if stale {
		fileLinks := s.links.File(result.Project, result.FilePath, 0)
		result.Citation = citation(path.Base(result.FilePath), fileLinks.DisplayURL, 0)
		result.ResourceURI = fileLinks.ResourceURI
		if result.DisplayURL != "" {
			result.DisplayTitle = result.Citation.Title
			result.DisplayURL = fileLinks.DisplayURL
		}
	}
	return window, capped, stale
}

// fetchFiles reads keys with bounded concurrency and stores each outcome,
// failures included, in fetched.
func (s *Service) fetchFiles(ctx context.Context, keys []fileKey, fetched map[fileKey]fileFetchResult) {
	jobs := make(chan fileKey)
	ch := make(chan fileFetchResult, len(keys))
	for range min(s.contextFetchConcurrency(), len(keys)) {
		go func() {
			for key := range jobs {
				ch <- s.fetchExpandedFile(ctx, key)
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, key := range keys {
			jobs <- key
		}
	}()
	for range keys {
		r := <-ch
		fetched[r.key] = r
	}
}

func (s *Service) fetchExpandedFile(ctx context.Context, key fileKey) (result fileFetchResult) {
	result.key = key
	defer func() {
		if recovered := recover(); recovered != nil {
			result.err = fmt.Errorf("file content panic for %s/%s: %v", key.project, key.filePath, recovered)
		}
	}()

	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}
	result.content, result.err = s.readFile(ctx, key.project, key.filePath)
	return result
}

// fetchEach calls fetch for 0 to n-1 with bounded concurrency.
func (s *Service) fetchEach(n int, fetch func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(s.contextFetchConcurrency(), n) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				fetch(i)
			}
		})
	}
	wg.Wait()
}

func (s *Service) contextFetchConcurrency() int {
	if s.cfg.ContextFetchConcurrency <= 0 {
		return 1
	}

	return s.cfg.ContextFetchConcurrency
}

func emptySearchOutput(mode string, query string) SearchOutput {
	return SearchOutput{
		Mode:    mode,
		Query:   query,
		Results: []Result{},
	}
}
