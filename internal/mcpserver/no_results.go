// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// analyzerNames are the file types that OpenGrok 1.3 and later know: the class
// names of its analyzers in lowercase, without "Analyzer".
var analyzerNames = strings.Fields(`
	ada asm bzip2 c clojure cobol csharp cxx eiffel elf erlang fortran golang gzip
	haskell hcl ignorant image jar java javaclass javascript json kotlin lisp lua
	mandoc ocaml pascal perl php plain plsql powershell python r ruby rust scala sh
	sql swift tar tcl terraform troff typescript uuencode vb verilog xml yaml zip`)

// plainWords are several words without quotes or other syntax.
var plainWords = regexp.MustCompile(`^\w+(?:\s+\w+)+$`)

// proximity is a phrase such as "opengrok help"~10, whose words may be apart.
var proximity = regexp.MustCompile(`"[^"]*"~\d+`)

// pathFieldRegex is a regex for the path field, which the advice on words does not fit.
var pathFieldRegex = regexp.MustCompile(`path:\s*\(?/\S*`)

// symbolNameAdvice leaves out the advice on wildcards if query has one.
func symbolNameAdvice(query string) string {
	if strings.ContainsAny(query, "*?") {
		return " Symbol names are case-sensitive: try another capitalization, or a full_text search, which ignores case."
	}
	return " Symbol names are case-sensitive and must be complete: try another capitalization, a wildcard such as Client*, or a full_text search, which ignores case."
}

// copyAge says how old the copy of a project in the index is, or "" if OpenGrok does not say.
func (s *Service) copyAge(ctx context.Context, project string) string {
	newest, noHistory := s.newestCommit(ctx, project, time.Now().Add(indexTimeTimeout))
	if noHistory {
		return fmt.Sprintf(" The age of the copy of %s is unknown, because OpenGrok has no history for it.", project)
	}
	if newest == "" {
		return ""
	}
	return fmt.Sprintf(" The newest commit in the copy of %s is from %s. Changes since then, if any, are missing.", project, newest)
}

// hasRegex reports whether query has a regex such as /err.*/ outside quotes.
func hasRegex(query string) bool {
	return strings.Contains(maskRegexes(queryPhrase.ReplaceAllString(queryEscape.ReplaceAllString(query, "\x01"), " ")), "\x00")
}

func knownFileType(fileType string) bool {
	return slices.Contains(analyzerNames, strings.ToLower(strings.TrimSpace(fileType)))
}

// maxNamedProjects caps the names of projects in the explanation of an empty search.
const maxNamedProjects = 5

// searchedProjects says which projects an empty search covered, if that is not clear
// from a request with one project.
func (s *Service) searchedProjects(projects []string, byDefault bool) string {
	names := func(projects []string) string {
		text := strings.Join(projects[:min(len(projects), maxNamedProjects)], ", ")
		if more := len(projects) - maxNamedProjects; more > 0 {
			text += fmt.Sprintf(" and %d more", more)
		}
		return text
	}
	if !byDefault {
		if len(projects) < 2 {
			return ""
		}
		return fmt.Sprintf(" Searched the projects %s.", names(projects))
	}
	others := slices.DeleteFunc(slices.Clone(s.cfg.Projects), func(name string) bool { return name == s.cfg.DefaultProject })
	switch {
	case len(others) > 0:
		return fmt.Sprintf(" Only the default project %s was searched, not %s. To search another one, pass project.", s.cfg.DefaultProject, names(others))
	case len(s.cfg.Projects) == 0: // unknown
		return fmt.Sprintf(" Only the default project %s was searched. If the server has others, pass project to search them.", s.cfg.DefaultProject)
	}
	return ""
}

