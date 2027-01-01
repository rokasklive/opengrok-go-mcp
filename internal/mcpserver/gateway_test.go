// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

func TestGatewayRegistryDoesNotExposeContentWithoutCapabilities(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{
		SearchCode:              true,
		SearchSymbolDefinitions: true,
		SearchSymbolReferences:  true,
	}
	registry := buildGatewayRegistry(NewService(cfg, &fakeBackend{}), cfg)

	for _, operation := range []string{
		"compound.search_and_read",
		"compound.find_symbol_and_references",
	} {
		if _, ok := registry[operation]; ok {
			t.Fatalf("operation %q registered without required capability", operation)
		}
	}
}

// Memory is on the full surface only.
func TestGatewayHasNoMemoryOperations(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceGateway
	cfg.Transport = config.TransportStdio
	cfg.Capabilities.Memory = true
	for name := range buildGatewayRegistry(NewService(cfg, &fakeBackend{}), cfg) {
		if strings.HasPrefix(name, "memory") {
			t.Errorf("gateway has %s", name)
		}
	}
}

// An operation that is off names an enabled operation that does the same, and
// names none when the gateway has no such operation either.
func TestGatewayOffOperationNamesAnEnabledAlternative(t *testing.T) {
	for _, tt := range []struct {
		name   string
		search bool
		want   bool
	}{
		{"search is on", true, true},
		{"search is off", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.ToolSurface = config.ToolSurfaceGateway
			cfg.Capabilities = config.Capabilities{ListProjects: true, SearchCode: tt.search}
			session, cleanup := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{}, "test"))
			defer cleanup()

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name:      "opengrok_call",
				Arguments: map[string]any{"operation": "files.list", "payload": map[string]any{}},
			})
			if err != nil {
				t.Fatal(err)
			}
			text := toolResultText(result)
			if !result.IsError || !strings.Contains(text, "enabled operations") {
				t.Fatalf("result = %q, want an unknown-operation error", text)
			}
			got := strings.Contains(text, "search.code") && strings.Contains(text, "mode=path")
			if got != tt.want {
				t.Errorf("error names an alternative = %t, want %t: %s", got, tt.want, text)
			}
		})
	}
}

func TestGatewayRegistryRegistersProjectOverviewOnlyWithListFiles(t *testing.T) {
	tests := []struct {
		name         string
		capabilities config.Capabilities
		wantPresent  bool
	}{
		{
			name:         "list projects only",
			capabilities: config.Capabilities{ListProjects: true},
			wantPresent:  false,
		},
		{
			name:         "list files only",
			capabilities: config.Capabilities{ListFiles: true},
			wantPresent:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.ToolSurface = config.ToolSurfaceGateway
			cfg.Capabilities = tt.capabilities
			registry := buildGatewayRegistry(NewService(cfg, &fakeBackend{}), cfg)

			_, gotPresent := registry["project.overview"]
			if gotPresent != tt.wantPresent {
				t.Fatalf("project.overview present = %t, want %t", gotPresent, tt.wantPresent)
			}
		})
	}
}

func TestHTTPTransportDoesNotExposeProcessScopedMemory(t *testing.T) {
	cfg := testConfig()
	cfg.Transport = config.TransportHTTP
	cfg.Capabilities = config.Capabilities{Memory: true}
	server := NewMCPServer(cfg, &fakeBackend{}, "test")
	clientSession, cleanup := connectMCPServer(t, server)
	defer cleanup()

	tools, err := clientSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools returned error: %v", err)
	}
	for _, tool := range tools.Tools {
		if strings.HasPrefix(tool.Name, "memory_") {
			t.Fatalf("process-scoped memory tool %q exposed over HTTP", tool.Name)
		}
	}
}
