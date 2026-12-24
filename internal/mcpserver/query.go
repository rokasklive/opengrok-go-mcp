// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// The patterns below read a query in which the parts that may hold any text
// have been replaced by placeholders: \x01 for a backslash escape, \x00 for a
// quoted phrase or a /regex/.
var (
	queryEscape = regexp.MustCompile(`\\[^\pL\pN_\s]`)
	queryPhrase = regexp.MustCompile(`"[^"]*"`)
	queryRegex  = regexp.MustCompile(`(^|[\s(:+-])/[^\s/*](?:[^/]*[^\s/])?/($|[\s)])`)

	plainWord     = regexp.MustCompile(`^[\pL\pN_]+$`)
	qualifiedName = regexp.MustCompile(`^[\pL\pN_]+(?:(?:\.|::|->|#)[\pL\pN_]+)+$`)

	// OpenGrok's documented fields. Any other name before a colon is code:
	// OpenGrok would search a field that does not exist and find nothing.
	queryField   = regexp.MustCompile(`(?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist|type|date|project):[^\s:=]`)
	queryBoolean = regexp.MustCompile(`(?:^|[\s(])(?:AND|OR|NOT)(?:[\s(]|$)`)
	// Lucene also accepts a space after the colon. For type and date that is
	// more often code, as in "type: string", unless a range follows.
	fieldSpace = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist):)\s+`)
	rangeSpace = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:type|date|project):)\s+([\[{])`)
	// In history mode date: is a real filter, so a date may follow too.
	dateSpace = regexp.MustCompile(`((?:^|\s)[+\-!(]*date:)\s+(\d)`)

	// querySign is a word that a leading + requires or a leading - excludes. A
	// shorter number is more often code, as in "return -1".
	querySign = regexp.MustCompile(`(?:^|\s)[+-]\(*(?:[\pL_\x00\x01$@#*]|\d{3})`)
	// queryOperator is a weaker sign of Lucene syntax. A leading wildcard only
	// counts in a query of one word: "return *param" is a pointer.
	queryOperator   = regexp.MustCompile(`[\x00\x01]|[\pL\pN_][*?~]`)
	leadingWildcard = regexp.MustCompile(`^[*?]+[\pL_][^\s(]*$`)

	// queryTerm is a term that Lucene can parse and that holds no punctuation
	// typical of code. A wildcard with a dot or hyphen, such as "*http.Client",
	// is code too: OpenGrok splits text there, so it could never match.
	queryTerm = regexp.MustCompile(termPattern(`[\pL\pN_\x01][\pL\pN_\x01.-]*`))
	// signedQueryTerm allows every character that Lucene does not reserve, except
	// for backticks and for terms without a letter or digit, such as "=" or "|".
	signedQueryTerm = regexp.MustCompile(termPattern(
		`(?:[^\s+\-!():^\[\]"{}~*?\\/\x00\x60]` + unreserved + `*)?[\pL\pN_\x01]` + unreserved + `*`))

	queryGroup = regexp.MustCompile(`([:+-])(?:\([^()]*\)|[\[{][^\]}]*[\]}])`)
	termSuffix = regexp.MustCompile(`(?:~[\d.]*)?(?:\^[\d.]+)?$`)
	oneWord    = regexp.MustCompile(`^[\pL\pN_\x00\x01*?]*$`)

	phraseEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	parentheses   = strings.NewReplacer("(", " ", ")", " ")
)

const unreserved = `[^\s!():^\[\]"{}~*?\\/\x00\x60]`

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
	// A lone * matches everything.
	if tokenized || trimmed == "" || trimmed == "*" || plainWord.MatchString(trimmed) {
		return trimmed, false, false
	}
	shape := queryEscape.ReplaceAllString(trimmed, "\x01")
	shape = queryPhrase.ReplaceAllString(shape, "\x00")
	shape = maskRegexes(shape)
	if mode == string(opengrok.ModeHistory) {
		shape = dateSpace.ReplaceAllString(shape, "${1}${2}")
	}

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

