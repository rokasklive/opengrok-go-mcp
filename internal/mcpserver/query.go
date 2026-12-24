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

	plainWord     = regexp.MustCompile(`^[\pL\pN_]+$`)
	qualifiedName = regexp.MustCompile(`^[\pL\pN_]+(?:\.[\pL\pN_]+)+$`)

	// OpenGrok's documented fields. Any other name before a colon is code:
	// OpenGrok would search a field that does not exist and find nothing.
	queryField   = regexp.MustCompile(`(?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist|type|date|project):[^\s:=]`)
	queryBoolean = regexp.MustCompile(`(?:^|[\s(])(?:AND|OR|NOT)(?:[\s(]|$)`)
	// Lucene also accepts a space after the colon. For type and date that is
	// more often code, as in "type: string", unless a range follows.
	fieldSpace = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist):)\s+`)
	rangeSpace = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:type|date|project):)\s+([\[{])`)

	// querySign is a word that a leading + requires or a leading - excludes.
	querySign = regexp.MustCompile(`(?:^|\s)[+-]\(*[\pL_\x00\x01$@#*]`)
	// queryOperator and leadingWildcard are the weaker signs of Lucene syntax.
	queryOperator   = regexp.MustCompile(`[\x00\x01]|[\pL\pN_][*?~]`)
	leadingWildcard = regexp.MustCompile(`(?:^|\s)[*?]+[\pL_]`)

	// queryTerm is a term that Lucene can parse and that holds no punctuation
	// typical of code. A wildcard with a dot or hyphen, such as "*http.Client",
	// is code too: OpenGrok splits text there, so it could never match.
	queryTerm = regexp.MustCompile(`^(?:&&|\|\|)$|` + termPattern(`[\pL\pN_\x01][\pL\pN_\x01.-]*`))
	// signedQueryTerm allows every character that Lucene does not reserve.
	signedQueryTerm = regexp.MustCompile(termPattern(`[^\s+\-!():^\[\]"{}~*?\\/\x00][^\s!():^\[\]"{}~*?\\/\x00]*`))

	queryGroup = regexp.MustCompile(`([:+-])(?:\([^()]*\)|[\[{][^\]}]*[\]}])`)
	termSuffix = regexp.MustCompile(`(?:~[\d.]*)?(?:\^[\d.]+)?$`)
	oneWord    = regexp.MustCompile(`^[\pL\pN_\x00\x01*?]*$`)

	phraseEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	parentheses   = strings.NewReplacer("(", " ", ")", " ")
)

func termPattern(word string) string {
	return `^(?:[+-]?\(+)?[+-]?(?:\x00|[*?]*[\pL\pN_\x01][\pL\pN_\x01*?]*|` + word + `)(?:~[\d.]*)?(?:\^[\d.]+)?\)*$`
}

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
	shape := queryEscape.ReplaceAllString(trimmed, "\x01")
	shape = queryPhrase.ReplaceAllString(shape, "\x00")
	// Twice, because neighbouring matches share the space between them.
	shape = queryRegex.ReplaceAllString(shape, "${1}\x00${2}")
	shape = queryRegex.ReplaceAllString(shape, "${1}\x00${2}")

	var lucene bool
	switch {
	case mode == string(opengrok.ModePath):
		// Paths are matched by component and have no code to protect.
		if !isMultiWord(trimmed) || strings.ContainsAny(trimmed, `"+-:*?`) || queryBoolean.MatchString(shape) {
			return trimmed, false, false
		}
	case !isMultiWord(trimmed) && mode == string(opengrok.ModeDefinition),
		mode == string(opengrok.ModeReference) && qualifiedName.MatchString(trimmed):
		// Symbols are indexed by bare name. Service.Search as a phrase would
		// miss a call such as s.Search.
		lucene = true
	default:
		lucene = isLuceneQuery(shape)
	}
	if !lucene {
		return `"` + phraseEscaper.Replace(trimmed) + `"`, true, false
	}
	return trimmed, false, matchesWordsSeparately(joinFields(shape))
}

// joinFields removes the space between a field and its value.
func joinFields(shape string) string {
	return rangeSpace.ReplaceAllString(fieldSpace.ReplaceAllString(shape, "${1}"), "${1}${2}")
}

// isLuceneQuery reports whether the shape of a query, as described above, is
// deliberate Lucene syntax. A field or a boolean operator is enough. Weaker
// signs also occur in code, so they only count if every term can be parsed.
func isLuceneQuery(shape string) bool {
	if queryField.MatchString(shape) || queryBoolean.MatchString(shape) {
		return true
	}
	joined := queryGroup.ReplaceAllString(joinFields(shape), "${1}x")
	hasField := queryField.MatchString(joined)
	termSyntax := queryTerm
	signed := querySign.MatchString(joined)
	if signed {
		termSyntax = signedQueryTerm
	}
	terms := strings.Fields(joined)
	onlyExcludes := true
	for _, term := range terms {
		if _, value, isField := strings.Cut(term, ":"); isField && queryField.MatchString(term) {
			term = value
		}
		if !termSyntax.MatchString(term) {
			return false
		}
		onlyExcludes = onlyExcludes && strings.HasPrefix(term, "-")
	}
	// Lucene finds nothing for a query that only excludes, such as "-race".
	if onlyExcludes || strings.Count(joined, "(") != strings.Count(joined, ")") {
		return false
	}
	// With parentheses, a leading * is a pointer, as in "func (s *Service) search".
	return hasField || signed || queryOperator.MatchString(joined) ||
		leadingWildcard.MatchString(joined) && !strings.Contains(joined, "(")
}

// matchesWordsSeparately reports whether a Lucene query has neighbouring terms
// that no operator joins, or a term that OpenGrok splits, such as http.Client.
func matchesWordsSeparately(shape string) bool {
	shape = parentheses.Replace(queryGroup.ReplaceAllString(shape, "${1}x"))
	seen, joined, excluded := false, false, false
	for _, term := range strings.Fields(shape) {
		switch term {
		case "AND", "OR", "&&", "||":
			joined = true
			continue
		case "NOT":
			excluded = true
			continue
		}
		required := strings.HasPrefix(term, "+")
		if excluded || strings.HasPrefix(term, "-") || queryField.MatchString(term) {
			excluded, joined = false, false
			continue
		}
		if !oneWord.MatchString(termSuffix.ReplaceAllString(strings.TrimPrefix(term, "+"), "")) {
			return true
		}
		if !required {
			if seen && !joined {
				return true
			}
			seen = true
		}
		joined = false
	}
	return false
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
