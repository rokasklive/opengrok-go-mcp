// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
)

func (s *Service) GetFileContext(ctx context.Context, input FileContextInput) (FileContextOutput, error) {
	projects, err := s.resolveProjects(input.Project, nil, false)
	if err != nil {
		return FileContextOutput{}, err
	}

	if err := validateLineRange(input); err != nil {
		return FileContextOutput{}, err
	}

	budget, err := s.resolveBudgetTier(input.ContextBudget)
	if err != nil {
		return FileContextOutput{}, err
	}
	if input.Before == 0 {
		input.Before = budget.ContextBefore
	}
	if input.After == 0 {
		input.After = budget.ContextAfter
	}

	if value := cursorValue(input.Cursor); value != "" { // before anything is read from the wrong server
		if _, err := cursor.DecodeFile(s.cursorScope, value); err != nil {
			return FileContextOutput{}, invalidCursorError()
		}
	}

	contentCtx := ctx
	if input.IncludeAnnotations {
		// Blame is matched by line number, so older content would get wrong authors.
		contentCtx = withFreshContent(ctx)
	}
	content, err := s.readFile(contentCtx, projects[0], input.FilePath)
	if err != nil {
		return FileContextOutput{}, s.fileError(ctx, projects[0], input.FilePath, err)
	}

	read := s.pagedFileContext
	if input.LineNumber > 0 {
		read = s.windowedFileContext
	}
	limits := newWarningSet()
	output, err := read(projects[0], content, input, limits)
	if err == nil && input.IncludeAnnotations {
		output.AnnotationsAvailable = new(bool)
		if output.EndLine > 0 {
			s.annotate(ctx, &output)
		}
		if ctx.Err() != nil {
			return FileContextOutput{}, fmt.Errorf("file context: %w", ctx.Err())
		}
	}
	if err == nil && output.EndLine > 0 && (input.LineNumbers == nil || *input.LineNumbers) {
		output.Content = numberLines(output.Content, output.StartLine, output.EndLine)
	}
	if err != nil {
		return output, err
	}
	warnings := newWarningSet()
	if cursorValue(input.Cursor) == "" {
		// Only after a read that worked, so that an expired login is not sent three times.
		s.warnOldCopy(ctx, warnings, projects)
	}
	warnings.merge(output.WarningFields)
	warnings.items = append(warnings.items, limits.items...)
	output.WarningFields = s.warningFields(warnings)
	return output, nil
}

func validateLineRange(input FileContextInput) error {
	if cursorValue(input.Cursor) != "" {
		input.StartLine = 0 // the cursor has the next line
	}
	message := ""
	switch {
	case input.StartColumn < 0:
		message = "Use a start_column of 1 or more. It counts characters from the start of a line."
	case input.StartLine == 0 && input.EndLine == 0:
	case input.LineNumber > 0:
		message = "Use line_number with before and after, or start_line and end_line, but not both."
	case input.StartLine < 0 || input.EndLine < 0:
		message = "Use start_line and end_line of 1 or more. Lines cannot be counted from the end; total_lines of any read says how many there are."
	case input.EndLine > 0 && input.EndLine < input.StartLine:
		message = fmt.Sprintf("Use an end_line (%d) that is not before start_line (%d). It is a line number, not a count.", input.EndLine, input.StartLine)
	}
	if message == "" {
		return nil
	}
	return &Error{Code: codeInvalidLineRange, Message: message}
}

// numberLines starts each of the lines from start to end with its number, as in
// "12|text". Removing everything up to the first | restores the content.
func numberLines(content string, start, end int) string {
	var b strings.Builder
	for n, line := range strings.SplitAfter(content, "\n") {
		if start+n <= end { // not after the newline that ends the file
			b.WriteString(strconv.Itoa(start + n))
			b.WriteByte('|')
		}
		b.WriteString(line)
	}
	return b.String()
}

