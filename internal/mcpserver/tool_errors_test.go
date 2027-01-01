// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestMapToolErrorServiceError(t *testing.T) {
	body := mapToolError(&Error{Code: "INVALID_CURSOR", Message: "cursor mismatch"})
	if body.ErrorCode != "INVALID_CURSOR" {
		t.Fatalf("ErrorCode = %q, want INVALID_CURSOR", body.ErrorCode)
	}
}

func TestMapToolErrorFileNotFound(t *testing.T) {
	body := mapToolError(&opengrok.StatusError{
		Code:   http.StatusNotFound,
		Path:   "/raw/platform/src/missing.go",
		Status: "404 Not Found",
	})
	if body.ErrorCode != codeFileNotFound {
		t.Fatalf("ErrorCode = %q, want %s", body.ErrorCode, codeFileNotFound)
	}
	if body.Details["http_status"] != http.StatusNotFound {
		t.Fatalf("details.http_status = %v, want 404", body.Details["http_status"])
	}
}

func TestMapFileContentError(t *testing.T) {
	err := NewService(testConfig(), &fakeBackend{}).fileError(t.Context(), "platform", "src/missing.go", &opengrok.StatusError{
		Code:   http.StatusNotFound,
		Path:   "/raw/platform/src/missing.go",
		Status: "404 Not Found",
	})
	var serviceErr *Error
	if !errors.As(err, &serviceErr) {
		t.Fatalf("error type = %T, want *Error", err)
	}
	if serviceErr.Code != codeFileNotFound {
		t.Fatalf("Code = %q, want %s", serviceErr.Code, codeFileNotFound)
	}
}

// The advice to check the web address only comes while no file has been read:
// a read that worked showed that the address is right.
func TestWebAddressAdviceOnlyBeforeAnyRead(t *testing.T) {
	for _, tt := range []struct {
		name       string
		saved      bool
		wantAdvice string
	}{
		{"environment variables", false, "OPENGROK_MCP_WEB_BASE_URL"},
		{"saved server", true, "--web-base-url"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			if tt.saved {
				cfg.Saved = config.NewSaved("server-id", "work")
			}
			service := NewService(cfg, &fakeBackend{
				fileContents: map[string]string{"platform:src/ok.go": "package main\n"},
				fileErrors: map[string]error{
					"platform:src/missing.go": &opengrok.StatusError{
						Code:   http.StatusNotFound,
						Path:   "/raw/platform/src/missing.go",
						Status: "404 Not Found",
					},
				},
			})

			_, err := service.GetFileContext(t.Context(), FileContextInput{FilePath: "src/missing.go"})
			if err == nil || !strings.Contains(err.Error(), "If every read fails, check") || !strings.Contains(err.Error(), tt.wantAdvice) {
				t.Fatalf("before any read: %v", err)
			}

			if _, err := service.GetFileContext(t.Context(), FileContextInput{FilePath: "src/ok.go"}); err != nil {
				t.Fatalf("reading a file that exists: %v", err)
			}

			_, err = service.GetFileContext(t.Context(), FileContextInput{FilePath: "src/missing.go"})
			if err == nil || !strings.Contains(err.Error(), "no file src/missing.go") {
				t.Fatalf("after a read: %v", err)
			}
			if strings.Contains(err.Error(), "If every read fails") || strings.Contains(err.Error(), tt.wantAdvice) {
				t.Errorf("advice after a read that worked: %v", err)
			}
		})
	}
}

func TestErrQueryParser(t *testing.T) {
	backend := &fakeBackend{
		searchErr: &opengrok.StatusError{
			Code:   http.StatusBadRequest,
			Path:   "/search",
			Status: "400 Bad Request",
		},
	}
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	cfg.Capabilities = config.Capabilities{SearchCode: true}
	server := NewMCPServer(cfg, backend, "test")
	clientSession, cleanup := connectMCPServer(t, server)
	defer cleanup()

	result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "opengrok_search",
		Arguments: map[string]any{
			"operation": "code",
			"query":     "class.*extends",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(search_code) transport error = %v", err)
	}
	body := mustToolErrorBody(t, result)
	if body.ErrorCode != codeQueryParserFailed {
		t.Fatalf("error_code = %q, want %q (body=%+v)", body.ErrorCode, codeQueryParserFailed, body)
	}
	if strings.Contains(body.ErrorCode, codeUpstreamHTTP) {
		t.Fatalf("error_code = %q, want query parser distinct from %q", body.ErrorCode, codeUpstreamHTTP)
	}
	for _, want := range []string{"class.*extends", "/.../", "quote"} {
		if !strings.Contains(body.Suggestion, want) && !strings.Contains(body.Message, want) {
			t.Fatalf("query parser body = %+v, want mention %q", body, want)
		}
	}
}

// The suggestion carries the remediation. Many MCP clients never forward
// StructuredContent to the model, so it must also appear in the text content
// or the agent sees only "something was wrong".
func TestToolErrorTextIncludesSuggestion(t *testing.T) {
	body := ToolErrorBody{
		ErrorCode:  "UNKNOWN_FIELD",
		Message:    `Unknown field "max_results" for operation "code".`,
		Suggestion: "max_results is not a recognized parameter for code; use one of: page_size, query.",
	}

	res, err := structuredToolErrorBodyResult(body)
	if err != nil {
		t.Fatalf("structuredToolErrorBodyResult: %v", err)
	}
	if !res.IsError {
		t.Fatal("IsError = false, want true")
	}

	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] is %T, want *mcp.TextContent", res.Content[0])
	}
	if !strings.Contains(text.Text, body.Message) {
		t.Errorf("text %q should contain the message", text.Text)
	}
	if !strings.Contains(text.Text, "page_size") {
		t.Errorf("text %q should contain the suggestion naming the valid field", text.Text)
	}
}

func TestToolErrorTextWithoutSuggestion(t *testing.T) {
	body := ToolErrorBody{ErrorCode: "BOOM", Message: "Something failed."}

	res, err := structuredToolErrorBodyResult(body)
	if err != nil {
		t.Fatalf("structuredToolErrorBodyResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent)
	if text.Text != body.Message {
		t.Errorf("text = %q, want bare message %q (no trailing separator)", text.Text, body.Message)
	}
}
