// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestFileHistory(t *testing.T) {
	backend := &fakeBackend{}
	for range historyPageSize + 2 {
		backend.history = append(backend.history, opengrok.HistoryEntry{
			Revision: "r", Date: 1767261600000, Author: "Ada Example <ada@example.com>",
			Message: "Use a<b> and @tag\n\nCo-Authored-By: Bo <bo@example.com>\n",
		})
	}
	backend.history[1].Message = strings.Repeat("ž", maxCommitMessageLength+1)
	service := NewService(testConfig(), backend)

	first, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	want := HistoryItem{"r", "2026-01-01T10:00:00Z", "Ada Example", "Use a<b> and @tag\n\nCo-Authored-By: Bo"}
	if len(first.Commits) != historyPageSize || first.Commits[0] != want || first.TotalHits != historyPageSize+2 {
		t.Errorf("first page = %+v", first)
	}
	if n := utf8.RuneCountInString(first.Commits[1].Message); n != maxCommitMessageLength+1 || len(first.Warnings) != 1 || first.Warnings[0].Code != warnMessagesShortened {
		t.Errorf("long message has %d characters, warnings = %+v", n, first.Warnings)
	}

	second, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go", Cursor: first.NextCursor})
	if err != nil || len(second.Commits) != 2 || second.NextCursor != nil {
		t.Errorf("second page = %+v, %v", second, err)
	}
	if _, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "b.go", Cursor: first.NextCursor}); !IsCode(err, codeInvalidCursor) {
		t.Errorf("error = %v, want %s", err, codeInvalidCursor)
	}

	for _, path := range []string{"", "/", "."} {
		output, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: path})
		if err != nil || output.FilePath != "" || len(output.Commits) != historyPageSize {
			t.Errorf("history of %q = %+v, %v, want the project's", path, output, err)
		}
	}

	backend.history = nil
	empty, err := service.GetFileHistory(context.Background(), FileHistoryInput{FilePath: "a.go"})
	if err != nil || len(empty.Commits) != 0 || len(empty.Warnings) != 1 || empty.Warnings[0].Code != warnNoHistory {
		t.Errorf("no history = %+v, %v", empty, err)
	}
}

func TestAuthorName(t *testing.T) {
	for author, want := range map[string]string{
		"Ada Example <ada@example.com>": "Ada Example",
		"<ada@example.com>":             "ada",
		"ada@example.com":               "ada",
		"Ada Example (ada@example.com)": "Ada Example",
		"Ada Example ada@example.com":   "Ada Example",
		"Ada @ Home":                    "Ada @ Home",
		"ada":                           "ada",
		"":                              "",
	} {
		if got := authorName(author); got != want {
			t.Errorf("authorName(%q) = %q, want %q", author, got, want)
		}
	}
}