func (s *Service) windowedFileContext(project string, content string, input FileContextInput, limits *warningSet) (FileContextOutput, error) {
	lines, selectedLine, startLine, endLine, capped := fileContextLines(content, input)
	totalLines := len(lines)
	selectedContent := ""
	fileLinks := s.links.File(project, input.FilePath, selectedLine)
	var hint *string
	if capped {
		hintText := fmt.Sprintf(
			"Window capped at %d lines, showing %d–%d of %d. Request another window (a different line_number) to see lines outside it.",
			maxContextWindowLines, startLine, endLine, totalLines,
		)
		hint = &hintText
	}
	if totalLines > 0 {
		window := s.readLines(lines[startLine-1:endLine], input.StartColumn)
		from, to := s.fitLines(window, min(max(selectedLine, startLine), endLine)-startLine)
		if to-from < len(window) {
			startLine, endLine, capped = startLine+from, startLine+to-1, true
			hintText := fmt.Sprintf("Showing lines %d–%d of %d, because the reply would be too large with more. Request another window (a different line_number) to see lines outside it.", startLine, endLine, totalLines)
			hint = &hintText
			limits.add(warnReplyLimited, hintText)
		}
		selectedContent = strings.Join(window[from:to], "\n")
		if s.warnCutLines(lines[startLine-1:endLine], startLine, input.StartColumn, limits) && !capped {
			text := cutLinesHint
			capped, hint = true, &text
		}
	}
	output := FileContextOutput{
		Project:     project,
		FilePath:    input.FilePath,
		LineNumber:  selectedLine,
		StartLine:   startLine,
		EndLine:     endLine,
		TotalLines:  totalLines,
		Truncated:   capped,
		Hint:        hint,
		Content:     selectedContent,
		DisplayURL:  fileLinks.DisplayURL,
		RawURL:      fileLinks.RawURL,
		Citation:    s.sourceCitation(displayTitle(input.FilePath, selectedLine), fileLinks.DisplayURL, selectedLine),
		ResourceURI: fileLinks.ResourceURI,
	}
	if !s.includeLinks(input.IncludeLinks) {
		output.DisplayURL = ""
		output.RawURL = nil
	}
	return output, nil
}

func (s *Service) pagedFileContext(project string, content string, input FileContextInput, limits *warningSet) (FileContextOutput, error) {
	startLine, lastLine := max(input.StartLine, 1), input.EndLine

	if input.Cursor != nil && *input.Cursor != "" {
		state, err := cursor.DecodeFile(s.cursorScope, *input.Cursor)
		if err != nil {
			return FileContextOutput{}, invalidCursorError()
		}
		if state.Project != project || state.FilePath != input.FilePath || input.EndLine > 0 && input.EndLine != state.EndLine {
			return FileContextOutput{}, invalidCursorError()
		}
		startLine, lastLine = state.StartLine, state.EndLine
	}

	lines := fileLines(content)
	totalLines := len(lines)

	if totalLines == 0 && input.StartLine > 1 {
		return FileContextOutput{}, &Error{Code: codeInvalidLineRange, Message: "Use no start_line: the file is empty."}
	}
	if totalLines == 0 {
		return FileContextOutput{
			Project:     project,
			FilePath:    input.FilePath,
			TotalLines:  0,
			Content:     "",
			ResourceURI: s.links.File(project, input.FilePath, 0).ResourceURI,
		}, nil
	}

	if startLine > totalLines {
		// Without end_line, a cursor after the end of a file that got shorter returns its last line.
		if cursorValue(input.Cursor) == "" || lastLine > 0 {
			return FileContextOutput{}, &Error{
				Code:    codeInvalidLineRange,
				Message: fmt.Sprintf("Use a start_line up to %d, the last line of the file. %d is after it.", totalLines, startLine),
			}
		}
		startLine = totalLines
	}
	rangeEnd := lastLine // 0 without end_line
	if lastLine == 0 || lastLine > totalLines {
		lastLine = totalLines
	}

	endLine := min(startLine+filePageSize-1, lastLine)

	page := s.readLines(lines[startLine-1:endLine], input.StartColumn)
	if _, n := s.fitLines(page, 0); n < len(page) {
		page, endLine = page[:n], startLine+n-1
		limits.add(warnReplyLimited, fmt.Sprintf("This page ends at line %d, because the reply would be too large with more. Pass next_cursor to read on.", endLine))
	}
	selectedContent := strings.Join(page, "\n")
	if startLine == 1 && endLine == totalLines && strings.HasSuffix(content, "\n") {
		selectedContent += "\n"
	}

	moreLines := endLine < lastLine
	linesCut := s.warnCutLines(lines[startLine-1:endLine], startLine, input.StartColumn, limits)

	citedLine := 0
	if input.StartLine > 0 {
		citedLine = startLine
	}
	fileLinks := s.links.File(project, input.FilePath, citedLine)

	var nextCursor *string
	var hint *string
	if moreLines {
		encoded, err := cursor.EncodeFile(s.cursorScope, cursor.FileState{
			Project:   project,
			FilePath:  input.FilePath,
			StartLine: endLine + 1,
			EndLine:   rangeEnd,
			PageSize:  filePageSize,
		})
		if err != nil {
			return FileContextOutput{}, fmt.Errorf("file cursor: %w", err)
		}
		nextCursor = &encoded
		hintText := fmt.Sprintf("File has %d lines, showing %d–%d. Pass next_cursor to read the next section.", totalLines, startLine, endLine)
		if lastLine < totalLines {
			hintText = fmt.Sprintf("Showing lines %d–%d of the range up to %d. Pass next_cursor to read the rest of it.", startLine, endLine, lastLine)
		}
		hint = &hintText
	} else if linesCut {
		text := cutLinesHint
		hint = &text
	}

	output := FileContextOutput{
		Project:     project,
		FilePath:    input.FilePath,
		LineNumber:  0,
		StartLine:   startLine,
		EndLine:     endLine,
		TotalLines:  totalLines,
		Truncated:   moreLines || linesCut,
		Content:     selectedContent,
		DisplayURL:  fileLinks.DisplayURL,
		RawURL:      fileLinks.RawURL,
		Citation:    s.sourceCitation(displayTitle(input.FilePath, citedLine), fileLinks.DisplayURL, citedLine),
		NextCursor:  nextCursor,
		Hint:        hint,
		ResourceURI: fileLinks.ResourceURI,
	}
	if !s.includeLinks(input.IncludeLinks) {
		output.DisplayURL = ""
		output.RawURL = nil
	}
	return output, nil
}

