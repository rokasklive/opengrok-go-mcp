// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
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
	// maxCommitFiles caps the files of each commit. A commit can change thousands.
	maxCommitFiles = 10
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
	// Files are the first files that the commit changed, those in the directory first.
	// FilesTotal is their number if some are left out. Both are empty for a file.
	Files      []string `json:"files,omitempty"`
	FilesTotal int      `json:"files_total,omitempty"`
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
	history, err := s.backend.History(ctx, project, filePath, offset, pageSize+1, true)
	withoutFiles := errors.Is(err, opengrok.ErrResponseTooLarge)
	if withoutFiles {
		history, err = s.backend.History(ctx, project, filePath, offset, pageSize+1, false)
	}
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
	shortened, filesCut := 0, 0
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
		var files []string
		filesTotal := 0
		if !isFile {
			files = commitFiles(project, filePath, entry.Files)
		}
		if len(files) > maxCommitFiles {
			filesTotal = len(files)
			files = files[:maxCommitFiles]
			filesCut++
		}
		commits = append(commits, HistoryItem{
			Revision: entry.Revision,
			Date:     time.UnixMilli(entry.Date).UTC().Format(time.RFC3339),
			Author:   authorName(entry.Author),
			Message:  message,
			URL:      link,

			Files:      files,
			FilesTotal: filesTotal,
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
	switch {
	case withoutFiles && !isFile:
		warnings.add(warnCommitFilesOmitted, "The commits have no files, because they changed too many. "+moreCommitFiles+" A smaller page_size can help too.")
	case filesCut > 0:
		warnings.add(warnCommitFilesOmitted, fmt.Sprintf("%d of the commits on this page changed more than %d files: files has the first ones, and files_total says how many there are. ", filesCut, maxCommitFiles)+moreCommitFiles)
	}
	return FileHistoryOutput{
		Project:       project,
		FilePath:      filePath,
		Commits:       commits,
		Pagination:    newPagination(offset, pageSize, total, len(commits), nextCursor),
		WarningFields: s.warningFields(warnings),
	}, nil
}

const moreCommitFiles = "To find others, search for words of the message with mode=history, which can miss some."

// commitFiles returns the files of a commit relative to the project, sorted, those in
// directory first.
func commitFiles(project, directory string, files []string) []string {
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = strings.TrimPrefix(strings.TrimPrefix(file, "/"), project+"/")
	}
	outside := func(file string) int {
		if directory == "" || strings.HasPrefix(file, directory+"/") {
			return 0
		}
		return 1
	}
	slices.SortFunc(paths, func(a, b string) int {
		return cmp.Or(outside(a)-outside(b), strings.Compare(a, b))
	})
	paths = slices.Compact(paths)
	return slices.DeleteFunc(paths, func(file string) bool { return file == "" })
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
	return shorten(commitText(text), maxCommitSnippetLength)
}

