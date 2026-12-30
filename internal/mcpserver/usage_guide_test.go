// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// Agents copy the examples of the usage guide, so a compact tool must accept
// each one without changes.
func TestUsageGuideExamplesAreAccepted(t *testing.T) {
	guide, err := os.ReadFile("../../docs/agent-usage-patterns.md")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	cfg.Capabilities = allCapabilities()
	cfg.DefaultProject = "" // so that examples must name a project
	backend := &fakeBackend{fileContent: "x\n", searchResult: opengrok.SearchResult{TotalHits: 1}}
	session, closeSession := connectMCPServer(t, NewMCPServer(cfg, backend, "test"))
	defer closeSession()

	examples := 0
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllSubmatch(guide, -1) {
		for _, example := range jsonObjectExample.FindAll(block[1], -1) {
			var args map[string]any
			if err := json.Unmarshal(example, &args); err != nil {
				t.Errorf("%s: %v", example, err)
				continue
			}
			delete(args, "cursor") // a placeholder
			examples++
			accepted, rejection := false, ""
			for _, tool := range []string{"opengrok_projects", "opengrok_search", "opengrok_symbols", "opengrok_read"} {
				result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
				if err != nil {
					rejection += tool + ": " + err.Error() + "\n"
				} else if result.IsError {
					rejection += tool + ": " + toolResultText(result) + "\n"
				} else {
					accepted = true
				}
			}
			if !accepted {
				t.Errorf("no compact tool accepts %s\n%s", example, rejection)
			}
		}
	}
	if examples < 10 {
		t.Errorf("found only %d examples", examples)
	}
}
