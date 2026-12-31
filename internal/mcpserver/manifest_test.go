// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

func TestBuildCapabilityReportMatchesCompactTools(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	cfg.Capabilities = allCapabilities()
	cfg.AgentProfile = config.AgentProfileEconomy
	cfg.Projects = []string{"platform", "tools"}
	cfg.ProjectSource = config.ProjectSourceAPI
	cfg.DefaultProject = "platform"
	cfg.CapabilityReport = BuildCapabilityReport(cfg)

	if cfg.CapabilityReport.ToolSurface != config.ToolSurfaceCompact {
		t.Fatalf("tool_surface = %q, want compact", cfg.CapabilityReport.ToolSurface)
	}
	if cfg.CapabilityReport.AgentProfile != config.AgentProfileEconomy {
		t.Fatalf("agent_profile = %q, want economy", cfg.CapabilityReport.AgentProfile)
	}
	if len(cfg.CapabilityReport.Tools) != 4 {
		t.Fatalf("tools len = %d, want 4 compact tools", len(cfg.CapabilityReport.Tools))
	}
	names := map[string]bool{}
	for _, tool := range cfg.CapabilityReport.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"opengrok_projects", "opengrok_search", "opengrok_symbols", "opengrok_read"} {
		if !names[want] {
			t.Fatalf("missing tool %q in manifest", want)
		}
	}
	if !cfg.CapabilityReport.ProjectCatalog.IsSnapshot {
		t.Fatal("project_catalog.is_snapshot should be true")
	}
	if cfg.CapabilityReport.ProjectCatalog.ProjectCount != 2 {
		t.Fatalf("project_count = %d, want 2", cfg.CapabilityReport.ProjectCatalog.ProjectCount)
	}
	if cfg.CapabilityReport.ProjectCatalog.DefaultProject == nil || *cfg.CapabilityReport.ProjectCatalog.DefaultProject != "platform" {
		t.Fatalf("default_project = %v, want platform", cfg.CapabilityReport.ProjectCatalog.DefaultProject)
	}
	if cfg.CapabilityReport.ProjectCatalog.ProjectRequired {
		t.Fatal("project_required should be false when default project is set")
	}
	if cfg.CapabilityReport.InterfaceVersion != config.ErgonomicsInterfaceVersion {
		t.Fatalf("interface_version = %q, want %q", cfg.CapabilityReport.InterfaceVersion, config.ErgonomicsInterfaceVersion)
	}
}

func TestGatedSymbolsSummaryOmitsReferences(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface = config.ToolSurfaceCompact
	cfg.Capabilities = allCapabilities()
	cfg.Capabilities.SearchSymbolReferences = false
	report := BuildCapabilityReport(cfg)

	var symbols config.ToolCapability
	for _, tool := range report.Tools {
		if tool.Name == "opengrok_symbols" {
			symbols = tool
			break
		}
	}
	if symbols.Name == "" {
		t.Fatal("opengrok_symbols missing from manifest")
	}
	for _, op := range symbols.Operations {
		if op == "references" {
			t.Fatalf("operations = %v, references should be absent", symbols.Operations)
		}
	}
	if strings.Contains(strings.ToLower(symbols.Summary), "reference") {
		t.Fatalf("summary = %q, should not mention references", symbols.Summary)
	}
}

func TestProjectCatalogRequiresProjectWhenNoDefault(t *testing.T) {
	cfg := testConfig()
	cfg.DefaultProject = ""
	report := BuildCapabilityReport(cfg)
	if !report.ProjectCatalog.ProjectRequired {
		t.Fatal("project_required = false, want true")
	}
	if report.ProjectCatalog.DefaultProject != nil {
		t.Fatalf("default_project = %v, want null", report.ProjectCatalog.DefaultProject)
	}
}

func TestGatedCapabilitiesRemediationHasNoSecrets(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities.SearchCode = false
	cfg.Capabilities.SearchSymbolReferences = false
	report := BuildCapabilityReport(cfg)

	if len(report.Gated) == 0 {
		t.Fatal("expected gated capabilities when probes fail")
	}
	for _, g := range report.Gated {
		if strings.Contains(g.Remediation, "Bearer ") || strings.Contains(g.Remediation, "sk-") {
			t.Fatalf("remediation for %q looks like it contains a secret: %q", g.Capability, g.Remediation)
		}
		if g.Remediation == "" {
			t.Fatalf("remediation for %q is empty", g.Capability)
		}
	}
}

