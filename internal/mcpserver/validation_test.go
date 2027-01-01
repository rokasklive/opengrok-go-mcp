// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestErrValidationClasses(t *testing.T) {
	clientSession, _ := compactTestServer(t, allCapabilities())

	tests := []struct {
		name           string
		tool           string
		args           map[string]any
		wantCode       string
		wantMessage    string
		wantSuggestion string
	}{
		{
			name:           "unknown operation",
			tool:           "opengrok_read",
			args:           map[string]any{"operation": "read", "file_path": "src/Engine.go"},
			wantCode:       codeUnknownOperation,
			wantMessage:    "read",
			wantSuggestion: "Enabled operations",
		},
		{
			name:           "missing required field",
			tool:           "opengrok_search",
			args:           map[string]any{"operation": "code"},
			wantCode:       codeMissingRequiredField,
			wantMessage:    "query",
			wantSuggestion: "requires query",
		},
		{
			name:           "invalid field type",
			tool:           "opengrok_read",
			args:           map[string]any{"operation": "context", "file_path": "src/Engine.go", "line_number": "abc"},
			wantCode:       codeInvalidFieldType,
			wantMessage:    "line_number",
			wantSuggestion: "must be integer",
		},
		{
			name:           "unknown field",
			tool:           "opengrok_search",
			args:           map[string]any{"operation": "code", "query": "Engine", "frobnicate": true},
			wantCode:       codeUnknownField,
			wantMessage:    "frobnicate",
			wantSuggestion: "Accepted fields of code: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tt.tool,
				Arguments: tt.args,
			})
			if err != nil {
				t.Fatalf("CallTool(%s) transport error = %v", tt.tool, err)
			}
			body := mustToolErrorBody(t, result)
			if body.ErrorCode != tt.wantCode {
				t.Fatalf("error_code = %q, want %q (body=%+v)", body.ErrorCode, tt.wantCode, body)
			}
			if !strings.Contains(body.Message, tt.wantMessage) {
				t.Fatalf("message = %q, want it to mention %q", body.Message, tt.wantMessage)
			}
			if !strings.Contains(body.Suggestion, tt.wantSuggestion) {
				t.Fatalf("suggestion = %q, want it to mention %q", body.Suggestion, tt.wantSuggestion)
			}
			if strings.Contains(body.Message, "oneOf") || strings.Contains(body.Suggestion, "oneOf") {
				t.Fatalf("validation error leaked opaque oneOf message: %+v", body)
			}
		})
	}
}

func TestCompactSearchResultLimitArguments(t *testing.T) {
	clientSession, _ := compactTestServer(t, allCapabilities())
	call := func(operation, field string) *mcp.CallToolResult {
		t.Helper()
		result, err := clientSession.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "opengrok_search",
			Arguments: map[string]any{"operation": operation, "query": "ExampleEntity", field: 5},
		})
		if err != nil {
			t.Fatalf("CallTool with operation %q and field %q: %v", operation, field, err)
		}
		return result
	}

	result := call("code", "max_results")
	body := mustToolErrorBody(t, result)
	if body.ErrorCode != codeUnknownField || body.Message != `Use page_size instead of max_results. Unknown field "max_results" for operation "code".` {
		t.Fatalf("unexpected validation error: %+v", body)
	}
	if got := toolResultText(result); !strings.HasPrefix(got, "Use page_size") {
		t.Errorf("error text = %q, want it to start with the fix", got)
	}

	if result := call("code", "page_size"); result.IsError {
		t.Errorf("code with page_size failed: %s", toolResultText(result))
	}
	if result := call("read", "max_results"); result.IsError {
		t.Errorf("read with max_results failed: %s", toolResultText(result))
	}
}

