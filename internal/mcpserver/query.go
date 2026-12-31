// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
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
	fieldSpace  = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:full|defs|refs|path|hist):)\s+`)
	rangeSpace  = regexp.MustCompile(`((?:^|\s)[+\-!(]*(?:type|date|project):)\s+([\[{])`)
	inlineField = regexp.MustCompile(`(?:^|[\s(])[+\-!(]*((?:full|defs|refs|path|hist|type|date|project):)(?:[^\s:=]|\s+[\d\[{])`)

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

	// queryToken is the start of a group with its field, its end, or a term.
	queryToken = regexp.MustCompile(`([+\-!]*)(?:(full|defs|refs|path|hist|type|date|project):)?\(|\)|[^\s()]+`)
	queryRange = regexp.MustCompile(`[\[{][^\]}]*[\]}]`)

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

// inlineFields returns the fields that a query uses, such as "date:", outside
// quotes and regexes. A space may follow the colon as in normalizeCodeQuery, but
// in text copied from code only before a number or a range.
func inlineFields(query string, isCode bool) []string {
	shape := maskRegexes(queryPhrase.ReplaceAllString(queryEscape.ReplaceAllString(query, "\x01"), "\x00"))
	if !isCode {
		shape = joinFields(shape)
	}
	var fields []string
	for _, match := range inlineField.FindAllStringSubmatch(shape, -1) {
		if !slices.Contains(fields, match[1]) {
			fields = append(fields, match[1])
		}
	}
	return fields
}

// searchedFields returns the fields that a Lucene query searches, with "full:" for
// words without one. Fields that only leave files out do not count.
func searchedFields(query string) []string {
	shape := maskRegexes(queryPhrase.ReplaceAllString(queryEscape.ReplaceAllString(query, "\x01"), "\x00"))
	shape = queryRange.ReplaceAllString(joinFields(shape), "x")
	type group struct {
		field   string
		negated bool
	}
	groups := []group{{field: "full:"}}
	var fields []string
	negated := false // by a NOT before the next term or group
	for _, match := range queryToken.FindAllStringSubmatch(shape, -1) {
		token, outer := match[0], groups[len(groups)-1]
		switch {
		case token == "AND" || token == "OR" || token == "&&" || token == "||":
			continue
		case token == "NOT" || token == "!":
			negated = true
			continue
		case token == ")":
			groups = groups[:max(1, len(groups)-1)]
			continue
		case strings.HasSuffix(token, "("):
			inner := group{field: outer.field, negated: outer.negated || negated || strings.ContainsAny(match[1], "-!")}
			if match[2] != "" {
				inner.field = match[2] + ":"
			}
			groups = append(groups, inner)
			negated = false
			continue
		}
		excluded := outer.negated || negated || strings.HasPrefix(token, "-") || strings.HasPrefix(token, "!")
		negated = false
		if excluded {
			continue
		}
		field := outer.field
		if match := inlineField.FindStringSubmatch(token); match != nil {
			field = match[1]
		}
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	return fields
}

// onlyFilters returns the fields of a query that picks whole files, such as
// date:[20260101 TO 20261231], and nil if it also searches for text.
func onlyFilters(req searchRequest) []string {
	if req.mode != string(opengrok.ModeFullText) || req.autoQuoted {
		return nil
	}
	fields := searchedFields(req.userQuery)
	if slices.ContainsFunc(fields, func(field string) bool { return field == "full:" || field == "defs:" || field == "refs:" }) {
		return nil
	}
	return fields
}

// fieldsPickFilesWarning says that defs: and refs: do not limit the lines of a
// result. It is empty when the query has neither, or nothing matched.
func (s *Service) fieldsPickFilesWarning(req searchRequest, totalHits int) string {
	if req.mode != string(opengrok.ModeFullText) || req.autoQuoted || totalHits == 0 {
		return ""
	}
	fields := searchedFields(req.userQuery)
	var messages []string
	if slices.Contains(fields, "defs:") {
		message := "defs: only picks the files that define the name. The results are all lines in them that contain it, also calls and comments."
		if s.cfg.Capabilities.SearchSymbolDefinitions {
			message += " To get only definitions, search for the name alone, without defs:, with mode=definition."
		}
		messages = append(messages, message)
	}
	if slices.Contains(fields, "refs:") {
		messages = append(messages, "refs: only picks the files that use the name. The results are all lines in them that contain it, also its definition and comments.")
	}
	return strings.Join(messages, " ")
}

// fieldsAsTextWarning explains inline fields in a mode where OpenGrok escapes
// the colon and searches them as text. It is empty when there are none.
func fieldsAsTextWarning(query string, isCode bool, mode string, canListHistory bool) string {
	fields := inlineFields(query, isCode)
	if mode == string(opengrok.ModeFullText) || len(fields) == 0 {
		return ""
	}
	message := fmt.Sprintf("Only full_text mode has inline fields. In %s mode OpenGrok searched %s as text, not as a filter. ",
		mode, strings.Join(fields, ", "))
	if mode == string(opengrok.ModeHistory) && slices.Contains(fields, "date:") {
		message += "To find commits by date, search for words of the date, such as May AND 2026. That repeats a commit for every file."
		if canListHistory {
			message += " Better, list the history of the project or a path, which shows the date of each commit, newest first."
		}
		return message
	}
	return message + "Remove them and use path_prefix, path_exclude or file_type where available, or search in full_text mode."
}

var (
	// regexPath is a path that OpenGrok reads as a regex, or several joined by
	// spaces. As an exclusion it must also have regexSyntax, because /vendor/ is
	// more likely a directory.
	regexPath    = regexp.MustCompile(`^/(?:[^/\\]|\\.)+/(?:\s.*/)?$`)
	regexSyntax  = regexp.MustCompile(`\.[*+?]|[(\[|\\]|\{\d`)
	regexSpecial = regexp.MustCompile(`[^\pL\pN_*?]`)
	// wildcardSpecial leaves out * and ?, because exclusions may use them.
	wildcardSpecial = regexp.MustCompile(`[\\+\-!():^\[\]"{}~&|]`)
	parentDirs      = regexp.MustCompile(`^(?:\.{1,2}/)+`)
	pathOr          = regexp.MustCompile(`\bOR\b|\|\|`)
	braceList       = regexp.MustCompile(`\{([^{}]*,[^{}]*)\}`)
	// anyHidden is a value such as .* or **/.*, which means hidden names.
	anyHidden = regexp.MustCompile(`^(?:\*+/)*\.\*+/?$`)
)

// maxBraceValues limits how many values lists such as {a,b}{c,d} may stand for,
// because each one makes the search longer.
const maxBraceValues = 50

// pathExcludeValues splits path_exclude into lowercase values, like the index,
// and writes out lists such as *.{js,go}.
func pathExcludeValues(pathExclude string) ([]string, error) {
	var values []string
	pending := strings.Fields(strings.ToLower(pathExclude))
	for len(pending) > 0 {
		value := pending[0]
		pending = pending[1:]
		if strings.HasPrefix(strings.TrimLeft(value, `"`), "!") {
			return nil, &Error{
				Code:       codeInvalidPathExclude,
				Message:    fmt.Sprintf("path_exclude does not support %q: a value cannot start with !.", value),
				Suggestion: "Every value is already left out, so drop the !. To search only some paths, use path_prefix.",
			}
		}
		list := braceList.FindStringSubmatchIndex(value)
		if list == nil || isPathRegex(value) {
			values = append(values, value)
			continue
		}
		var expanded []string
		for _, item := range strings.Split(value[list[2]:list[3]], ",") {
			expanded = append(expanded, value[:list[0]]+item+value[list[1]:])
		}
		pending = append(expanded, pending...)
		if len(values)+len(pending) > maxBraceValues {
			return nil, &Error{
				Code:       codeInvalidPathExclude,
				Message:    fmt.Sprintf("path_exclude has too many values: its lists in braces stand for more than %d.", maxBraceValues),
				Suggestion: "Use fewer lists, or a wildcard or a directory that covers them.",
			}
		}
	}
	return values, nil
}

func isPathRegex(value string) bool {
	return regexPath.MatchString(value) && regexSyntax.MatchString(value)
}

// applyPathExclude adds the values from pathExcludeValues to a search. Only full
// text accepts field names in the query. In other modes OpenGrok
// would search for the text "path:", so they go to the path field, which is also
// the query in path mode.
//
// asRegex writes wildcards as regexes, for an OpenGrok that rejects a leading
// wildcard.
func applyPathExclude(query, pathPrefix string, excludes []string, mode string, asRegex bool) (newQuery, newPathPrefix string) {
	var terms []string
	hasRegex := false
	for _, value := range excludes {
		for _, clauses := range pathExclusions(value) {
			parts := make([]string, len(clauses))
			for i, clause := range clauses {
				parts[i] = "+" + clause.term(asRegex)
				hasRegex = hasRegex || strings.HasPrefix(parts[i], "+/")
			}
			term := strings.TrimPrefix(parts[0], "+")
			if len(parts) > 1 || clauses[0].whole && len(clauses[0].names) > 1 {
				term = "(" + strings.Join(parts, " ") + ")"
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

// symbolPathFilter is what the path field gets in a search for symbols, and the
// values of path_exclude.
func symbolPathFilter(pathPrefix, pathExclude string, asRegex bool) (filter string, excludes []string, err error) {
	excludes, err = pathExcludeValues(pathExclude)
	if err != nil {
		return "", nil, err
	}
	_, filter = applyPathExclude("", exactPath(pathPrefix), excludes, string(opengrok.ModeDefinition), asRegex)
	return filter, excludes, nil
}

// plainPath is a path without Lucene syntax or wildcards.
var plainPath = regexp.MustCompile(`^[\w./-]+$`)

// exactPath quotes a plain path_prefix. Otherwise OpenGrok also returns
// cursor_test.go for cursor.go, and rejects a path that starts with a slash.
func exactPath(prefix string) string {
	prefix = strings.TrimPrefix(strings.TrimSpace(prefix), "./")
	if plainPath.MatchString(prefix) {
		return `"` + prefix + `"`
	}
	return prefix
}

// limitPath requires a second path in a query for the path field, which holds
// both the query and path_prefix in path mode. See excludeFromPath for regexes.
func limitPath(query, pathPrefix string) string {
	if strings.TrimSpace(pathPrefix) == "" {
		return query
	}
	parts := []string{query, pathPrefix}
	hasRegex := slices.ContainsFunc(parts, regexPath.MatchString)
	for i, part := range parts {
		if hasRegex && !regexPath.MatchString(part) {
			part = strings.ReplaceAll(part, "/", `\/`)
		}
		parts[i] = "+(" + part + ")"
	}
	if hasRegex {
		return "/.*/ " + strings.Join(parts, " ") + " -//"
	}
	return strings.Join(parts, " ")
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
	// whole is set when the last name must be complete, so that server does not
	// match server.go.
	whole bool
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
	case !c.whole:
		return pathPhrase(c.names)
	}
	name := pathPhrase(c.names)
	term := name + " -" + pathPhrase(append(slices.Clone(c.names), "."))
	if len(c.names) == 1 {
		// A path with the name twice, such as server/server.go, matches too.
		return "((+" + term + ") OR " + strings.TrimSuffix(name, `"`) + " " + name[1:] + "~99)"
	}
	return term
}

// pathPhrase writes names that follow each other as a Lucene phrase.
func pathPhrase(names []string) string {
	var phrase strings.Builder
	for i, name := range names {
		switch {
		case i == 1 && names[0] == ".":
			phrase.WriteByte(' ') // ". go" is an extension, ".go" a hidden name
		case i > 0 && name != "." && names[i-1] != ".":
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
		end := i + len(c.names)
		if end <= len(names) && slices.Equal(names[i:end], c.names) && !(c.whole && end < len(names) && names[end] == ".") {
			return true
		}
	}
	return false
}

// pathExclusions translates one value from pathExcludeValues. A path is left out
// if all clauses of any returned exclusion match it.
func pathExclusions(value string) [][]pathClause {
	if strings.Trim(value, `"/.*?`) == "" && !anyHidden.MatchString(value) {
		return nil
	}
	if isPathRegex(value) {
		return [][]pathClause{{{regex: value}}}
	}
	value = strings.Trim(value, `"`)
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
			// A dot at the end stands before a wildcard, as in client.*
			clauses = append(clauses, pathClause{names: phrase, whole: phrase[len(phrase)-1] != "."})
		}
		phrase = nil
	}
	for _, name := range pathNames(pattern) {
		if !strings.ContainsAny(name, "*?") {
			phrase = append(phrase, name)
			continue
		}
		endPhrase()
		switch strings.Trim(name, "*") {
		case "", "?":
			continue
		case ".":
			name = ".?*" // .* also matches the dot before an extension
		}
		clauses = append(clauses, pathClause{names: []string{name}})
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

// projectMatches holds path_exclude values and the projects they affect.
type projectMatches struct{ values, projects []string }

func (m *projectMatches) add(value, project string) {
	if !slices.Contains(m.values, value) {
		m.values = append(m.values, value)
	}
	if !slices.Contains(m.projects, project) {
		m.projects = append(m.projects, project)
	}
}

// matchProjects finds the projects whose name matches a value, because OpenGrok
// paths start with the project name. A whole match leaves out the project. In a
// partial one, the name satisfies all wildcards of the value, so only its other
// parts still decide.
func matchProjects(excludes, projects []string) (whole, partial projectMatches) {
	for _, value := range excludes {
		for _, clauses := range pathExclusions(value) {
			for _, project := range projects {
				names := pathNames(strings.ToLower(project))
				all, wildcards, matched := true, 0, 0
				for _, clause := range clauses {
					ok := clause.matches(names)
					all = all && ok
					if clause.isWildcard() {
						wildcards++
						if ok {
							matched++
						}
					}
				}
				switch {
				case all:
					whole.add(value, project)
				case wildcards > 0 && matched == wildcards:
					partial.add(value, project)
				}
			}
		}
	}
	return whole, partial
}
