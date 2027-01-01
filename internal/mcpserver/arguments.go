// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

var (
	symbolWord = regexp.MustCompile(`[\p{L}\p{N}_$*?]+`)
	plainName  = regexp.MustCompile(`[\p{L}\p{N}_$]+`)
	wholeRegex = regexp.MustCompile(`^/((?:[^/\\]|\\.)+)/$`)
	// inexactSymbol is syntax that matches names other than those in the query.
	inexactSymbol = regexp.MustCompile(`[/~\[{\\]`)
	// luceneOnly has the characters that mean something else in a Go regex.
	luceneOnly = regexp.MustCompile(`[@&~#"<>^$]`)
)

// uncheckedLines starts a SYMBOL_NAMES_UNAVAILABLE warning.
const uncheckedLines = "OpenGrok tags %d matching lines as argument, and they could not be checked, because the definitions of their files are unavailable or have no source text for the line, or the query has syntax that this server cannot compare with names."

// checkArguments looks at the hits of a definition search that OpenGrok tags as
// argument. It gives a line one tag, so this can mean a parameter with this name
// or type, or a field of the symbol, but also a method such as
// "func (e *Error) Error()". The definitions of the file tell. The hits come back
// in the same order, those that define the symbol with their real tag. omitted
// marks those that do not, and unchecked those where that is unknown.
//
// Parameters are references too, so for a reference search omitted only marks
// fields of the symbol on lines that do not contain it.
func (s *Service) checkArguments(ctx context.Context, query, project string, hits []opengrok.Hit, isReference bool) (checked []opengrok.Hit, omitted, unchecked []bool) {
	checked = slices.Clone(hits)
	omitted, unchecked = make([]bool, len(hits)), make([]bool, len(hits))
	onLine := s.definitionsOnLines(ctx, project, hits, func(h opengrok.Hit) bool { return h.Tag == "argument" })
	matches := symbolMatcher(query)
	for i := range checked {
		hit := &checked[i]
		if hit.Tag != "argument" {
			continue
		}
		text := definitionText(onLine[i])
		if hit.Snippet == nil {
			restoreSnippet(hit, onLine[i], matches)
		}
		if len(onLine[i]) == 0 || matches == nil {
			unchecked[i] = true
			continue
		}
		d := slices.IndexFunc(onLine[i], func(d opengrok.Definition) bool { return d.Type != "argument" && matches(d.Symbol) })
		switch {
		case d >= 0:
			hit.Tag = onLine[i][d].Type
		case !isReference:
			omitted[i] = true
		case hit.Snippet == nil:
			unchecked[i] = true
		case hits[i].Snippet == nil:
			omitted[i] = !slices.ContainsFunc(plainName.FindAllString(text, -1), matches)
		}
	}
	return checked, omitted, unchecked
}

// restoreSnippets fills in the text of lines that OpenGrok did not send, from the
// definitions of the file. missing marks those that stay without.
func (s *Service) restoreSnippets(ctx context.Context, project, query string, hits []opengrok.Hit) (restored []opengrok.Hit, missing []bool) {
	noText := func(h opengrok.Hit) bool { return h.Snippet == nil && h.LineNumber > 0 }
	missing = make([]bool, len(hits))
	if !slices.ContainsFunc(hits, noText) {
		return hits, missing
	}
	restored = slices.Clone(hits)
	words := plainName.FindAllString(query, -1)
	searchedWord := func(name string) bool {
		return slices.ContainsFunc(words, func(word string) bool {
			return strings.EqualFold(word, name) && !slices.Contains([]string{"AND", "OR", "NOT"}, word)
		})
	}
	onLine := s.definitionsOnLines(ctx, project, hits, noText)
	for i := range restored {
		if noText(restored[i]) {
			restoreSnippet(&restored[i], onLine[i], searchedWord)
			missing[i] = restored[i].Snippet == nil
		}
	}
	return restored, missing
}

// definitionText returns the source line of definitions on the same line, without
// its indentation. OpenGrok only sends it for those that are not arguments.
func definitionText(onLine []opengrok.Definition) string {
	text, _ := definitionOf(onLine)
	return text
}

// definitionOf returns that line, and the name that it is known for.
func definitionOf(onLine []opengrok.Definition) (text, symbol string) {
	for _, d := range onLine {
		if d.Type != "argument" && d.Text != "" {
			return d.Text, d.Symbol
		}
	}
	return "", ""
}

