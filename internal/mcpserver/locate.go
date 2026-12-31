// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// maxLocatedSnippetBytes caps the source line returned as a located hit's
// snippet, so one minified file cannot flood the page.
const maxLocatedSnippetBytes = 500

// maxNamedFiles caps the file names listed in a FIRST_MATCH_ONLY warning.
const maxNamedFiles = 5

// maxLocatedDistance keeps the pattern for "a b"~N small.
const maxLocatedDistance = 100

// locateTimeout caps how long a search waits for the files it reads to locate
// hits. OpenGrok has already answered by then, so slow files must not hold up
// or lose that answer.
const locateTimeout = 3 * time.Second

var (
	// queryPart finds the parts of a Lucene query that decide where a phrase
	// is searched: a phrase, with its distance if it has one, or an opening parenthesis, each with its optional
	// field; a closing parenthesis; and an escaped character, which is none of
	// these.
	queryPart   = regexp.MustCompile(`(?:(\w+)\s*:\s*)?(?:"((?:[^"\\]|\\.)*)"(?:~(\d+))?|(\())|(\))|\\.`)
	escapedChar = regexp.MustCompile(`\\(.)`)
	phraseToken = regexp.MustCompile(`[\p{L}\p{N}_]+|[^\s\p{L}\p{N}_]`)
	asciiWord   = regexp.MustCompile(`^\w+$`)
)

// locatePhraseHits fills in the line that OpenGrok leaves out for phrases it
// matched but could not place, which is common when the phrase contains
// punctuation. OpenGrok then returns one hit per file with no line number and
// "..." as the text. The phrase is searched for in the file itself.
//
// A search reads files for at most locateTimeout, and at most
// budget.MaxExpandedFiles of them. When expanding is set, the hits that already
// have a line will need files from the same limit, so it is shared in page
// order. A caller that set req.fetched asked for the files, so neither applies.
//
// Every file read is added to fetched, so later steps do not fetch it again.
func (s *Service) locatePhraseHits(
	ctx context.Context,
	hits []opengrok.Hit,
	project string,
	req searchRequest,
	budget config.BudgetValues,
	expanding bool,
	fetched map[fileKey]fileFetchResult,
	warnings *warningSet,
) []opengrok.Hit {
	// Path and history hits describe a file, not a line.
	if req.mode == string(opengrok.ModePath) || req.mode == string(opengrok.ModeHistory) {
		return hits
	}

	keyOf := func(hit opengrok.Hit) fileKey {
		if hit.Project == "" {
			return fileKey{project: project, filePath: hit.FilePath}
		}
		return fileKey{project: hit.Project, filePath: hit.FilePath}
	}
	unplaced := func(hit opengrok.Hit) bool {
		return hit.LineNumber <= 0 && !hit.AttributionUncertain && !isCommit(req, hit.Snippet)
	}

	maxFiles := budget.MaxExpandedFiles
	if req.fetched != nil {
		maxFiles = -1
	}
	pattern := phrasePattern(req.query)
	limited := false
	var keys, pageFiles []fileKey // files to read here; those plus the ones left to expansion
	for i, hit := range hits {
		key := keyOf(hit)
		willExpand := expanding && hit.LineNumber > 0 && !hit.AttributionUncertain &&
			(budget.MaxExpandedResults < 0 || i < budget.MaxExpandedResults)
		locate := pattern != nil && unplaced(hit) && !slices.Contains(keys, key)
		if !locate && !willExpand {
			continue
		}
		if !slices.Contains(pageFiles, key) {
			if maxFiles >= 0 && len(pageFiles) >= maxFiles {
				limited = limited || locate
				continue
			}
			pageFiles = append(pageFiles, key)
		}
		if locate {
			keys = append(keys, key)
		}
	}

	readCtx := ctx
	if req.fetched == nil {
		var cancel context.CancelFunc
		readCtx, cancel = context.WithTimeout(opengrok.BackgroundRead(ctx), locateTimeout)
		defer cancel()
	}
	s.fetchFiles(readCtx, keys, fetched)
	failed := 0
	for _, key := range keys {
		if fetched[key].err != nil {
			failed++
		}
	}

	hits = slices.Clone(hits)
	unknown := 0
	var withMore, firstMatches []string
	for i := range hits {
		hit := &hits[i]
		if !unplaced(*hit) {
			continue
		}
		// A file that was skipped or could not be read has empty content here,
		// which no phrase matches.
		line, text, more := locatePhrase(fetched[keyOf(*hit)].content, pattern)
		if line == 0 {
			unknown++
			continue
		}
		hit.LineNumber, hit.Snippet = line, &text
		if more {
			withMore = append(withMore, hit.FilePath)
			firstMatches = append(firstMatches, text)
		}
	}

	if len(withMore) > 0 {
		names := strings.Join(withMore[:min(len(withMore), maxNamedFiles)], ", ")
		if len(withMore) > maxNamedFiles {
			names += ", ..."
		}
		warnings.add(warnFirstMatchOnly, fmt.Sprintf(
			"OpenGrok matched this phrase per file, not per line, so each file is listed once, at its first match. "+
				"Later pages do not return the other matches. Files with more matches: %d (%s). Read a file to see all of its matches.%s",
			len(withMore), names, s.referencesHint(req, firstMatches),
		))
	}
	if failed > 0 {
		warnings.add(warnFileReadFailed, fmt.Sprintf(
			"Files that could not be read, or not in time, to find where the phrase matches: %d. Their results have no line_number. Reading them yourself may fail too.",
			failed,
		))
	}
	if filters := onlyFilters(req); unknown > 0 && len(filters) > 0 {
		message := fmt.Sprintf(
			"The query has only filters (%s), so whole files matched. Results have no line_number because there is no line to find. To get lines, add a word to search for.",
			strings.Join(filters, ", "),
		)
		warnings.add(warnLineNumberUnknown, message)
	} else if unknown > 0 {
		advice := " Read the file to find it."
		switch {
		case failed > 0 && failed == len(keys):
			advice = "" // FILE_READ_FAILED explains it
		case limited && maxFiles > 0:
			advice = fmt.Sprintf(
				" A search looks up the position in at most %d files per page. To get every position, repeat the search with page_size=%d and no cursor, then follow next_cursor.",
				maxFiles, maxFiles,
			)
		}
		warnings.add(warnLineNumberUnknown, fmt.Sprintf(
			"Results without line_number and snippet: %d. OpenGrok matched the file but did not say where. The match is real; only its position is unknown.%s",
			unknown, advice,
		))
	}
	return hits
}

