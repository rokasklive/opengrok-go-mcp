// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// toolLike finds names of tools and gateway operations in a text.
var toolLike = regexp.MustCompile(`[a-z]+(?:_[a-z]+)+|\b(?:projects|search|symbols|file)\.[a-z_]+\b`)

func TestInstructionsNameOnlyEnabledTools(t *testing.T) {
	for _, surface := range []string{config.ToolSurfaceFull, config.ToolSurfaceCompact, config.ToolSurfaceGateway} {
		for name, caps := range map[string]config.Capabilities{
			"all":         allCapabilities(),
			"search only": {SearchCode: true},
			"definitions": {SearchSymbolDefinitions: true, ListProjects: true},
			"read only":   {GetFileContext: true},
			"none":        {},
		} {
			for _, project := range []string{"", "platform"} {
				cfg := testConfig()
				cfg.ToolSurface, cfg.Capabilities, cfg.DefaultProject = surface, caps, project
				session, cleanup := connectMCPServer(t, NewMCPServer(cfg, &fakeBackend{}, "test"))
				tools, err := session.ListTools(context.Background(), nil)
				if err != nil {
					t.Fatal(err)
				}
				known := map[string]bool{}
				for _, tool := range tools.Tools {
					known[tool.Name] = true
					if tool.Title == "" {
						t.Errorf("%s has no title", tool.Name)
					}
				}
				if surface == config.ToolSurfaceGateway {
					for operation := range buildGatewayRegistry(NewService(cfg, &fakeBackend{}), cfg) {
						known[operation] = true
					}
				}
				text := session.InitializeResult().Instructions
				for _, tool := range toolLike.FindAllString(text, -1) {
					if !known[tool] {
						t.Errorf("%s, %s: instructions name %s, which is not enabled: %s", surface, name, tool, text)
					}
				}
				if len(text) == 0 || len(text) >= 1000 {
					t.Errorf("%s, %s: instructions have %d characters", surface, name, len(text))
				}
				if strings.Contains(text, `"platform"`) != (project != "") {
					t.Errorf("%s, %s: default project %q, instructions %s", surface, name, project, text)
				}
				cleanup()
			}
		}
	}
}

// The limit holds for any project name.
func TestInstructionsStayShortWithLongProject(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	for _, name := range []string{strings.Repeat("p", 500), strings.Repeat("\"", 99), strings.Repeat("\"", 101)} {
		cfg.DefaultProject = name
		for _, surface := range []string{config.ToolSurfaceFull, config.ToolSurfaceCompact, config.ToolSurfaceGateway} {
			cfg.ToolSurface = surface
			if text := serverInstructions(cfg); len(text) >= 1000 || !strings.Contains(text, "Without project, calls use") {
				t.Errorf("%s: %d characters: %s", surface, len(text), text)
			}
		}
	}
}

// A client that connects after OpenGrok has answered gets instructions without the
// tools that turned out not to work.
func TestInstructionsFollowCapabilities(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	server := NewStartingMCPServer(cfg, &fakeBackend{}, "test", func() (config.Config, error) {
		ready := cfg
		ready.Capabilities = config.Capabilities{SearchCode: true}
		return ready, nil
	}, nil)
	first, cleanup := connectMCPServer(t, server)
	defer cleanup()
	if _, err := first.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "opengrok_search", Arguments: map[string]any{"operation": "code", "query": "x"},
	}); err != nil {
		t.Fatal(err)
	}

	second, cleanupSecond := connectMCPServer(t, server)
	defer cleanupSecond()
	if text := second.InitializeResult().Instructions; !strings.Contains(text, "opengrok_search") || strings.Contains(text, "opengrok_read") {
		t.Errorf("instructions = %s, want only the search tool", text)
	}
}

func TestInstructionsNameTheDefaultProjects(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = ""
	work, oss := config.SavedServer{Name: "work", DefaultProject: "platform"}, config.SavedServer{Name: "oss"}
	if text := severalInstructions(cfg, []config.SavedServer{work, oss}); !strings.Contains(text, `Without project, calls use the saved default: work "platform". Check project in the result.`) ||
		!strings.Contains(text, "1. If a default is meant, or you know the project from the user or an earlier result, skip this step.") {
		t.Error(text)
	}
	if text := severalInstructions(cfg, []config.SavedServer{oss, oss}); strings.Contains(text, "efault project") || !strings.Contains(text, "1. If you know the project, from the user or an earlier result, skip this step. Otherwise find it with") {
		t.Error(text)
	}

	servers := []config.SavedServer{{Name: "long", DefaultProject: strings.Repeat("x", 5000)}}
	for range config.MaxServers - 1 {
		servers = append(servers, config.SavedServer{Name: "other", DefaultProject: strings.Repeat("y", 80)})
	}
	text := defaultProjects(servers)
	if len(text) > maxDefaultProjectsBytes || !strings.Contains(text, `other "y`) || !strings.Contains(text, ". Servers with a default project that is not shown here: 9.") {
		t.Errorf("%d bytes: %s", len(text), text)
	}
}