// commitText removes the email addresses of authors.
func commitText(text string) string {
	head := commitHead.FindString(text)
	rest := text[len(head):]
	if bareAuthor.MatchString(rest) {
		rest = bareAuthor.ReplaceAllString(rest, "$1")
	} else {
		rest = authorAddress.ReplaceAllString(rest, "$1")
	}
	rest = inlineTrailer.ReplaceAllString(withoutEmails(rest), "$1")
	return strings.TrimSpace(head + rest)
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

var (
	historyWord = regexp.MustCompile(`^\+?[\p{L}\p{N}_*?#.'][\p{L}\p{N}_*?#.',;=-]*$`)
	notInQuery  = regexp.MustCompile(`[^\p{L}\p{N}_*?]+`)
	notInName   = regexp.MustCompile(`[^\p{L}\p{N}_]+`)
	notInWord   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	onePhrase   = regexp.MustCompile(`^"[^"]*"$`)
)

// ignoredWords are those that OpenGrok leaves out of its index of commit messages and
// ignores in a query (HistoryAnalyzer).
var ignoredWords = strings.Fields("a an and are as at be but by for if in into is it no not of on or s such t that the their then there these they this to was will with")

// ignoredWordsWarning names the words of a commit search that OpenGrok ignored. It is
// empty when there are none. A phrase only suffers if it has no other word.
func ignoredWordsWarning(query string) string {
	var ignored []string
	others := false
	for _, word := range strings.Fields(notInQuery.ReplaceAllString(query, " ")) {
		switch lower := strings.ToLower(word); {
		case word == "AND" || word == "OR" || word == "NOT":
		case !slices.Contains(ignoredWords, lower):
			others = true
		case !slices.Contains(ignored, lower):
			ignored = append(ignored, lower)
		}
	}
	if len(ignored) == 0 || others && strings.Contains(query, `"`) {
		return ""
	}
	message := "OpenGrok does not index common words of commit messages, so these were ignored: " + quotedList(ignored) + "."
	if others {
		return message + " The commits may not have them."
	}
	return message + " Nothing can match without another word, also if commits have them."
}

// commitsWithoutAllWords marks the commits that do not have every word of a query.
// OpenGrok looks for the words in the whole history of a file, and then returns each
// commit that has one of them. checked is false if the query has syntax for which the
// words do not tell. omitted is nil if there is nothing to compare.
func commitsWithoutAllWords(query string, hits []opengrok.Hit) (omitted []bool, checked bool) {
	var words []string
	for _, word := range strings.Fields(query) {
		switch {
		case word == "AND" || word == "&&":
			continue
		case word == "OR" || word == "NOT" || !historyWord.MatchString(word):
			return nil, onePhrase.MatchString(query)
		}
		for _, part := range notInQuery.Split(strings.ToLower(word), -1) {
			if part != "" && !slices.Contains(ignoredWords, part) {
				words = append(words, part)
			}
		}
	}
	if len(words) < 2 {
		return nil, true
	}
	omitted = make([]bool, len(hits))
	for i, hit := range hits {
		if hit.Snippet == nil || hit.LineNumber > 0 {
			continue
		}
		// OpenGrok searches the author and date too, but a word that is only in an
		// address would not be in the result.
		text := strings.ToLower(commitText(*hit.Snippet))
		found := append(notInName.Split(text, -1), notInWord.Split(text, -1)...)
		has := func(word string) bool {
			return slices.ContainsFunc(found, func(part string) bool {
				ok, _ := path.Match(word, part)
				return ok
			})
		}
		omitted[i] = slices.ContainsFunc(words, func(word string) bool {
			if has(word) {
				return false
			}
			// Whether max_hits is one word or two depends on the OpenGrok version.
			parts := strings.FieldsFunc(word, func(r rune) bool { return r == '_' })
			return len(parts) < 2 || slices.ContainsFunc(parts, func(part string) bool { return !has(part) })
		})
	}
	return omitted, true
}

// commitsOmittedWarning says how many commits commitsWithoutAllWords left out. It is
// empty when there are none.
func commitsOmittedWarning(hits []opengrok.Hit, omitted []bool, emptyPage bool) string {
	type commit struct{ project, text string }
	commits := map[commit]bool{}
	for i, hit := range hits {
		if omitted[i] {
			commits[commit{hit.Project, *hit.Snippet}] = true
		}
	}
	if len(commits) == 0 {
		return ""
	}
	message := fmt.Sprintf("Left out commits that do not have all words of the query: %d. OpenGrok looks for the words in the whole history of a file, so they can be in different commits. "+
		"total_hits still counts these files. To see the commits, search for one of the words.", len(commits))
	if emptyPage {
		message += " Nothing else matched on this page, so follow next_cursor."
	}
	return message
}

// commitsPerFile is about how many commits OpenGrok returns for a file in a search. It
// does not say when there are more.
const commitsPerFile = 10

// commitsLimitedWarning names the files that reached commitsPerFile. It is empty when
// there are none.
func (s *Service) commitsLimitedWarning(req searchRequest, hits []opengrok.Hit) string {
	counts := map[fileKey]int{}
	var files []string
	for _, hit := range hits {
		if hit.LineNumber > 0 || !isCommit(req, hit.Snippet) {
			continue
		}
		key := fileKey{project: hit.Project, filePath: hit.FilePath}
		if counts[key]++; counts[key] == commitsPerFile {
			files = append(files, hit.FilePath)
		}
	}
	if len(files) == 0 {
		return ""
	}
	message := fmt.Sprintf("OpenGrok returns only about %d commits per file, so other commits of these files that match can be missing: %s.", commitsPerFile, quotedList(files))
	if s.cfg.Capabilities.FileHistory {
		message += " To see all commits, read the history of the file, or of the project if there are several."
	}
	return message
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
	// A page starts before each limit further results. A commit can be on several.
	startPage := func(i int) {
		if results > 0 && results%limit == 0 {
			if cut == 0 {
				cut = i
			}
			clear(seen)
		}
	}
	for i, line := range lines {
		hit := hits[line]
		if hit.LineNumber > 0 || hit.AttributionUncertain || !isCommit(req, hit.Snippet) {
			startPage(i)
			results++
			continue
		}
		key := commit{hit.Project, *hit.Snippet}
		if seen[key] {
			continue
		}
		startPage(i)
		seen[key] = true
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
