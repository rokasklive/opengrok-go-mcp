// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"regexp"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// The patterns below read a query in which the parts that may hold any text
// have been replaced by placeholders: \x01 for a backslash escape, \x00 for a
// quoted phrase or a /regex/.
var (
	queryEscape = regexp.MustCompile(`\\[^\pL\pN_\s]`)
	queryPhrase = regexp.MustCompile(`"[^"]*"`)
	queryRegex  = regexp.MustCompile(`(^|[\s(:+-])/[^\s/](?:[^/]*[^\s/])?/($|[\s)])`)

	plainWord = regexp.MustCompile(`^[\pL\pN_]+$`)

	// OpenGrok's documented fields. Any other name before a colon is code:
	// OpenGrok would search a field that does not exist and find nothing.
	queryField   = regexp.MustCompile(`(?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist|type|date|project):[^\s:=]`)
	queryBoolean = regexp.MustCompile(`(?:^|[\s(])(?:AND|OR|NOT)(?:[\s(]|$)`)

	// queryTerm is a term Lucene can parse. Its operators are only taken as
	// intended when queryOperator also finds one in a place where code rarely
	// has it, so "(s *Service)" is code and "Pay* -test" is not. A wildcard with
	// a dot or hyphen, such as "*http.Client", is code too: OpenGrok splits text
	// there, so it could never match.
	queryTerm     = regexp.MustCompile(`^[+-]?\(*[+-]?(?:\x00|[*?]*[\pL\pN_\x01][\pL\pN_\x01*?]*|[\pL\pN_\x01][\pL\pN_\x01.-]*)(?:~[\d.]*)?(?:\^[\d.]+)?\)*$`)
	queryOperator = regexp.MustCompile(`[\x00\x01]|[\pL\pN_][*?~]|(?:^|\s)[+-]\(*[\pL_*]`)

	queryGroup = regexp.MustCompile(`([:+-])(?:\([^()]*\)|[\[{][^\]}]*[\]}])`)

	phraseEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// normalizeCodeQuery decides whether a query is Lucene syntax or text copied
// from code. Code is returned as one quoted phrase, with autoQuoted set, because
// its punctuation would otherwise fail to parse or act as operators. Escaping
// it instead does not work: OpenGrok then matches the pieces separately.
//
// Lucene syntax is returned as written. loose is set when that makes OpenGrok
// match several words separately although nothing in the query asks for it.
func normalizeCodeQuery(query, mode string, tokenized bool) (normalized string, autoQuoted, loose bool) {
	trimmed := strings.TrimSpace(query)
	if tokenized || trimmed == "" || plainWord.MatchString(trimmed) {
		return trimmed, false, false
	}
	// Definitions are indexed as bare names and paths by component, so a single
	// token such as Service.Search or internal/*_test.go works best unquoted.
	if !isMultiWord(trimmed) && (mode == string(opengrok.ModeDefinition) || mode == string(opengrok.ModePath)) {
		return trimmed, false, false
	}

	shape := queryEscape.ReplaceAllString(trimmed, "\x01")
	shape = queryPhrase.ReplaceAllString(shape, "\x00")
	shape = queryRegex.ReplaceAllString(shape, "${1}\x00${2}")
	if !isLuceneQuery(shape) {
		return `"` + phraseEscaper.Replace(trimmed) + `"`, true, false
	}
	return trimmed, false, matchesWordsSeparately(shape)
}

// isLuceneQuery reports whether the shape of a query, as described above, is
// deliberate Lucene syntax. A field or a boolean operator is enough. Weaker
// signs also occur in code, so they only count if every term can be parsed.
func isLuceneQuery(shape string) bool {
	if queryField.MatchString(shape) || queryBoolean.MatchString(shape) {
		return true
	}
	terms := strings.Fields(shape)
	onlyExcludes := true
	for _, term := range terms {
		if !queryTerm.MatchString(term) {
			return false
		}
		onlyExcludes = onlyExcludes && strings.HasPrefix(term, "-")
	}
	// Lucene finds nothing for a query that only excludes, such as "-race".
	if onlyExcludes || strings.Count(shape, "(") != strings.Count(shape, ")") {
		return false
	}
	return queryOperator.MatchString(shape) || len(terms) == 1 && strings.ContainsAny(shape, "*?")
}

// matchesWordsSeparately reports whether a Lucene query has two or more terms
// with nothing that says how to combine them.
func matchesWordsSeparately(shape string) bool {
	if queryBoolean.MatchString(shape) {
		return false
	}
	bare := 0
	for _, term := range strings.Fields(queryGroup.ReplaceAllString(shape, "${1}x")) {
		if !strings.HasPrefix(term, "+") && !strings.HasPrefix(term, "-") && !queryField.MatchString(term) {
			bare++
		}
	}
	return bare > 1
}

// isMultiWord reports whether the query contains more than one whitespace-
// delimited token.
func isMultiWord(query string) bool {
	return len(strings.Fields(query)) > 1
}

// queryHasDateField reports whether the query references the Lucene date: field
// as a whitespace-delimited token (e.g. "date:[...]" or "foo date:X"). It uses a
// token-prefix check so substrings inside other words (e.g. "candidate:") do not
// match.
func queryHasDateField(query string) bool {
	for _, token := range strings.Fields(query) {
		if strings.HasPrefix(token, "date:") {
			return true
		}
	}
	return false
}

// appendPathExcludes appends a Lucene -path: exclusion term for each
// whitespace-separated token in pathExclude. OpenGrok supports multiple path
// exclusions (e.g. -path:service -path:test), so a value like "service test"
// excludes both. Returns query unchanged when pathExclude is empty/blank.
func appendPathExcludes(query, pathExclude string) string {
	for _, token := range strings.Fields(pathExclude) {
		query += " -path:" + token
	}
	return query
}
