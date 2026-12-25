// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

var (
	// hintIgnored are the parts of a query that cannot break it, in the order in
	// which they are masked: escapes and "::", which OpenGrok escapes itself;
	// phrases; text between slashes, which is a regex even within a word; ranges.
	hintIgnored = []*regexp.Regexp{
		regexp.MustCompile(`\\.|::`),
		queryPhrase,
		regexp.MustCompile(`/[^/]*/`),
		regexp.MustCompile(`[\[{][^\[\]{}]*\sTO\s[^\[\]{}]*[\]}]`),
	}

	// hintCharacters find a character that Lucene cannot parse where it stands.
	hintCharacters = []*regexp.Regexp{
		regexp.MustCompile(`(["\\\[\]{}])`),
		regexp.MustCompile(`(\()\s*\)`),
		regexp.MustCompile(`(/)`),
		regexp.MustCompile(`(?:^|[\s(])(:)|(:)(?:[\s)]|$)|:[^\s:]*(:)`),
		// These may follow a term, also after a space, but nothing else.
		regexp.MustCompile(`(?:^|\(|(?:^|[\s(])(?:AND|OR|NOT|&&|\|\|)\s)\s*([~^])` +
			`|(\^)(?:[^\d.]|$)|\^[\d.]+\s*(\^)|~[^\s~]*\s*(~)|\)\s*(~)`),
		regexp.MustCompile(`(?:^|[\s()+\-!])([+-])\s*(?:[)+\-!]|$)|(!)\s*(?:[)+\-!]|$)`),
	}

	// hintOperators find an operator without a term on both sides.
	hintOperators = regexp.MustCompile(
		`(?:^|\()\s*(AND|OR|&&|\|\|)(?:[\s()]|$)` +
			`|(?:^|[\s()])(AND|OR|NOT|&&|\|\|)\s*(?:\)|$)` +
			`|(?:^|[\s()])(?:AND|OR|NOT|&&|\|\|)\s+(AND|OR|&&|\|\|)(?:[\s()]|$)`)

	hintField     = regexp.MustCompile(`^[+\-!(]*(?:full|defs|refs|path|hist|type|date|project):`)
	letterOrDigit = regexp.MustCompile(`[\pL\pN]`)
)

// maxHintExample caps the quoted text in a hint, because the error message
// already contains the whole query.
const maxHintExample = 100

// queryParseHint guesses why OpenGrok rejected a query, because its answer does
// not say. It is empty when nothing in the query stands out.
func queryParseHint(query, mode string) string {
	// Masks keep the length, so that positions also apply to the query.
	shape := query
	if mode == string(opengrok.ModePath) && !regexPath.MatchString(query) {
		shape = strings.ReplaceAll(shape, "/", "\x00") // OpenGrok escapes these
	}
	for _, ignored := range hintIgnored {
		shape = ignored.ReplaceAllStringFunc(shape, func(match string) string {
			return strings.Repeat("\x00", len(match))
		})
	}

	at := -1
	for _, pattern := range hintCharacters {
		if at = firstGroup(pattern, shape); at >= 0 {
			break
		}
	}
	if at < 0 {
		at = unpairedParenthesis(shape)
	}
	if at < 0 {
		if operator := hintOperators.FindStringSubmatch(shape); operator != nil {
			return fmt.Sprintf("The likely cause is %s, which is an operator and has nothing to join here. "+
				"Add the missing term, or remove it. To find it as text, put it in quotes.", strings.Join(operator[1:], ""))
		}
		return ""
	}

	character := query[at : at+1]
	if mode == string(opengrok.ModeDefinition) || mode == string(opengrok.ModeReference) {
		return fmt.Sprintf("The likely cause is the character %s. Symbols are indexed by their name alone, so leave out punctuation: foo, not foo( or a/foo.", character)
	}
	start := strings.LastIndexAny(shape[:at], " \t\r\n") + 1
	end := len(query)
	if i := strings.IndexAny(shape[at:], " \t\r\n"); i >= 0 {
		end = at + i
	}
	term := query[start:end]
	field, text := "", query
	if queryBoolean.MatchString(shape) || queryField.MatchString(shape) {
		field = hintField.FindString(term)
		text = strings.TrimPrefix(term, field)
	}
	advice := "quote it together with the text next to it"
	if example := field + `"` + phraseEscaper.Replace(text) + `"`; len(example) <= maxHintExample && letterOrDigit.MatchString(text) {
		advice = "use quotes: " + example
	}
	hint := fmt.Sprintf("The likely cause is the character %s", character)
	if term != character && len(term) <= maxHintExample {
		hint += " in " + term
	}
	return hint + ". To find it as text, " + advice + ". For a regex, use /.../."
}

// firstGroup returns where the first group that took part in a match starts, or
// -1 without a match.
func firstGroup(pattern *regexp.Regexp, text string) int {
	match := pattern.FindStringSubmatchIndex(text)
	for i := 2; i < len(match); i += 2 {
		if match[i] >= 0 {
			return match[i]
		}
	}
	return -1
}

// unpairedParenthesis returns the position of a parenthesis without a partner,
// or -1.
func unpairedParenthesis(text string) int {
	var open []int
	for i, r := range text {
		switch {
		case r == '(':
			open = append(open, i)
		case r == ')' && len(open) == 0:
			return i
		case r == ')':
			open = open[:len(open)-1]
		}
	}
	if len(open) > 0 {
		return open[len(open)-1]
	}
	return -1
}