func TestGatedCapabilitySaysThatTheLoginWasRefused(t *testing.T) {
	cfg := testConfig()
	cfg.OpenGrokAuthHeader = "Basic x"
	cfg.Capabilities = config.Capabilities{SearchCode: true, Refused: []string{"list_files", "get_file_history", "list_projects", "server_side_sort"}}
	want := []string{"FileHistory", "ListFiles", "ProjectList", "ServerSideSort"}
	var got []string
	for _, gated := range BuildCapabilityReport(cfg).Gated {
		refused := slices.Contains(want, gated.Capability)
		if refused {
			got = append(got, gated.Capability)
		}
		if (gated.ReasonCode == "LOGIN_REFUSED") != refused || strings.Contains(gated.Remediation, "refused the current login") != refused {
			t.Errorf("%+v, want LOGIN_REFUSED: %t", gated, refused)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("refused = %v, want %v", got, want)
	}
	cfg.OpenGrokAuthHeader = ""
	for _, gated := range BuildCapabilityReport(cfg).Gated {
		if refused := slices.Contains(want, gated.Capability); (gated.ReasonCode == "LOGIN_REQUIRED") != refused {
			t.Errorf("%+v, want LOGIN_REQUIRED: %t", gated, refused)
		}
		if gated.Capability == "ListFiles" && !strings.Contains(gated.Remediation, "mode=path") {
			t.Errorf("%+v does not say how to find files", gated)
		}
	}
	for _, gated := range BuildCapabilityReport(testConfig()).Gated {
		if gated.Capability == "ProjectList" || gated.Capability == "ServerSideSort" {
			t.Errorf("%s is gated without a refusal", gated.Capability)
		}
	}
}

func TestGatedCapabilityNamesItsOperations(t *testing.T) {
	for surface, want := range map[string]map[string][]string{
		config.ToolSurfaceCompact: {
			"ListFiles":               {"opengrok_projects operation=files", "opengrok_projects operation=overview"},
			"SearchSymbolDefinitions": {"opengrok_symbols operation=definitions", "opengrok_symbols operation=find", "opengrok_symbols operation=list"},
			"GetFileContext":          {"opengrok_search operation=read", "opengrok_symbols operation=find", "opengrok_read operation=file", "opengrok_read operation=context"},
			"ProjectList":             nil,
		},
		config.ToolSurfaceFull: {
			"ListFiles":   {"list_files", "get_project_overview"},
			"FileHistory": {"get_file_history"},
		},
		config.ToolSurfaceGateway: {
			"ListFiles":   {"files.list", "project.overview"},
			"FileOutline": {"file.outline"},
		},
	} {
		cfg := testConfig()
		cfg.ToolSurface = surface
		cfg.Capabilities = config.Capabilities{Refused: []string{"list_projects"}}
		got := map[string][]string{}
		for _, gated := range BuildCapabilityReport(cfg).Gated {
			got[gated.Capability] = gated.Operations
		}
		for capability, operations := range want {
			if found, ok := got[capability]; !ok || !slices.Equal(found, operations) {
				t.Errorf("%s: %s turns off %q, want %q", surface, capability, found, operations)
			}
		}
	}
}

func TestCapabilitiesListEachMemoryTool(t *testing.T) {
	cfg := testConfig()
	cfg.ToolSurface, cfg.Transport = config.ToolSurfaceFull, config.TransportStdio
	cfg.Capabilities.Memory = true
	var got []string
	for _, tool := range BuildCapabilityReport(cfg).Tools {
		if strings.HasPrefix(tool.Name, "memory_") {
			if !slices.Equal(tool.Operations, []string{tool.Name}) {
				t.Errorf("%s has operations %q", tool.Name, tool.Operations)
			}
			got = append(got, tool.Name)
		}
	}
	if want := []string{"memory_set", "memory_get", "memory_list", "memory_delete", "memory_clear"}; !slices.Equal(got, want) {
		t.Errorf("memory tools = %q, want %q", got, want)
	}
}
