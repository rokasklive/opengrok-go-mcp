// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// codeReplyTooLarge marks a reply that is not sent, because it could end the session.
const codeReplyTooLarge = "REPLY_TOO_LARGE"

// lineLimit is the most characters of a line in a reply. One takes up to 13 bytes, and a
// line must always fit into fileLimit.
func (s *Service) lineLimit() int { return min(s.cfg.MaxLineLength, s.cfg.MaxReplyBytes/25) }

// fileLimit is the part of a reply for the text of a file read. The rest is for links,
// warnings and annotations.
func (s *Service) fileLimit() int { return s.cfg.MaxReplyBytes * 3 / 4 }

// replySize is how much v takes in a reply, which has it twice: as JSON, and as JSON in a
// text, where quotes and backslashes need one more.
func replySize(v any) int {
	data := mustMarshal(v)
	return 2*len(data) + bytes.Count(data, []byte(`"`)) + bytes.Count(data, []byte(`\`))
}

// skipCharacters returns the offset n characters after offset, or before it if n is negative.
func skipCharacters(text string, offset, n int) int {
	for ; n > 0 && offset < len(text); n-- {
		_, size := utf8.DecodeRuneInString(text[offset:])
		offset += size
	}
	for ; n < 0 && offset > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:offset])
		offset -= size
	}
	return offset
}

// cutLine returns at most limit characters of a line from the offset start on, and says
// how many are missing on each side.
func cutLine(line string, start, limit int) string {
	end := skipCharacters(line, start, limit)
	text := line[start:end]
	if n := utf8.RuneCountInString(line[:start]); n > 0 {
		text = fmt.Sprintf("[%d characters left out]…", n) + text
	}
	if n := utf8.RuneCountInString(line[end:]); n > 0 {
		text += fmt.Sprintf("…[%d characters left out]", n)
	}
	return text
}

// shortenLine cuts a line that is longer than limit to the part around the offset match.
func shortenLine(line string, match, limit int) (text string, cut bool) {
	if len(line) <= limit || utf8.RuneCountInString(line) <= limit {
		return line, false
	}
	return cutLine(line, startAround(line, match, limit), limit), true
}

// startAround returns where a part of limit characters around the offset match starts.
func startAround(line string, match, limit int) int {
	return min(skipCharacters(line, match, -limit/2), skipCharacters(line, len(line), -limit))
}

// shortenSnippet does the same for a line from a search. OpenGrok itself ends it some
// characters after the last match, without saying so, so the rest cannot be counted.
func shortenSnippet(line string, match, limit int) (text string, cut bool) {
	if len(line) <= limit || utf8.RuneCountInString(line) <= limit {
		return line, false
	}
	start := startAround(line, match, limit)
	return cutLine(line[:skipCharacters(line, start, limit)], start, limit) + "…[the line may go on]", true
}

// lineMatch is where a search found its match in a line.
type lineMatch struct {
	column int // offset
	text   string
}

// in returns the offset of the match in the source line. That can differ from the line of
// the search, so it takes the same text closest to the column, or the column itself.
func (m lineMatch) in(line string) int {
	best := min(m.column, len(line))
	if m.text == "" || strings.HasPrefix(line[best:], m.text) {
		return best
	}
	distance := math.MaxInt
	for from := 0; ; {
		i := strings.Index(line[from:], m.text)
		if i < 0 {
			return best
		}
		from += i
		if d := max(from-m.column, m.column-from); d < distance {
			best, distance = from, d
		}
		from += len(m.text)
	}
}

// sourceWindow returns the numbered lines from start to end. Long ones are cut around
// the match that matches has for them, or after the limit.
func (s *Service) sourceWindow(lines []string, start, end int, matches map[int]lineMatch, warnings *warningSet) string {
	window := make([]string, 0, end-start+1)
	for n := start; n <= end; n++ {
		line := lines[n-1]
		text, cut := shortenLine(line, matches[n].in(line), s.lineLimit())
		if cut {
			s.warnLinesShortened(warnings)
		}
		window = append(window, text)
	}
	return numberLines(strings.Join(window, "\n"), start, end)
}

// warnLinesShortened is for searches. File reads name the lines.
func (s *Service) warnLinesShortened(warnings *warningSet) {
	message := fmt.Sprintf("Lines of more than %d characters were cut, around the match if they have one. The text says how many characters are missing before it and, if known, after it.", s.lineLimit())
	if s.cfg.Capabilities.GetFileContext {
		message += " For another part of such a line, read the file with start_line and end_line set to its number, and start_column. If N characters are missing before the text, it starts at start_column N+1."
	} else {
		message += " citation.url has the whole line."
	}
	warnings.addOnce(warnLinesShortened, message)
}

// readLines cuts the long lines of a file read. They start at the character column.
func (s *Service) readLines(lines []string, column int) []string {
	shortened := make([]string, len(lines))
	for i, line := range lines {
		shortened[i] = cutLine(line, skipCharacters(line, 0, column-1), s.lineLimit())
	}
	return shortened
}

// warnCutLines names the lines from first on that readLines cut at the end, and reports
// whether there are any.
func (s *Service) warnCutLines(lines []string, first, column int, warnings *warningSet) bool {
	column = max(column, 1)
	longest := 0
	var cut []string
	for i, line := range lines {
		length := utf8.RuneCountInString(line)
		longest = max(longest, length)
		if length-column >= s.lineLimit() {
			cut = append(cut, fmt.Sprint(first+i))
		}
	}
	if column > max(longest, 1) {
		warnings.add(warnLinesShortened, fmt.Sprintf("start_column %d is after the end of every line that was read. The longest has %d characters.", column, longest))
	}
	if len(cut) == 0 {
		return false
	}
	named := strings.Join(cut[:min(len(cut), maxNamedFiles)], ", ")
	if more := len(cut) - maxNamedFiles; more > 0 {
		named += fmt.Sprintf(" and %d more", more)
	}
	warnings.add(warnLinesShortened, fmt.Sprintf(
		"Lines were cut after %d characters: %s. To read on in one of them, read the file with start_line and end_line set to its number, and start_column %d.",
		s.lineLimit(), named, column+s.lineLimit()))
	return true
}

// cutLinesHint is for a read that is truncated only because lines were cut.
const cutLinesHint = "All lines are here, but some were cut. The warning LINES_SHORTENED says how to read the rest of them."

// fitLines returns which of the lines fit into a reply, as the range from start to
// before end: those closest to anchor, which is always one of them.
func (s *Service) fitLines(lines []string, anchor int) (start, end int) {
	const numberSize = 25 // and the line break
	left := s.fileLimit() - replySize(lines[anchor]) - numberSize
	start, end = anchor, anchor+1
	for before, after := true, true; before || after; {
		if before = before && start > 0; before {
			size := replySize(lines[start-1]) + numberSize
			if before = size <= left; before {
				start, left = start-1, left-size
			}
		}
		if after = after && end < len(lines); after {
			size := replySize(lines[end]) + numberSize
			if after = size <= left; after {
				end, left = end+1, left-size
			}
		}
	}
	return start, end
}

// textBudget is what is left for the source text of a reply.
type textBudget struct{ left, omitted int }

// textBudgetFor leaves room for the rest of the reply, which is without texts, and for
// warnings.
func (s *Service) textBudgetFor(rest ...any) textBudget {
	const warnings = 10_000
	return textBudget{left: s.cfg.MaxReplyBytes - warnings - replySize(rest)}
}

// withoutTexts returns what a reply has of results besides their texts.
func withoutTexts(results []Result, project string, compact bool) []Result {
	rest := slices.Clone(results)
	for i := range rest {
		rest[i].Snippet = nil
		if c := rest[i].Context; c != nil {
			rest[i].Context = &ResultContext{StartLine: c.StartLine, EndLine: c.EndLine}
		}
	}
	if compact {
		compactResults(project, rest)
	}
	return rest
}

func (b *textBudget) fits(text string) bool {
	size := replySize(text)
	if size > b.left {
		b.omitted++
		return false
	}
	b.left -= size
	return true
}

// warnTextOmitted says how to get the texts that did not fit. fields make a reply smaller.
func (s *Service) warnTextOmitted(warnings *warningSet, budget textBudget, fields string) {
	if budget.omitted > 0 {
		warnings.add(warnReplyLimited, fmt.Sprintf(
			"Left out the text of snippets or file context, because the reply would be too large: %d. The results are complete, with their lines. Read those lines, or repeat the call without cursor and with a smaller %s.",
			budget.omitted, fields))
	}
}

// limitResults leaves out texts that do not fit, snippets last. others are the fields of the
// reply that can be long too, such as the query and the cursor.
func (s *Service) limitResults(results []Result, project string, compact bool, warnings *warningSet, others ...any) {
	budget := s.textBudgetFor(withoutTexts(results, project, compact), others)
	for i := range results {
		if r := &results[i]; r.Snippet != nil && !budget.fits(*r.Snippet) {
			r.Snippet = nil
		}
	}
	for i := range results {
		if r := &results[i]; r.Context != nil && !budget.fits(r.Context.Content) {
			r.Context = nil
		}
	}
	s.warnTextOmitted(warnings, budget, "page_size")
}

// limitSymbols does the same for a symbol list.
func (s *Service) limitSymbols(symbols []SymbolItem, others ...any) textBudget {
	rest := slices.Clone(symbols)
	for i := range rest {
		rest[i].Snippet = nil
	}
	budget := s.textBudgetFor(rest, others)
	for i := range symbols {
		if item := &symbols[i]; item.Snippet != nil && !budget.fits(*item.Snippet) {
			item.Snippet = nil
		}
	}
	return budget
}

// limitReadResults does the same for hits with their source. The search has limited
// the snippets.
func (s *Service) limitReadResults(results []SearchAndReadResult, project string, compact bool, warnings *warningSet, others ...any) {
	rest := slices.Clone(results)
	for i := range rest {
		rest[i].Snippet, rest[i].Content = nil, ""
	}
	if compact {
		compactReadResults(project, rest)
	}
	budget := s.textBudgetFor(rest, others)
	for i := range results {
		if r := &results[i]; r.Snippet != nil && !budget.fits(*r.Snippet) {
			r.Snippet = nil
		}
	}
	for i := range results {
		first := results[i]
		if first.Content == "" || budget.fits(first.Content) {
			continue
		}
		for j := range results { // those that refer to its content too
			r := &results[j]
			if j == i || r.Project == first.Project && r.FilePath == first.FilePath && r.SameContentAsLine == first.LineNumber {
				r.Content, r.StartLine, r.EndLine, r.SameContentAsLine = "", 0, 0, 0
			}
		}
	}
	s.warnTextOmitted(warnings, budget, "max_results, lines_before or lines_after")
}

// limitFound does the same for find, whose definitions and references were searched, and
// limited, on their own.
func (s *Service) limitFound(definition *SearchAndReadResult, others []DefinitionLocation, references []Result, project string, compact bool, warnings *warningSet, fields ...any) {
	rest := []any{fields, withoutTexts(references, project, compact)}
	if definition != nil {
		d := *definition
		d.Snippet, d.Content = nil, ""
		rest = append(rest, d)
	}
	for _, other := range others {
		other.Snippet = nil
		rest = append(rest, other)
	}
	budget := s.textBudgetFor(rest)
	keep := func(text *string) *string {
		if text != nil && !budget.fits(*text) {
			return nil
		}
		return text
	}
	if definition != nil {
		definition.Snippet = keep(definition.Snippet)
	}
	for i := range references {
		references[i].Snippet = keep(references[i].Snippet)
	}
	if definition != nil && definition.Content != "" && !budget.fits(definition.Content) {
		definition.Content, definition.StartLine, definition.EndLine = "", 0, 0
	}
	for i := range others {
		others[i].Snippet = keep(others[i].Snippet)
	}
	for i := range references {
		if r := &references[i]; r.Context != nil && !budget.fits(r.Context.Content) {
			r.Context = nil
		}
	}
	s.warnTextOmitted(warnings, budget, "page_size or context_budget")
}

// replyLimitMiddleware refuses replies that are still larger than limit, because a client can
// close the connection when it gets one. It returns an error that says what to do. It must
// run first, so that it sees what the others answer.
func replyLimitMiddleware(limit int) mcp.Middleware {
	limit = cmp.Or(limit, config.Default().MaxReplyBytes)
	const envelope = 200 // JSON-RPC around the result
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if err != nil {
				size := len(mustMarshal(err.Error()))
				var coded *jsonrpc.Error // can have more in its data
				if errors.As(err, &coded) {
					size = max(size, len(mustMarshal(coded)))
				}
				if size += envelope; size > limit {
					return nil, fmt.Errorf("%s: the call failed, and the text of its error has %d bytes, so it was not sent. Check for a value that is far too long", codeReplyTooLarge, size)
				}
				return result, err
			}
			call, isCall := result.(*mcp.CallToolResult)
			_, isResource := result.(*mcp.ReadResourceResult)
			if !isCall && !isResource || isCall && call == nil {
				return result, nil
			}
			data, err := json.Marshal(result)
			if err != nil {
				return nil, err
			}
			size := len(data) + envelope
			if size <= limit {
				return result, nil
			}
			body := ToolErrorBody{
				ErrorCode:  codeReplyTooLarge,
				Message:    fmt.Sprintf("The reply has %d bytes, more than the limit of %d, so it was not sent.", size, limit),
				Suggestion: "Ask for less at once, such as a smaller page_size without cursor, a part of the file, or a narrower path. The user can raise the limit with OPENGROK_MCP_MAX_REPLY_BYTES.",
			}
			if isResource {
				return nil, fmt.Errorf("%s: %s", body.ErrorCode, toolErrorText(body))
			}
			if call.IsError {
				body.Message = fmt.Sprintf("The call failed, and its error has %d bytes, more than the limit of %d, so it was not sent.", size, limit)
				body.Suggestion = "Check the arguments for a value that is far too long."
			}
			return structuredToolErrorBodyResult(body)
		}
	}
}