// calledName is a name directly before a parenthesis, as in client.Do(req).
var calledName = regexp.MustCompile(`([\p{L}_][\p{L}\p{N}_]*)\(`)

// notCalled are keywords that some code style writes directly before a parenthesis.
var notCalled = strings.Fields("if for foreach while switch catch return sizeof")

// declares finds the start of a declaration, which looks like a call.
var declares = regexp.MustCompile(`\b(?:func|function|fn|def)\b`)

// referencesHint suggests a reference search, which finds every line, if the query of
// the user is one phrase that calls a single symbol. Phrases ignore case and symbols do
// not, so the lines that matched must have the name as it is in the query.
func (s *Service) referencesHint(req searchRequest, lines []string) string {
	query := strings.TrimSpace(req.userQuery)
	isPhrase := req.autoQuoted || queryPhrase.FindString(query) == query
	if !s.cfg.Capabilities.SearchSymbolReferences || !isPhrase || declares.MatchString(query) {
		return ""
	}
	name := ""
	for _, match := range calledName.FindAllStringSubmatch(query, -1) {
		switch {
		case slices.Contains(notCalled, match[1]) || match[1] == name:
		case name != "":
			return ""
		default:
			name = match[1]
		}
	}
	if name == "" || slices.ContainsFunc(lines, func(line string) bool { return !strings.Contains(line, name) }) {
		return ""
	}
	return fmt.Sprintf(" To get every line, search for references to the symbol %s instead, which also finds other symbols with that name.", name)
}

// phrasePattern builds a pattern that finds the quoted phrases of a Lucene
// query in source text, or returns nil when the query has none. Like OpenGrok's
// index it ignores case and the whitespace between tokens. Phrases aimed at
// another field, such as path:"x" or path:("x" OR "y"), are left out.
//
// ponytail: proximity is only located for two words in the order of the query, as
// in "a b"~5, and wildcards are matched literally. Other hits stay unplaced and
// are reported by LINE_NUMBER_UNKNOWN.
func phrasePattern(query string) *regexp.Regexp {
	var phrases []string
	var groups []bool // for each open parenthesis, whether it is for another field
	for _, match := range queryPart.FindAllStringSubmatch(query, -1) {
		otherField := len(groups) > 0 && groups[len(groups)-1]
		if field := match[1]; field != "" {
			otherField = field != "full"
		}
		switch {
		case match[4] != "":
			groups = append(groups, otherField)
			continue
		case match[5] != "":
			groups = groups[:max(0, len(groups)-1)]
			continue
		case otherField:
			continue
		}
		tokens := phraseToken.FindAllString(escapedChar.ReplaceAllString(match[2], "$1"), -1)
		between := `\s*`
		if distance, _ := strconv.Atoi(match[3]); distance > 0 {
			// More words share the distance, which a pattern cannot express.
			if len(tokens) != 2 {
				continue
			}
			between = fmt.Sprintf(`(?:\s*(?:[\p{L}\p{N}_]+|[^\s\p{L}\p{N}_])){0,%d}?\s*`, min(distance, maxLocatedDistance))
		}
		if len(tokens) == 0 {
			continue
		}
		var phrase strings.Builder
		for i, token := range tokens {
			if i > 0 {
				phrase.WriteString(between)
			}
			// \b keeps "in it" out of "within it", and keeps two words apart.
			// It only knows ASCII, so other words go without it.
			if asciiWord.MatchString(token) {
				token = `\b` + token + `\b`
			} else {
				token = regexp.QuoteMeta(token)
			}
			phrase.WriteString(token)
		}
		phrases = append(phrases, phrase.String())
	}
	if len(phrases) == 0 {
		return nil
	}
	pattern, err := regexp.Compile(`(?i)` + strings.Join(phrases, "|"))
	if err != nil {
		return nil
	}
	return pattern
}

// locatePhrase returns the 1-based line where pattern first matches, that
// line's text, and whether it matches again further on. The line is 0 when
// there is no match.
func locatePhrase(content string, pattern *regexp.Regexp) (line int, text string, more bool) {
	if pattern == nil {
		return 0, "", false
	}
	matches := pattern.FindAllStringIndex(content, 2)
	if len(matches) == 0 {
		return 0, "", false
	}

	start := matches[0][0]
	lineStart := strings.LastIndexByte(content[:start], '\n') + 1
	text, _, _ = strings.Cut(content[lineStart:], "\n")
	if len(text) > maxLocatedSnippetBytes {
		text = text[start-lineStart:]
		text = strings.ToValidUTF8(text[:min(len(text), maxLocatedSnippetBytes)], "")
	}
	return strings.Count(content[:start], "\n") + 1, strings.TrimSuffix(text, "\r"), len(matches) > 1
}
