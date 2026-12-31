// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func outlineNames(output FileOutlineOutput) string {
	var names []string
	for _, d := range output.Definitions {
		names = append(names, d.Name)
	}
	return strings.Join(names, " ")
}

func TestFileOutline(t *testing.T) {
	backend := &fakeBackend{definitions: map[string][]opengrok.Definition{
		"platform:src/A.java": {
			{Symbol: "A", Type: "class", Line: 1},
			{Symbol: "run", Type: "method in A", Signature: "(int steps)", Line: 2}, {Symbol: "steps", Type: "argument", Line: 2},
			{Symbol: "stop", Type: "method in A", Signature: "example.A", Line: 3},
		},
		"platform:notes.txt": {},
	}}
	service := NewService(testConfig(), backend)
	get := func(input FileOutlineInput) FileOutlineOutput {
		t.Helper()
		output, err := service.GetFileOutline(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		return output
	}

	for _, tt := range []struct{ path, kind, want, warning string }{
		{"src/A.java", "", "A run stop", ""},
		{"/src/A.java", "method", "run stop", ""},
		{"src/A.java", "argument", "steps", ""},
		{"src/A.java", "func", "", "argument, class, method"},
		{"notes.txt", "", "", "search for its name or path with mode=path"},
	} {
		output := get(FileOutlineInput{FilePath: tt.path, Kind: tt.kind})
		if got := outlineNames(output); got != tt.want || output.Truncated {
			t.Errorf("%s %q: names = %q, want %q", tt.path, tt.kind, got, tt.want)
		}
		if (output.Warning != nil) != (tt.warning != "") || output.Warning != nil && !strings.Contains(*output.Warning, tt.warning) {
			t.Errorf("%s %q: warnings = %+v, want %q", tt.path, tt.kind, output.Warnings, tt.warning)
		}
	}
	definitions := get(FileOutlineInput{FilePath: "src/A.java"}).Definitions
	if d := definitions[1]; d != (OutlineItem{Name: "run", Kind: "method in A", Signature: "(int steps)", LineNumber: 2}) {
		t.Errorf("definition = %+v", d)
	}
	if d := definitions[2]; d != (OutlineItem{Name: "stop", Kind: "method in A", LineNumber: 3}) {
		t.Errorf("definition = %+v, want no signature when it is a type name", d)
	}

	first := get(FileOutlineInput{FilePath: "src/A.java", PageSize: 2})
	if outlineNames(first) != "A run" || !first.Truncated || first.TotalHits != 3 || len(first.Warnings) != 1 || first.Warnings[0].Code != warnOutlineTruncated {
		t.Errorf("first page = %+v", first)
	}
	if second := get(FileOutlineInput{FilePath: "src/A.java", Cursor: first.NextCursor}); outlineNames(second) != "stop" || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
	for _, input := range []FileOutlineInput{
		{FilePath: "src/A.java", Kind: "method", Cursor: first.NextCursor},
		{FilePath: "notes.txt", Cursor: first.NextCursor},
	} {
		if _, err := service.GetFileOutline(context.Background(), input); !IsCode(err, codeInvalidCursor) {
			t.Errorf("error = %v, want %s", err, codeInvalidCursor)
		}
	}
	if _, err := service.GetFileOutline(context.Background(), FileOutlineInput{FilePath: "/"}); !IsCode(err, codeInvalidFilePath) {
		t.Errorf("error = %v, want %s", err, codeInvalidFilePath)
	}
	if _, err := service.GetFileOutline(context.Background(), FileOutlineInput{FilePath: "nope.go"}); !IsCode(err, codeFileNotFound) {
		t.Errorf("error = %v, want %s", err, codeFileNotFound)
	}
}

func TestCompactReadDescriptionWithoutFileContent(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{FileOutline: true, FileHistory: true}
	if got := compactReadDescription(cfg); strings.Contains(got, "operation=context") || strings.Contains(got, "operation=file") || !strings.Contains(got, "operation=outline") {
		t.Errorf("description names an operation that is off: %s", got)
	}
}
