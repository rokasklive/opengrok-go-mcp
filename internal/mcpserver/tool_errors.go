// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	codeFileNotFound         = "FILE_NOT_FOUND"
	codeUpstreamHTTP         = "UPSTREAM_HTTP_ERROR"
	codeSearchFailed         = "SEARCH_FAILED"
	codeInvalidSort          = "INVALID_SORT"
	codeMissingRequiredField = "MISSING_REQUIRED_FIELD"
	codeInvalidFieldType     = "INVALID_FIELD_TYPE"
	codeUnknownField         = "UNKNOWN_FIELD"
	codeQueryParserFailed    = "QUERY_PARSER_FAILED"
	// codeSearchModeUnsupported marks a search mode the OpenGrok instance does
	// not serve, as opposed to a query this instance could not parse.
	codeSearchModeUnsupported = "SEARCH_MODE_UNSUPPORTED"
	// codeInvalidFilePath marks a file_path with a ".." segment, rejected
	// before any OpenGrok request.
	codeInvalidFilePath = "INVALID_FILE_PATH"
	// codeInvalidPathExclude marks a path_exclude value that would otherwise be
	// ignored, such as !test.
	codeInvalidPathExclude = "INVALID_PATH_EXCLUDE"
)

// ToolErrorBody is the structured tool-error payload returned on failed calls.
type ToolErrorBody struct {
	ErrorCode  string         `json:"error_code"`
	Message    string         `json:"message"`
	Suggestion string         `json:"suggestion,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

type queryParserError struct {
	query string
	hint  string // the likely cause; empty if unknown
	err   error
}

func (e *queryParserError) Error() string {
	return fmt.Sprintf("opengrok query parser rejected %q: %v", e.query, e.err)
}

func (e *queryParserError) Unwrap() error {
	return e.err
}

func wrapToolHandler[In, Out any](handler mcp.ToolHandlerFor[In, Out]) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		res, out, err := handler(ctx, req, in)
		if err == nil {
			return res, out, nil
		}
		// A nil output keeps the SDK from replacing the structured error
		// with the zero value of the successful output type.
		errRes, mapErr := structuredToolErrorResult(err)
		return errRes, nil, mapErr
	}
}

func structuredToolErrorResult(err error) (*mcp.CallToolResult, error) {
	return structuredToolErrorBodyResult(mapToolError(err))
}

func structuredToolErrorBodyResult(body ToolErrorBody) (*mcp.CallToolResult, error) {
	if _, err := json.Marshal(body); err != nil {
		return nil, fmt.Errorf("marshal tool error: %w", err)
	}
	return &mcp.CallToolResult{
		IsError:           true,
		StructuredContent: body,
		Content:           []mcp.Content{&mcp.TextContent{Text: toolErrorText(body)}},
	}, nil
}

// toolErrorText renders the agent-visible error string. The suggestion carries
// the actual remediation (which field to use instead, what to change), and many
// MCP clients never forward StructuredContent to the model — so it has to ride
// along in Content or the agent only ever sees that something was wrong.
func toolErrorText(body ToolErrorBody) string {
	if body.Suggestion == "" {
		return body.Message
	}
	return body.Message + " " + body.Suggestion
}

func mapToolError(err error) ToolErrorBody {
	var rejection *opengrok.AuthRejectedError
	if errors.As(err, &rejection) {
		return authRejectedErrorBody(rejection)
	}

	var queryErr *queryParserError
	if errors.As(err, &queryErr) {
		details := map[string]any{"query": queryErr.query}
		var status *opengrok.StatusError
		if errors.As(err, &status) {
			details["http_status"] = status.Code
			details["path"] = status.Path
		}
		return ToolErrorBody{
			ErrorCode:  codeQueryParserFailed,
			Message:    fmt.Sprintf("OpenGrok could not parse query %q.", queryErr.query),
			Suggestion: cmp.Or(queryErr.hint, suggestionForStatus(codeQueryParserFailed)),
			Details:    details,
		}
	}

	var serviceErr *Error
	if errors.As(err, &serviceErr) {
		return ToolErrorBody{
			ErrorCode:  serviceErr.Code,
			Message:    serviceErr.Message,
			Suggestion: serviceErr.Suggestion,
			Details:    serviceErr.Details,
		}
	}

	if errors.Is(err, opengrok.ErrInvalidFilePath) {
		return ToolErrorBody{
			ErrorCode:  codeInvalidFilePath,
			Message:    `The path must stay inside the project; ".." segments are not allowed.`,
			Suggestion: "Pass the path exactly as a search or file listing returned it, relative to the project root.",
		}
	}

	var status *opengrok.StatusError
	if errors.As(err, &status) {
		code := codeUpstreamHTTP
		message := status.Error()
		switch status.Code {
		case http.StatusNotFound:
			code = codeFileNotFound
			message = fmt.Sprintf(
				"Resource not found at %s. Verify project and file_path from a search result, or narrow the query.",
				status.Path,
			)
			if status.Path == "/list" {
				message = "No such directory in this project. Pass a path relative to the project root, without the project name, or omit path to list the root."
			}
		case http.StatusBadRequest:
			code = codeQueryParserFailed
			message = fmt.Sprintf("OpenGrok could not parse the query sent to %s.", status.Path)
		case http.StatusUnauthorized, http.StatusForbidden:
			message = fmt.Sprintf(
				"OpenGrok denied access to %s (%s). Check API credentials and project permissions.",
				status.Path,
				status.Status,
			)
		}
		return ToolErrorBody{
			ErrorCode:  code,
			Message:    message,
			Suggestion: suggestionForStatus(code),
			Details: map[string]any{
				"http_status": status.Code,
				"path":        status.Path,
			},
		}
	}

	return ToolErrorBody{
		ErrorCode: codeSearchFailed,
		Message:   err.Error(),
	}
}

func newQueryParserError(query, hint string, err error) error {
	return &queryParserError{query: query, hint: hint, err: err}
}

func isQueryParserStatus(err error) bool {
	var status *opengrok.StatusError
	return errors.As(err, &status) && status.Code == http.StatusBadRequest
}

func suggestionForStatus(code string) string {
	switch code {
	case codeQueryParserFailed:
		return "Put text copied from code in quotes, as in `\"foo(\" AND bar`; wrap regex in `/.../`; `*` and `?` are wildcards, not regex; see opengrok://capabilities."
	default:
		return ""
	}
}

