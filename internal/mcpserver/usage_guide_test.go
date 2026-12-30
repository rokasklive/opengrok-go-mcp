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

// Agents copy the examples of the usage guide, so the compact tool that the
// text names must accept each one without changes.
func TestUsageGuideExamplesAreAccepted(t *testing.T) {
	guide, err := os.ReadFile("../../docs/agent-usage-patterns.md")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	cfg.Capabilities = allCapabilities()
	cfg.DefaultProject = "" // so that examples must name a project
	backend := &fakeBackend{fileContent: "x\n", searchResult: opengrok.SearchResult{TotalHits: 100}}
	session, closeSession := connectMCPServer(t, NewMCPServer(cfg, backend, "test"))
	defer closeSession()

	toolName := regexp.MustCompile("`(opengrok_[a-z]+)`")
	examples, nextCursor := 0, any(nil)
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllSubmatchIndex(guide, -1) {
		// The example is for the tool that the text before it names last.
		names := toolName.FindAllSubmatch(guide[:block[0]], -1)
		if len(names) == 0 {
			t.Fatal("no tool is named before the first example")
		}
		tool := string(names[len(names)-1][1])
		for _, example := range jsonObjectExample.FindAll(guide[block[2]:block[3]], -1) {
			var args map[string]any
			if err := json.Unmarshal(example, &args); err != nil {
				t.Errorf("%s: %v", example, err)
				continue
			}
			if args["cursor"] != nil { // a placeholder for the one of the example before
				args["cursor"] = nextCursor
			}
			examples++
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Fatalf("%s %s: %v", tool, example, err)
			}
			if result.IsError {
				t.Errorf("%s rejects %s: %s", tool, example, toolResultText(result))
				continue
			}
			var output struct {
				NextCursor any `json:"next_cursor"`
			}
			if err := json.Unmarshal([]byte(toolResultText(result)), &output); err != nil {
				t.Fatal(err)
			}
			nextCursor = output.NextCursor
		}
	}
	if examples < 10 {
		t.Errorf("found only %d examples", examples)
	}
}