// TestMissingRequiredFieldFlagsUnknownFields reproduces the offset/limit report:
// opengrok_read has no offset/limit (it has start_line and end_line). When a call
// both omits a required field and passes unknown ones, the missing-required
// error now also names the unrecognized fields so the agent fixes both at once;
// when the required field is present, the unknown fields surface on their own.
func TestMissingRequiredFieldFlagsUnknownFields(t *testing.T) {
	clientSession, _ := compactTestServer(t, allCapabilities())

	t.Run("missing required field also flags unknown offset/limit", func(t *testing.T) {
		result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "opengrok_read",
			Arguments: map[string]any{"operation": "file", "offset": 0, "limit": 100},
		})
		if err != nil {
			t.Fatalf("CallTool transport error = %v", err)
		}
		body := mustToolErrorBody(t, result)
		if body.ErrorCode != codeMissingRequiredField {
			t.Fatalf("error_code = %q, want %q", body.ErrorCode, codeMissingRequiredField)
		}
		for _, want := range []string{"file_path", "limit", "offset"} {
			if !strings.Contains(body.Message, want) {
				t.Fatalf("message %q should mention %q", body.Message, want)
			}
		}
		if !strings.Contains(body.Suggestion, "Leave out limit, offset") {
			t.Fatalf("suggestion %q should tell the agent to leave out unknown fields", body.Suggestion)
		}
	})

	t.Run("unknown offset/limit alone surface as UNKNOWN_FIELD", func(t *testing.T) {
		result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "opengrok_read",
			Arguments: map[string]any{"operation": "file", "file_path": "src/Engine.swift", "offset": 0, "limit": 100},
		})
		if err != nil {
			t.Fatalf("CallTool transport error = %v", err)
		}
		body := mustToolErrorBody(t, result)
		if body.ErrorCode != codeUnknownField {
			t.Fatalf("error_code = %q, want %q", body.ErrorCode, codeUnknownField)
		}
		if !strings.Contains(body.Message, "limit") {
			t.Fatalf("message %q should name the unknown field", body.Message)
		}
	})
}

func mustToolErrorBody(t *testing.T, result *mcp.CallToolResult) ToolErrorBody {
	t.Helper()
	if result == nil {
		t.Fatal("CallTool result is nil, want structured error")
	}
	if !result.IsError {
		t.Fatalf("CallTool IsError = false, want true")
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal StructuredContent: %v", err)
	}
	var body ToolErrorBody
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal ToolErrorBody from %s: %v", raw, err)
	}
	if body.Suggestion == "" {
		t.Fatalf("ToolErrorBody suggestion is empty: %+v", body)
	}
	return body
}

func TestOperationThatIsOffIsNotCalledInvalid(t *testing.T) {
	capabilities := allCapabilities()
	capabilities.ListFiles = false
	session, _ := compactTestServer(t, capabilities)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_projects", Arguments: map[string]any{"operation": "files"}})
	if err != nil {
		t.Fatal(err)
	}
	body := mustToolErrorBody(t, result)
	if body.ErrorCode != codeUnknownOperation || !strings.Contains(body.Message, "is off") || !strings.Contains(body.Suggestion, "opengrok://capabilities") {
		t.Errorf("body = %+v", body)
	}
}

// An operation that is off names an enabled operation that does the same, and
// names none when the server does not have that one either.
func TestOperationThatIsOffNamesAnEnabledAlternative(t *testing.T) {
	for _, tt := range []struct {
		name   string
		search bool
		want   bool
	}{
		{"search is on", true, true},
		{"search is off", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			capabilities := allCapabilities()
			capabilities.ListFiles = false
			capabilities.SearchCode = tt.search
			session, _ := compactTestServer(t, capabilities)
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "opengrok_projects", Arguments: map[string]any{"operation": "files"}})
			if err != nil {
				t.Fatal(err)
			}
			body := mustToolErrorBody(t, result)
			if body.ErrorCode != codeUnknownOperation {
				t.Fatalf("error_code = %q, want %q", body.ErrorCode, codeUnknownOperation)
			}
			got := strings.Contains(body.Suggestion, "opengrok_search") && strings.Contains(body.Suggestion, "mode=path")
			if got != tt.want {
				t.Errorf("suggestion names an alternative = %t, want %t: %s", got, tt.want, body.Suggestion)
			}
		})
	}
}
