// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestMaybeWarnExpansionBudget(t *testing.T) {
	warnings := newWarningSet()
	expansion := &ExpansionDiagnostics{ExpandedContextBytes: 6000}
	results := []Result{
		{Snippet: strPtr("short"), Context: &ResultContext{Content: stringsRepeat("x", 6000)}},
	}
	maybeWarnExpansionBudget(warnings, expansion, results)
	fields := warnings.fields()
	if len(fields.Warnings) == 0 {
		t.Fatal("expected EXPANSION_BUDGET_HIGH warning")
	}
	if fields.Warnings[0].Code != warnExpansionBudgetHigh {
		t.Fatalf("code = %q, want %q", fields.Warnings[0].Code, warnExpansionBudgetHigh)
	}
}

func TestMaybeWarnExpansionBudgetBelowThreshold(t *testing.T) {
	warnings := newWarningSet()
	expansion := &ExpansionDiagnostics{ExpandedContextBytes: 5000}
	results := []Result{
		{Snippet: strPtr(stringsRepeat("y", 9000)), Context: &ResultContext{Content: stringsRepeat("x", 5000)}},
	}
	maybeWarnExpansionBudget(warnings, expansion, results)
	if len(warnings.fields().Warnings) != 0 {
		t.Fatalf("warnings = %+v, want none below threshold", warnings.fields().Warnings)
	}
}

// The warning is about context that the server added, not about a request for it.
func TestExpansionBudgetWarningOnlyForLargeAutomaticContext(t *testing.T) {
	yes := true
	for name, tt := range map[string]struct {
		requested *bool
		lineBytes int
		want      bool
	}{
		"automatic and large": {nil, 600, true},
		"automatic and small": {nil, 10, false},
		"requested and large": {&yes, 600, false},
	} {
		cfg := testConfig()
		cfg.AgentProfile = config.AgentProfileRich
		cfg.AutoExpandContext = true
		out, err := NewService(cfg, &fakeBackend{
			fileContent:  strings.Repeat("word "+strings.Repeat("x", tt.lineBytes)+"\n", 20),
			searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: strPtr("word")}}},
		}).SearchCode(context.Background(), SearchCodeInput{Query: "word", ExpandContext: tt.requested})
		if err != nil || len(out.Results) != 1 || out.Results[0].Context == nil {
			t.Fatalf("%s: results = %+v, err = %v, want context", name, out.Results, err)
		}
		if got := hasWarning(out.WarningFields, warnExpansionBudgetHigh); got != tt.want {
			t.Errorf("%s: warned = %v, want %v", name, got, tt.want)
		}
	}
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = s[0]
	}
	return string(out)
}