// fileContextLines returns the lines of the file, and which of them a window shows.
func fileContextLines(content string, input FileContextInput) (lines []string, selectedLine, startLine, endLine int, capped bool) {
	lines = fileLines(content)
	totalLines := len(lines)
	if totalLines == 0 {
		return lines, 0, 0, 0, false
	}

	before := contextWindow(input.Before, defaultBefore)
	after := contextWindow(input.After, defaultAfter)
	selectedLine = min(input.LineNumber, totalLines)
	// The window is anchored on the requested line, so a line_number past EOF
	// yields only the clamped last line rather than a window before it.
	startLine, endLine, capped = windowBounds(totalLines, input.LineNumber, before, after)

	return lines, selectedLine, startLine, endLine, capped
}

// maxContextWindowLines bounds every line_number-centred window — the same
// size as one page of a paged file read — so before/after cannot pull a whole
// large file into a single response.
const maxContextWindowLines = filePageSize

// windowBounds returns the 1-based inclusive line range spanning before/after
// lines around anchor (>= 1, possibly past EOF), clipped to the file and
// capped at maxContextWindowLines lines. When the cap bites, the smaller side
// keeps its full span and the larger side gets the rest. capped reports
// whether the cap withheld lines the requested span would have included.
func windowBounds(totalLines int, anchor int, before int, after int) (int, int, bool) {
	before, after = max(before, 0), max(after, 0)
	start := min(max(1, anchor-before), totalLines)
	end := max(anchor+min(after, totalLines-anchor), start)
	if end-start+1 <= maxContextWindowLines {
		return start, end, false
	}
	if anchor > end {
		// Anchor past EOF: keep the lines nearest to it.
		return end - maxContextWindowLines + 1, end, true
	}

	spanBefore, spanAfter := anchor-start, end-anchor
	budget := maxContextWindowLines - 1
	half := budget / 2
	switch {
	case spanBefore <= half:
		spanAfter = budget - spanBefore
	case spanAfter <= budget-half:
		spanBefore = budget - spanAfter
	default:
		spanBefore, spanAfter = half, budget-half
	}

	return anchor - spanBefore, anchor + spanAfter, true
}

func contextWindow(value int, defaultValue int) int {
	if value < 0 {
		return 0
	}
	if value == 0 {
		return defaultValue
	}

	return value
}

// extractCappedWindow extracts a window for an indexed line. An absent anchor
// yields an empty window. The boolean reports a cap on a valid window. match is the
// text of the line that must be in it.
func (s *Service) extractCappedWindow(content string, lineNumber, before, after int, match lineMatch, warnings *warningSet) (ResultContext, bool) {
	lines := fileLines(content)
	totalLines := len(lines)
	if lineNumber <= 0 || lineNumber > totalLines {
		return ResultContext{}, false
	}
	startLine, endLine, capped := windowBounds(totalLines, lineNumber, before, after)
	return ResultContext{
		Content:   s.sourceWindow(lines, startLine, endLine, map[int]lineMatch{lineNumber: match}, warnings),
		StartLine: startLine,
		EndLine:   endLine,
	}, capped
}

func fileLines(content string) []string {
	if content == "" {
		return []string{}
	}

	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") {
		return lines[:len(lines)-1]
	}

	return lines
}