// restoreSnippet sets the source line of a hit from the definitions on it, if it is known.
// Its match is the first name that matches, or else what the line defines.
func restoreSnippet(hit *opengrok.Hit, onLine []opengrok.Definition, matches func(string) bool) {
	text, symbol := definitionOf(onLine)
	if text == "" {
		return
	}
	hit.Snippet = &text
	if i := strings.Index(text, symbol); i >= 0 {
		hit.MatchStart, hit.MatchEnd = i, i+len(symbol)
	}
	if matches == nil {
		return
	}
	for _, at := range plainName.FindAllStringIndex(text, -1) {
		if matches(text[at[0]:at[1]]) {
			hit.MatchStart, hit.MatchEnd = at[0], at[1]
			return
		}
	}
}

// definitionsOnLines returns the definitions on the line of each hit that want
// selects. They are empty if they could not be read.
func (s *Service) definitionsOnLines(ctx context.Context, project string, hits []opengrok.Hit, want func(opengrok.Hit) bool) [][]opengrok.Definition {
	keyOf := func(h opengrok.Hit) fileKey {
		if h.Project == "" {
			return fileKey{project: project, filePath: h.FilePath}
		}
		return fileKey{project: h.Project, filePath: h.FilePath}
	}
	// An uncertain project is a guess, and its file may be a different one.
	selected := func(h opengrok.Hit) bool { return !h.AttributionUncertain && want(h) }

	var files []fileKey
	index := map[fileKey]int{}
	for _, h := range hits {
		if _, ok := index[keyOf(h)]; !ok && selected(h) {
			index[keyOf(h)] = len(files)
			files = append(files, keyOf(h))
		}
	}
	definitions := s.definitionsByLine(ctx, files)
	onLine := make([][]opengrok.Definition, len(hits))
	for i, h := range hits {
		if selected(h) {
			onLine[i] = definitions[index[keyOf(h)]][h.LineNumber]
		}
	}
	return onLine
}

// symbolMatcher tells which names a query for symbols matches. OpenGrok returns the
// lines that match a regex or wildcard in any case, but other names only as
// written. It is nil for syntax that this does not know.
func symbolMatcher(query string) func(name string) bool {
	if match := wholeRegex.FindStringSubmatch(query); match != nil && !luceneOnly.MatchString(match[1]) {
		if pattern, err := regexp.Compile("(?i)^(?:" + match[1] + ")$"); err == nil {
			return pattern.MatchString
		}
	}
	if inexactSymbol.MatchString(query) {
		return nil
	}
	words := symbolWord.FindAllString(query, -1)
	return func(name string) bool {
		// OpenGrok may split a name such as my-func too.
		parts := append(plainName.FindAllString(name, -1), name)
		return slices.ContainsFunc(words, func(word string) bool {
			if strings.ContainsAny(word, "*?") {
				word = strings.ToLower(word)
				return slices.ContainsFunc(parts, func(part string) bool {
					ok, _ := path.Match(word, strings.ToLower(part))
					return ok
				})
			}
			return slices.Contains(parts, word)
		})
	}
}

// addOmittedWarnings says which lines a search for a symbol left out: those that have it
// as a parameter, and members of it. hits are as OpenGrok sent them: members of the
// symbol have no source text there.
func addOmittedWarnings(warnings *warningSet, query string, hits []opengrok.Hit, omitted []bool, isReference, emptyPage bool) {
	parameters, members := 0, 0
	for i, hit := range hits {
		switch {
		case !omitted[i]:
		case hit.Snippet == nil:
			members++
		default:
			parameters++
		}
	}
	end := " total_hits still counts their files."
	if emptyPage {
		end += " Nothing else matched on this page, so follow next_cursor."
	}
	if parameters > 0 {
		warnings.add(warnParametersOmitted, fmt.Sprintf("Left out lines that do not define %s but have it as the name or type of a parameter: %d. A reference search includes them.", query, parameters)+end)
	}
	if members > 0 {
		where := ""
		if isReference {
			where = ", on lines that do not contain the name"
		}
		warnings.add(warnMembersOmitted, fmt.Sprintf("Left out members of %s, such as struct fields%s: %d. They have other names themselves.", query, where, members)+end)
	}
}

func countTrue(values []bool) int {
	n := 0
	for _, value := range values {
		if value {
			n++
		}
	}
	return n
}
