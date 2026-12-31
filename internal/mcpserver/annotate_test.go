// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/cache"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func annotatedBackend() *fakeBackend {
	line := func(revision, author string) opengrok.AnnotatedLine {
		return opengrok.AnnotatedLine{Revision: revision, Author: author, Description: "changeset: " + revision +
			"\nsummary: Change " + revision + "\n\nMore text.\nuser: " + author + " <x@example.com>\ndate: Thu Jan 01 10:00:00 UTC 2026"}
	}
	a, b := line("a", "Ada"), line("b", "bo@example.com")
	return &fakeBackend{fileContent: "1\n2\n3\n4\n5\n6\n", annotation: []opengrok.AnnotatedLine{a, a, b, a, a, b}}
}

func TestFileAnnotations(t *testing.T) {
	a := LineAnnotation{Revision: "a", Author: "Ada", Date: "2026-01-01", Summary: "Change a"}
	b := LineAnnotation{Revision: "b", Author: "bo", Date: "2026-01-01", Summary: "Change b"}
	with := func(x LineAnnotation, lines string) LineAnnotation { x.Lines = lines; return x }

	tests := []struct {
		name  string
		input FileContextInput
		want  []LineAnnotation
	}{
		{"file", FileContextInput{IncludeAnnotations: true}, []LineAnnotation{with(a, "1-2,4-5"), with(b, "3,6")}},
		{"window", FileContextInput{IncludeAnnotations: true, LineNumber: 3, Before: -1, After: 1}, []LineAnnotation{with(b, "3"), with(a, "4")}},
		{"not requested", FileContextInput{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.FilePath = "a.go"
			output, err := NewService(testConfig(), annotatedBackend()).GetFileContext(context.Background(), tt.input)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(output.Annotations, tt.want) || (output.AnnotationsAvailable != nil) != tt.input.IncludeAnnotations || tt.want != nil && !*output.AnnotationsAvailable || len(output.Warnings) != 0 {
				t.Errorf("annotations = %+v, available = %v, warnings = %+v, want %+v", output.Annotations, output.AnnotationsAvailable, output.Warnings, tt.want)
			}
			if data, _ := json.Marshal(output); strings.Contains(string(data), "@") {
				t.Errorf("output has an email address: %s", data)
			}
		})
	}
}

func TestFileAnnotationsUnavailable(t *testing.T) {
	tests := map[string]*fakeBackend{
		"error":     {annotationErr: errors.New("down")},
		"no blame":  {},
		"too short": {annotation: []opengrok.AnnotatedLine{{Revision: "a"}}},
		"slow":      {annotationBlock: true},
	}
	for name, backend := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				backend.fileContent = "1\n2\n3\n"
				start := time.Now()
				output, err := NewService(testConfig(), backend).GetFileContext(context.Background(),
					FileContextInput{FilePath: "a.go", LineNumber: 2, Before: -1, IncludeAnnotations: true})
				if err != nil {
					t.Fatal(err)
				}
				if output.Content == "" || *output.AnnotationsAvailable || len(output.Warnings) != 1 || output.Warnings[0].Code != warnNoAnnotations {
					t.Errorf("output = %+v, want content and a warning", output)
				}
				if elapsed := time.Since(start); elapsed > annotationTimeout {
					t.Errorf("took %s, want at most %s", elapsed, annotationTimeout)
				}
			})
		})
	}
}

func TestFileAnnotationsPartial(t *testing.T) {
	backend := annotatedBackend()
	backend.annotation = backend.annotation[:4]
	output, err := NewService(testConfig(), backend).GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", IncludeAnnotations: true})
	if err != nil {
		t.Fatal(err)
	}
	if !*output.AnnotationsAvailable || len(output.Annotations) != 2 || len(output.Warnings) != 1 || !strings.Contains(output.Warnings[0].Message, "up to line 4") {
		t.Errorf("annotations = %+v, warnings = %+v", output.Annotations, output.Warnings)
	}
}

// Blame is matched by line number, so it needs the current content.
func TestFileAnnotationsSkipCachedContent(t *testing.T) {
	fake := annotatedBackend()
	service := NewService(testConfig(), NewCachingBackend(fake, cache.New(time.Minute), 10))
	read := func(annotations bool) string {
		t.Helper()
		output, err := service.GetFileContext(context.Background(), FileContextInput{FilePath: "a.go", IncludeAnnotations: annotations})
		if err != nil {
			t.Fatal(err)
		}
		return output.Content
	}
	read(false)
	fake.fileContent = "new\n" + fake.fileContent
	if got := read(false); strings.HasPrefix(got, "1|new") {
		t.Fatal("content was not cached")
	}
	if got := read(true); !strings.HasPrefix(got, "1|new") {
		t.Errorf("content with annotations = %q, want the current one", got)
	}
	if got := read(false); !strings.HasPrefix(got, "1|new") {
		t.Errorf("content after it = %q, want the refreshed one", got)
	}
}

func TestWithoutEmails(t *testing.T) {
	for text, want := range map[string]string{
		"Fix\n\nCo-Authored-By: Ada <ada@example.com>\nReviewed-by: Bo bo@example.com": "Fix\n\nCo-Authored-By: Ada\nReviewed-by: Bo",
		"Signed-off-by: ada@example.com":                                               "Signed-off-by:",
		"changeset: 1\nuser: Ada (ada@example.com)\ndate: x":                           "changeset: 1\nuser: Ada\ndate: x",
		"Clone git@example.com:a/b.git":                                                "Clone git@example.com:a/b.git",
		"Use lodash@4.17.21, fixed by me":                                              "Use lodash@4.17.21, fixed by me",
	} {
		if got := withoutEmails(text); got != want {
			t.Errorf("withoutEmails(%q) = %q, want %q", text, got, want)
		}
	}
}
