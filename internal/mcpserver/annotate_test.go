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
			if !slices.Equal(output.Annotations, tt.want) || output.AnnotationsAvailable != (tt.want != nil) || len(output.Warnings) != 0 {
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
				if output.Content == "" || output.AnnotationsAvailable || len(output.Warnings) != 1 || output.Warnings[0].Code != warnNoAnnotations {
					t.Errorf("output = %+v, want content and a warning", output)
				}
				if elapsed := time.Since(start); elapsed > annotationTimeout {
					t.Errorf("took %s, want at most %s", elapsed, annotationTimeout)
				}
			})
		})
	}
}
