// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/links"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	historyPageSize    = 10
	historyPageSizeMax = 100
	// maxCommitMessageLength caps each commit message, in characters.
	maxCommitMessageLength = 500
)

type FileHistoryInput struct {
	Project  string  `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	FilePath string  `json:"file_path,omitempty" jsonschema:"path of a file or directory; omit for the whole project"`
	PageSize int     `json:"page_size,omitempty" jsonschema:"maximum commits per page; default 10, maximum 100"`
	Cursor   *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
}

type HistoryItem struct {
	Revision string `json:"revision"`
	Date     string `json:"date"`
	Author   string `json:"author"`
	Message  string `json:"message"`
	// URL shows what the commit changed in the file, or for the first commit the file
	// itself. It is empty for a directory, because OpenGrok has no page for a commit.
	URL string `json:"url,omitempty"`
}

type FileHistoryOutput struct {
	Project  string        `json:"project"`
	FilePath string        `json:"file_path"`
	Commits  []HistoryItem `json:"commits"`
	Pagination
	WarningFields
}

// GetFileHistory lists the commits that changed a file, a directory or, without
// a path, the project.
func (s *Service) GetFileHistory(ctx context.Context, input FileHistoryInput) (FileHistoryOutput, error) {
	projects, err := s.resolveProjects(input.Project, nil, false)
	if err != nil {
		return FileHistoryOutput{}, err
	}
	project := projects[0]
	filePath := strings.Trim(input.FilePath, "/")
	if filePath == "." {
		filePath = ""
	}
	cursorKey := "history:" + filePath
	offset, pageSize, err := pageOf(input.Cursor, project, cursorKey, input.PageSize, historyPageSize, historyPageSizeMax)
	if err != nil {
		return FileHistoryOutput{}, err
	}

	// One more commit than the page has, for the link to the change of the last one.
	history, err := s.backend.History(ctx, project, filePath, offset, pageSize+1)
	if err != nil {
		return FileHistoryOutput{}, mapFileContentError(err)
	}
	entries := history.Entries
	page := entries[:min(len(entries), pageSize)]
	isFile := false
	if filePath != "" && len(page) > 0 {
		// The history does not tell a file from a directory, which has no content.
		// The commits are returned without links if the read fails or takes too long.
		readCtx, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), annotationTimeout)
		_, err := s.backend.FileContent(readCtx, project, filePath)
		cancel()
		isFile = err == nil
	}

	commits := make([]HistoryItem, 0, len(page))
	shortened := 0
	for i, entry := range page {
		message, cut := shorten(strings.TrimSpace(withoutEmails(entry.Message)), maxCommitMessageLength)
		if cut {
			shortened++
		}
		link := ""
		switch {
		case !isFile:
		case i+1 < len(entries):
			link = s.links.Diff(project, filePath, entries[i+1].Revision, entry.Revision)
		default:
			link = links.AtRevision(s.links.File(project, filePath, 0).DisplayURL, entry.Revision)
		}
		commits = append(commits, HistoryItem{
			Revision: entry.Revision,
			Date:     time.UnixMilli(entry.Date).UTC().Format(time.RFC3339),
			Author:   authorName(entry.Author),
			Message:  message,
			URL:      link,
		})
	}
	total := max(history.Total, offset+len(entries))
	var nextCursor *string
	if len(commits) > 0 {
		if nextCursor, err = nextPage(project, cursorKey, offset+len(commits), pageSize, total); err != nil {
			return FileHistoryOutput{}, err
		}
	}

	warnings := newWarningSet()
	if len(commits) == 0 {
		warnings.add(warnNoHistory, "OpenGrok has no history for this path. The project may not be under version control, or its history is not indexed.")
	}
	if shortened > 0 {
		warnings.add(warnMessagesShortened, fmt.Sprintf(
			"%d of the commit messages on this page were cut at %d characters and end with an ellipsis. For the full text, search for words of the message with mode=history, which returns up to %d characters.", shortened, maxCommitMessageLength, maxCommitSnippetLength))
	}
	return FileHistoryOutput{
		Project:       project,
		FilePath:      filePath,
		Commits:       commits,
		Pagination:    newPagination(offset, pageSize, total, len(commits), nextCursor),
		WarningFields: s.warningFields(warnings),
	}, nil
}

// maxCommitSnippetLength caps a commit in a search result, in characters. It is
// larger than in file history because the words that matched can be anywhere.
const maxCommitSnippetLength = 2000

var (
	// commitHead starts a commit in a search result, as in
	// "a95706f Wed Apr 22 17:24:39 UTC 2026 Ada <ada@example.com> message".
	commitHead = regexp.MustCompile(`^\S+ [A-Z][a-z]{2} [A-Z][a-z]{2} \d{2} \d{2}:\d{2}:\d{2} \S+ \d{4} `)
	histField  = regexp.MustCompile(`(?:^|[\s(])[+\-!(]*hist:`)
	// bareAuthor is an author that is only an address, sometimes twice.
	bareAuthor = regexp.MustCompile(`^<?([^\s@<>]+)@[^\s@<>]+>?(?: <[^\s<>]+@[^\s<>]+>)?`)
	// authorAddress is the address after the name of the author. OpenGrok does not
	// say where the name ends, so without an address there, this can take one from the
	// first words of the message. No name has a colon, as in "fix: a@example.com".
	authorAddress = regexp.MustCompile(`^([^@:]{1,100}?)\s+[(<]?[^\s()<>]+@[^\s()<>]+[)>]?`)
	// OpenGrok sends these commits as one line, so a trailer can be in the middle.
	inlineTrailer = regexp.MustCompile(`(?i)(\b[a-z-]+-by:(?: [^\s@<>()]+){0,5}?) [(<]?([^\s()<>@]+)@[^\s()<>]+[)>]?`)
)

// isCommit tells whether the snippet of a hit without a line is a commit. OpenGrok
// returns one for mode=history, and for hist: in a full_text query. In other searches
// the same text is a line of a file, such as a log.
func isCommit(req searchRequest, snippet *string) bool {
	if snippet == nil || req.mode == string(opengrok.ModeHistory) {
		return snippet != nil
	}
	return histField.MatchString(req.query) && commitHead.MatchString(*snippet)
}

// commitSnippet removes the email addresses of authors and shortens the message.
func commitSnippet(text string) (string, bool) {
	head := commitHead.FindString(text)
	rest := text[len(head):]
	if bareAuthor.MatchString(rest) {
		rest = bareAuthor.ReplaceAllString(rest, "$1")
	} else {
		rest = authorAddress.ReplaceAllString(rest, "$1")
	}
	rest = inlineTrailer.ReplaceAllString(withoutEmails(rest), "$1")
	return shorten(strings.TrimSpace(head+rest), maxCommitSnippetLength)
}

// linkCommit makes the links of a commit in a search show its file as the commit left
// it, not the current one.
func linkCommit(result *Result) {
	revision, _, _ := strings.Cut(*result.Snippet, " ")
	if result.Citation.URL == "" || !commitHead.MatchString(*result.Snippet) {
		return
	}
	result.Citation = citation(result.Citation.Title, links.AtRevision(result.Citation.URL, revision), 0)
	if result.DisplayURL != "" {
		result.DisplayURL = result.Citation.URL
	}
	if result.RawURL != nil {
		raw := links.AtRevision(*result.RawURL, revision)
		result.RawURL = &raw
	}
}

// cutPage returns where a page ends that has room for limit results, and how many
// results of the window follow. Further files of a commit on the page need no room,
// because groupCommits adds them to the same result.
func cutPage(hits []opengrok.Hit, lines []int, limit int, req searchRequest) (cut, remaining int) {
	if limit <= 0 || len(lines) <= limit {
		return len(lines), 0
	}
	type commit struct{ project, text string }
	seen := map[commit]bool{}
	results := 0
	for i, line := range lines {
		hit := hits[line]
		if hit.LineNumber == 0 && !hit.AttributionUncertain && isCommit(req, hit.Snippet) {
			key := commit{hit.Project, *hit.Snippet}
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		if results == limit {
			cut = i
		}
		results++
	}
	if results <= limit {
		return len(lines), 0
	}
	return cut, results - limit
}

// groupCommits returns one result for each commit on the page. OpenGrok returns one
// for each file that it changed, all with the full message.
func groupCommits(results []Result, req searchRequest) (grouped []Result, shortened int) {
	type commit struct{ project, text string }
	index := map[commit]int{}
	grouped = make([]Result, 0, len(results))
	for _, result := range results {
		if result.LineNumber > 0 || !isCommit(req, result.Snippet) {
			grouped = append(grouped, result)
			continue
		}
		key := commit{result.Project, *result.Snippet}
		if i, ok := index[key]; ok && !result.AttributionUncertain {
			first := &grouped[i]
			if result.FilePath != first.FilePath && !slices.Contains(first.OtherFiles, result.FilePath) {
				first.OtherFiles = append(first.OtherFiles, result.FilePath)
			}
			continue
		}
		linkCommit(&result)
		text, cut := commitSnippet(key.text)
		if cut {
			shortened++
		}
		result.Snippet = &text
		if !result.AttributionUncertain {
			index[key] = len(grouped)
		}
		grouped = append(grouped, result)
	}
	return grouped, shortened
}
