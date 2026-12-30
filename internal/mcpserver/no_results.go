// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// analyzerNames are the file types that OpenGrok 1.3 and later know: the class
// names of its analyzers in lowercase, without "Analyzer".
var analyzerNames = strings.Fields(`
	ada asm bzip2 c clojure cobol csharp cxx eiffel elf erlang fortran golang gzip
	haskell hcl ignorant image jar java javaclass javascript json kotlin lisp lua
	mandoc ocaml pascal perl php plain plsql powershell python r ruby rust scala sh
	sql swift tar tcl terraform troff typescript uuencode vb verilog xml yaml zip`)

const symbolNameAdvice = " Symbol names are case-sensitive and must be complete: try another capitalization, a wildcard such as Client*, or a full_text search, which ignores case."

func knownFileType(fileType string) bool {
	return slices.Contains(analyzerNames, strings.ToLower(strings.TrimSpace(fileType)))
}

// warnNoMatches explains an empty search: how old the index is, and what in the
// request may be too strict. filters names the parameters that narrowed it.
func (s *Service) warnNoMatches(ctx context.Context, warnings *warningSet, mode, query string, filters []string) {
	found, advice := "No files match.", ""
	switch opengrok.Mode(mode) {
	case opengrok.ModeDefinition, opengrok.ModeReference:
		found = "No definitions match."
		if mode == string(opengrok.ModeReference) {
			found = "No references match."
		}
		if query != "*" {
			advice = symbolNameAdvice
		}
	case opengrok.ModePath:
		found = "No file paths match."
		advice = " Each part of a name must match completely: try a wildcard such as client*."
	case opengrok.ModeHistory:
		found = "No commits match."
	default:
		if plainWord.MatchString(query) {
			advice = " Words must match completely, so timeout does not find WithTimeout: try a wildcard such as *timeout*."
		}
		fields := inlineFields(query)
		if slices.Contains(fields, "defs:") || slices.Contains(fields, "refs:") {
			advice = symbolNameAdvice
		}
		if slices.Contains(fields, "date:") {
			advice += " date: is when the file was last changed, and needs dates without dashes, as in date:[20260101 TO 20261231]."
		}
	}
	if phrase := queryPhrase.FindString(query); mode != string(opengrok.ModePath) && isMultiWord(phrase) {
		advice += " The words in quotes must follow each other exactly: try fewer of them, or remove the quotes and set tokenized:true where available."
	}

	message := found
	if indexed := s.indexTime(ctx); indexed != "" {
		message += fmt.Sprintf(" OpenGrok last updated its index at %s, but the copy of a project in it can be older.", indexed)
	} else {
		message += " The index may be older than the code."
	}
	if s.cfg.Capabilities.FileHistory {
		message += " The newest commit in the history of the project shows how old."
	}
	message += advice
	if len(filters) > 0 {
		message += fmt.Sprintf(" %s also limited the search.", strings.Join(filters, " and "))
	}
	warnings.add(warnNoResults, message)
}

// usedFilters names the parameters that are set.
func usedFilters(pathPrefix, pathExclude, fileType string) []string {
	var filters []string
	for _, filter := range [][2]string{{"path_prefix", pathPrefix}, {"path_exclude", pathExclude}, {"file_type", fileType}} {
		if strings.TrimSpace(filter[1]) != "" {
			filters = append(filters, filter[0])
		}
	}
	return filters
}
