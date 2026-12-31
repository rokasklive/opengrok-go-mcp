// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

type neverLogin struct{}

func (neverLogin) Offer() LoginOffer {
	return LoginOffer{URL: "http://127.0.0.1:1/login/x", Done: make(chan struct{}), Request: "Log in", Advice: "Log in"}
}
func (neverLogin) Rejection() *opengrok.AuthRejectedError { return nil }
func (neverLogin) Changed() bool                          { return false }
func (neverLogin) Wait() time.Duration                    { return 50 * time.Millisecond }

// A client may leave the request for the login unanswered.
func TestCallEndsWithoutAnAnswerAboutTheLogin(t *testing.T) {
	server := NewStartingMCPServer(config.Default(), &fakeBackend{}, "test", func() (config.Config, error) {
		return config.Config{}, &Error{Code: CodeAuthRequired, Message: "login"}
	}, neverLogin{})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	session, err := client.Connect(t.Context(), clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "opengrok_search", Arguments: map[string]any{
		"operation": "code", "query": "x", "allow_all_projects": true}})
	if err != nil || !result.IsError {
		t.Errorf("result = %+v, error = %v, want an error with the link", result, err)
	}
}