// maskRegexes replaces each /regex/ by its placeholder. Without any regex syntax
// in a longer query, text between slashes is a path, as in "GET /api/".
func maskRegexes(shape string) string {
	// Two spaces, so that neighbouring matches do not share one.
	shape = strings.Join(strings.Fields(shape), "  ")
	hasSyntax := func(match string) bool {
		return match == shape || strings.ContainsAny(strings.Trim(match, " ():+-"), " *+?|[(\\\x01")
	}
	if !slices.ContainsFunc(queryRegex.FindAllString(shape, -1), hasSyntax) {
		return shape
	}
	return queryRegex.ReplaceAllString(shape, "${1}\x00${2}")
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
	for i, term := range terms {
		if term == "&&" || term == "||" {
			if i == 0 || i == len(terms)-1 {
				return false // nothing to join
			}
			continue
		}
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
	return hasField || signed || queryOperator.MatchString(joined) || leadingWildcard.MatchString(joined)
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
		isField := queryField.MatchString(term)
		word := strings.TrimPrefix(term, "+")
		if name, value, _ := strings.Cut(word, ":"); isField && (name == "full" || name == "defs" || name == "refs") {
			word = value
		} else if isField {
			word = "" // Other fields only filter.
		}
		if excluded || strings.HasPrefix(term, "-") {
			excluded, joined = false, false
			continue
		}
		if !oneWord.MatchString(termSuffix.ReplaceAllString(word, "")) {
			return true
		}
		if !isField && !strings.HasPrefix(term, "+") {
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

var (
	// regexPath is a path that OpenGrok reads as a regex. As an exclusion it
	// must also have regexSyntax, because /vendor/ is more likely a directory.
	regexPath    = regexp.MustCompile(`^/[^/]+/$`)
	regexSyntax  = regexp.MustCompile(`\.[*+?]|[(\[{|\\]`)
	regexSpecial = regexp.MustCompile(`[^\pL\pN_*?]`)
	// wildcardSpecial leaves out * and ?, because exclusions may use them.
	wildcardSpecial = regexp.MustCompile(`[\\+\-!():^\[\]"{}~&|]`)
	parentDirs      = regexp.MustCompile(`^(?:\.{1,2}/)+`)
	pathOr          = regexp.MustCompile(`\bOR\b|\|\|`)
)

// applyPathExclude adds the space-separated exclusions in pathExclude to a
// search. Only full text accepts field names in the query. In other modes
// OpenGrok would search for the text "path:", so they go to the path field,
// which is also the query in path mode.
//
// asRegex writes wildcards as regexes, for an OpenGrok that rejects a leading
// wildcard.
func applyPathExclude(query, pathPrefix, pathExclude, mode string, asRegex bool) (newQuery, newPathPrefix string) {
	var terms []string
	hasRegex := false
	for _, value := range strings.Fields(pathExclude) {
		for _, clauses := range pathExclusions(value) {
			parts := make([]string, len(clauses))
			for i, clause := range clauses {
				parts[i] = clause.term(asRegex)
				hasRegex = hasRegex || strings.HasPrefix(parts[i], "/")
			}
			term := parts[0]
			if len(parts) > 1 {
				term = "(+" + strings.Join(parts, " +") + ")"
			}
			terms = append(terms, term)
		}
	}
	if len(terms) == 0 {
		return query, pathPrefix
	}
	switch opengrok.Mode(mode) {
	case opengrok.ModeFullText:
		return query + " -path:" + strings.Join(terms, " -path:"), pathPrefix
	case opengrok.ModePath:
		return excludeFromPath(query, terms, hasRegex), pathPrefix
	default:
		return query, excludeFromPath(pathPrefix, terms, hasRegex)
	}
}

// excludeFromPath adds exclusions to a query for the path field. OpenGrok only
// accepts a regex there when the whole query starts and ends with a slash, so
// one with a regex gets a first term that matches every path and an empty last
// one. Other slashes must then be escaped, which OpenGrok does itself otherwise.
func excludeFromPath(query string, terms []string, hasRegex bool) string {
	isRegex := regexPath.MatchString(query)
	if hasRegex && !isRegex {
		query = strings.ReplaceAll(query, "/", `\/`)
		if pathOr.MatchString(query) {
			query = "(" + query + ")"
		}
		query = strings.TrimSpace("/.*/ " + query)
	}
	query += " -" + strings.Join(terms, " -")
	if hasRegex || isRegex {
		query += " -//"
	}
	return strings.TrimSpace(query)
}

// pathClause is a part of an exclusion that OpenGrok can match by itself: names
// that follow each other, a single name with wildcards, or a regex for a name.
type pathClause struct {
	names []string
	regex string
}

func (c pathClause) isWildcard() bool {
	return len(c.names) == 1 && strings.ContainsAny(c.names[0], "*?")
}

// term writes the clause as Lucene syntax.
func (c pathClause) term(asRegex bool) string {
	switch {
	case c.regex != "":
		return c.regex
	case c.isWildcard() && asRegex:
		pattern := regexSpecial.ReplaceAllString(c.names[0], `\$0`)
		return "/" + strings.NewReplacer("*", ".*", "?", ".").Replace(pattern) + "/"
	case c.isWildcard():
		return wildcardSpecial.ReplaceAllString(c.names[0], `\$0`)
	}
	var phrase strings.Builder
	for i, name := range c.names {
		switch {
		case i == 1 && c.names[0] == ".":
			phrase.WriteByte(' ') // ". go" is an extension, ".go" a hidden name
		case i > 0 && name != "." && c.names[i-1] != ".":
			phrase.WriteByte('/')
		}
		phrase.WriteString(name)
	}
	return `"` + phraseEscaper.Replace(phrase.String()) + `"`
}

// matches reports whether the clause matches within the given names.
func (c pathClause) matches(names []string) bool {
	switch {
	case c.regex != "":
		pattern, err := regexp.Compile("^(?:" + strings.Trim(c.regex, "/") + ")$")
		return err == nil && slices.ContainsFunc(names, pattern.MatchString)
	case c.isWildcard():
		return slices.ContainsFunc(names, func(name string) bool {
			matched, _ := path.Match(c.term(false), name)
			return matched
		})
	}
	for i := range names {
		if len(names)-i >= len(c.names) && slices.Equal(names[i:i+len(c.names)], c.names) {
			return true
		}
	}
	return false
}

// pathExclusions translates one path_exclude value. A path is left out if all
// clauses of any returned exclusion match it.
func pathExclusions(value string) [][]pathClause {
	if strings.Trim(value, `"/.*?`) == "" {
		return nil
	}
	if regexPath.MatchString(value) && regexSyntax.MatchString(value) {
		return [][]pathClause{{{regex: value}}}
	}
	value = strings.ToLower(strings.Trim(value, `"`)) // like the index
	if !strings.ContainsAny(value, "/.") {
		if !strings.ContainsAny(value, "*?") {
			value = "*" + value + "*"
		}
		return [][]pathClause{{{names: []string{value}}}}
	}

	value = parentDirs.ReplaceAllString(value, "")
	inOneName := !strings.Contains(value, "/")
	if inOneName && strings.ContainsAny(value[:1], "_-") {
		value = "*" + value // "_test.go" is the end of a name
	}
	exclusions := [][]pathClause{pathClauses(value)}
	if inOneName && value[0] == '.' {
		// ".go" is a hidden name or an extension, but ".git*" only the former.
		if extension := pathClauses("*" + value); len(extension) == 1 && !extension[0].isWildcard() {
			exclusions = append(exclusions, extension)
		}
	}
	return exclusions
}

// pathClauses splits a pattern into clauses, because a phrase cannot hold
// wildcards. OpenGrok cannot require clauses to follow each other.
func pathClauses(pattern string) []pathClause {
	var clauses []pathClause
	var phrase []string
	endPhrase := func() {
		if len(phrase) > 1 || len(phrase) == 1 && phrase[0] != "." {
			clauses = append(clauses, pathClause{names: phrase})
		}
		phrase = nil
	}
	for _, name := range pathNames(pattern) {
		if !strings.ContainsAny(name, "*?") {
			phrase = append(phrase, name)
			continue
		}
		endPhrase()
		if strings.Trim(name, "*?") != "" {
			clauses = append(clauses, pathClause{names: []string{name}})
		}
	}
	endPhrase()
	return clauses
}

// pathNames splits a path as OpenGrok indexes it: at slashes and dots, with
// each dot as a name of its own. The leading dot of a hidden name stays.
func pathNames(value string) []string {
	var names []string
	for value != "" {
		if value[0] == '/' {
			value = value[1:]
			continue
		}
		end := len(value)
		if i := strings.IndexAny(value[1:], "/."); i >= 0 {
			end = i + 1
		}
		names = append(names, value[:end])
		value = value[end:]
		if strings.HasPrefix(value, ".") {
			names = append(names, ".")
			value = value[1:]
		}
	}
	return names
}

// excludedProjects finds the projects that pathExclude leaves out completely,
// because OpenGrok paths start with the project name, and the values that do so.
func excludedProjects(pathExclude string, projects []string) (values, excluded []string) {
	for _, value := range strings.Fields(pathExclude) {
		exclusions := pathExclusions(value)
		for _, project := range projects {
			names := pathNames(strings.ToLower(project))
			if !slices.ContainsFunc(exclusions, func(clauses []pathClause) bool {
				return !slices.ContainsFunc(clauses, func(clause pathClause) bool { return !clause.matches(names) })
			}) {
				continue
			}
			if !slices.Contains(values, value) {
				values = append(values, value)
			}
			if !slices.Contains(excluded, project) {
				excluded = append(excluded, project)
			}
		}
	}
	return values, excluded
}
