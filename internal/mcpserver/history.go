// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	historyPageSize    = 10
	historyPageSizeMax = 100
	// maxCommitMessageLength caps each commit message, in characters.
	maxCommitMessageLength = 500
)

type FileHistoryInput struct {
	Project  string  `json:"project,omitempty" jsonschema:"optional OpenGrok project override; omit unless the user explicitly names an OpenGrok project"`
	FilePath string  `json:"file_path,omitempty" jsonschema:"optional project-relative path of a file or directory, e.g. a search result's file_path; omit for the whole project"`
	PageSize int     `json:"page_size,omitempty" jsonschema:"optional maximum commits per page, up to 100; default 10"`
	Cursor   *string `json:"cursor,omitempty" jsonschema:"optional pagination cursor from a previous response's next_cursor; repeat file_path"`
}

type HistoryItem struct {
	Revision string `json:"revision"`
	Date     string `json:"date"`
	Author   string `json:"author"`
	Message  string `json:"message"`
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

	history, err := s.backend.History(ctx, project, filePath, offset, pageSize)
	if err != nil {
		return FileHistoryOutput{}, mapFileContentError(err)
	}

	commits := make([]HistoryItem, 0, len(history.Entries))
	shortened := 0
	for _, entry := range history.Entries {
		message, cut := shorten(strings.TrimSpace(withoutEmails(entry.Message)), maxCommitMessageLength)
		if cut {
			shortened++
		}
		commits = append(commits, HistoryItem{
			Revision: entry.Revision,
			Date:     time.UnixMilli(entry.Date).UTC().Format(time.RFC3339),
			Author:   authorName(entry.Author),
			Message:  message,
		})
	}
	total := max(history.Total, offset+len(commits))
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
			"%d of the commit messages on this page were cut at %d characters and end with an ellipsis. For the full text, search for words of the message with mode=history.", shortened, maxCommitMessageLength))
	}
	return FileHistoryOutput{
		Project:       project,
		FilePath:      filePath,
		Commits:       commits,
		Pagination:    newPagination(offset, pageSize, total, len(commits), nextCursor),
		WarningFields: warnings.fields(),
	}, nil
}