// warnNoMatches explains an empty search: how old the index is, and what in the
// request may be too strict. projects are those that were searched, byDefault if the
// request named none.
func (s *Service) warnNoMatches(ctx context.Context, warnings *warningSet, projects []string, byDefault bool, mode, query, pathPrefix, pathExclude, fileType string) {
	// OpenGrok does not reject an unknown analyzer name. It just finds nothing.
	if fileType != "" && !knownFileType(fileType) {
		warnings.add(warnFileTypeNoMatch, fmt.Sprintf(
			"No hits with file_type %q. file_type is an OpenGrok analyzer name, not a file extension — "+
				"common mistakes are \"go\" (use \"golang\"), \"cs\" (use \"csharp\"), \"py\" (use \"python\"). "+
				"Retry without file_type to confirm the query itself matches.",
			fileType,
		))
	}

	found, advice := "No files match.", ""
	isSymbol := false
	switch opengrok.Mode(mode) {
	case opengrok.ModeDefinition, opengrok.ModeReference:
		isSymbol = true
		found = "No definitions match."
		if mode == string(opengrok.ModeReference) {
			found = "No references match."
		}
		if query != "*" {
			advice = symbolNameAdvice(query)
		}
	case opengrok.ModePath:
		found = "No file paths match."
		advice = " Each part of a name must match completely: try a wildcard such as client*. A wildcard does not reach past a dot: use *_test, not *_test.go, and go, not *.go."
	case opengrok.ModeHistory:
		found = "No commits match."
		if plainWord.MatchString(query) {
			advice = " Words must match completely: try another form of the word, or a wildcard such as limitation*, which also finds limitations."
		}
		if s.cfg.Capabilities.FileHistory && s.cfg.Capabilities.GetFileContext {
			advice += " The message may not name what the commit changed. To find the commit behind a line of code, read the file with include_annotations=true."
		}
	default:
		if plainWord.MatchString(query) {
			advice = " Words must match completely, so timeout does not find WithTimeout: try a wildcard such as *timeout*."
		}
		fields := inlineFields(query, false)
		if slices.Contains(fields, "defs:") || slices.Contains(fields, "refs:") {
			isSymbol = true
			advice = symbolNameAdvice(query)
		}
		if slices.Contains(fields, "date:") {
			advice += " date: is the time of the file on the OpenGrok server, which can be later than its last commit, and needs dates without dashes, as in date:[20260101 TO 20261231]."
		}
	}
	phrases := queryPhrase.FindAllString(proximity.ReplaceAllString(query, " "), -1)
	if mode != string(opengrok.ModePath) && slices.ContainsFunc(phrases, isMultiWord) {
		advice += " The words in quotes must follow each other exactly: try fewer of them, or remove the quotes and set tokenized:true where available."
	}

	if plainWords.MatchString(query) && !strings.Contains(query, " OR ") {
		advice += " Every word must be in the same file: join the words with OR to find any of them."
		if mode == string(opengrok.ModeHistory) {
			advice = strings.Replace(advice, "in the same file", "in the same commit message", 1)
		}
	}

	if mode != string(opengrok.ModePath) && hasRegex(pathFieldRegex.ReplaceAllString(query, " ")) {
		advice += " A regex must match one whole word and cannot span several. To match a part of a word, add .* on both sides, as in /.*rror.*/."
		if isSymbol {
			advice += " Only names are indexed as symbols, so leave out keywords such as func."
		} else {
			advice += " To find words near each other, use a query such as \"type interface\"~5."
		}
	}

	age := ""
	if len(projects) == 1 {
		age = s.copyAge(ctx, projects[0])
	}
	message := found + s.searchedProjects(projects, byDefault)
	if indexed := s.indexTime(ctx); indexed != "" {
		message += fmt.Sprintf(" OpenGrok last updated its index at %s, but the copy of a project in it can be older.", indexed)
	} else {
		message += " The index may be older than the code."
	}
	if age != "" {
		message += age
	} else if s.cfg.Capabilities.FileHistory {
		message += " The newest commit in the history of a project shows how old its copy is."
	}
	message += advice
	var filters []string
	if strings.TrimSpace(pathPrefix) != "" {
		filters = append(filters, "path_prefix")
	}
	if strings.TrimSpace(pathExclude) != "" {
		filters = append(filters, "path_exclude")
	}
	if fileType != "" {
		filters = append(filters, "file_type")
	}
	if len(filters) > 0 {
		message += fmt.Sprintf(" %s also limited the search.", strings.Join(filters, " and "))
	}
	if slices.Contains(filters, "path_prefix") {
		message += " path_prefix matches whole directory or file names, so src/api does not match src/api_v2."
	}
	warnings.add(warnNoResults, message)
}