// pathAdvice says how to find the right path, with what OpenGrok lets this server use.
func (s *Service) pathAdvice() string {
	const find = " To find a file, or the files of a directory, "
	switch {
	case s.cfg.Capabilities.SearchCode:
		return find + "search for its name or path with mode=path."
	case s.cfg.Capabilities.ListFiles:
		return find + "list the files of the directory."
	}
	return ""
}

// fileError maps an error of a request for a file, or for the history of a path.
// OpenGrok gives the same answer for a directory and for a file that does not exist.
func (s *Service) fileError(ctx context.Context, project, path string, err error) error {
	switch mapped := mapToolError(err); mapped.ErrorCode {
	case codeFileNotFound:
		var status *opengrok.StatusError
		if !errors.As(err, &status) {
			return &Error{Code: mapped.ErrorCode, Message: mapped.Message}
		}
		if path == "" && status.Path != "/history" {
			return &Error{Code: mapped.ErrorCode, Message: mapped.Message}
		}
		noHistory := path == ""
		if status.Path == "/history" && path != "" { // the path can exist if no path of the project has a history
			_, noHistory = s.newestCommit(ctx, project, time.Now().Add(indexTimeTimeout))
		}
		if noHistory {
			message := fmt.Sprintf("OpenGrok returned no history for the project %q, so the dates and authors of its changes are not available. Other projects can have a history.", project)
			if path != "" {
				message += fmt.Sprintf(" This does not mean that %s is missing: read it to find out.", path)
			}
			if len(s.cfg.Projects) == 0 { // otherwise the project is one of them
				message += " It is also possible that the project does not exist. " + s.knownProjects()
			}
			return &Error{Code: mapped.ErrorCode, Message: message}
		}
		message := fmt.Sprintf("OpenGrok has no file %s in its copy of %s, or it is a directory.", path, project)
		if status.Path == "/history" {
			message = fmt.Sprintf("OpenGrok has no path %s in its copy of %s.", path, project)
		}
		message += s.copyAge(ctx, project) + s.pathAdvice()
		// A read that worked showed that the address is right; a missing file
		// after one is an ordinary wrong path, not a reason to change settings.
		if strings.HasPrefix(status.Path, "/raw/") && !s.fileRead.Load() {
			setting := "OPENGROK_MCP_WEB_BASE_URL"
			if s.cfg.Saved != nil {
				setting = "the web address of the saved server, which the command setup changes with --web-base-url"
			}
			message += fmt.Sprintf(" If every read fails, check %s (request: %s).", setting, status.Path)
		}
		return &Error{Code: mapped.ErrorCode, Message: message}
	case codeUpstreamHTTP:
		return &Error{Code: mapped.ErrorCode, Message: mapped.Message}
	case codeInvalidFilePath:
		return &Error{Code: mapped.ErrorCode, Message: mapped.Message, Suggestion: mapped.Suggestion}
	}
	return fmt.Errorf("file context: %w", err)
}
