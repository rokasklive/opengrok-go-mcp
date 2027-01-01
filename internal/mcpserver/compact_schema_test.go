// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

func TestComposeDiscriminatedSchemaValidatesBranches(t *testing.T) {
	codeSchema, err := schemaForType[SearchCodeInput]()
	if err != nil {
		t.Fatalf("schemaForType SearchCodeInput: %v", err)
	}
	symbolSchema, err := schemaForType[SymbolSearchInput]()
	if err != nil {
		t.Fatalf("schemaForType SymbolSearchInput: %v", err)
	}

	schema, err := composeDiscriminatedSchema([]compactOperationSchema{
		{Name: "code", Schema: codeSchema},
		{Name: "definitions", Schema: symbolSchema},
	})
	if err != nil {
		t.Fatalf("composeDiscriminatedSchema: %v", err)
	}

	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := resolved.Validate(map[string]any{"operation": "code", "query": "x"}); err != nil {
		t.Fatalf("valid code rejected: %v", err)
	}
	if err := resolved.Validate(map[string]any{"operation": "definitions", "symbol": "Foo"}); err != nil {
		t.Fatalf("valid definitions rejected: %v", err)
	}
	if err := resolved.Validate(map[string]any{"operation": "nope"}); err == nil {
		t.Fatal("unknown operation should be rejected")
	}
	if err := resolved.Validate(map[string]any{"operation": "code"}); err == nil {
		t.Fatal("missing required query should be rejected")
	}
}

// TestComposeDiscriminatedSchemaSurfacesFieldsAtTopLevel guards against the
// strict-client bug where per-operation fields lived only in oneOf branches.
// Strict MCP clients (e.g. Claude Desktop) validate and strip arguments against
// root-level properties, ignoring oneOf, so fields like query must be declared
// at the top level or they get dropped before reaching the server.
func TestComposeDiscriminatedSchemaSurfacesFieldsAtTopLevel(t *testing.T) {
	codeSchema, err := schemaForType[SearchCodeInput]()
	if err != nil {
		t.Fatalf("schemaForType SearchCodeInput: %v", err)
	}
	symbolSchema, err := schemaForType[SymbolSearchInput]()
	if err != nil {
		t.Fatalf("schemaForType SymbolSearchInput: %v", err)
	}

	schema, err := composeDiscriminatedSchema([]compactOperationSchema{
		{Name: "code", Schema: codeSchema},
		{Name: "definitions", Schema: symbolSchema},
	})
	if err != nil {
		t.Fatalf("composeDiscriminatedSchema: %v", err)
	}

	for _, field := range []string{"operation", "query", "symbol"} {
		if schema.Properties[field] == nil {
			t.Fatalf("top-level properties missing %q: %#v", field, schema.Properties)
		}
	}

	// operation must stay required; per-operation fields are optional at the top
	// level (their exact requiredness lives in the oneOf branches).
	if !slices.Contains(schema.Required, "operation") || len(schema.Required) != 1 {
		t.Fatalf("top-level required = %#v, want only [operation]", schema.Required)
	}

	// additionalProperties:false at the top level would re-introduce stripping of
	// any field we forgot to declare; it must not be set there.
	if schema.AdditionalProperties != nil {
		t.Fatalf("top-level additionalProperties should be unset, got %#v", schema.AdditionalProperties)
	}

	// Simulate a strict client: a valid args object validates against the
	// published schema with query intact.
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if err := resolved.Validate(map[string]any{"operation": "code", "query": "PolicyService"}); err != nil {
		t.Fatalf("strict-client args with query rejected: %v", err)
	}
}

func TestCompactSearchSchemaDeclaresRequiredFieldsPerBranch(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{SearchCode: true, GetFileContext: true}

	schema, err := compactSearchSchema(cfg)
	if err != nil {
		t.Fatalf("compactSearchSchema: %v", err)
	}

	codeBranch := findOneOfBranch(schema, "code")
	if codeBranch == nil {
		t.Fatal("code branch not found")
	}
	if !slices.Contains(codeBranch.Required, "query") {
		t.Fatalf("code branch required = %#v, want query", codeBranch.Required)
	}

	readBranch := findOneOfBranch(schema, "read")
	if readBranch == nil {
		t.Fatal("read branch not found")
	}
	if !slices.Contains(readBranch.Required, "query") {
		t.Fatalf("read branch required = %#v, want query", readBranch.Required)
	}
}

func TestCompactSymbolsSchemaDeclaresSymbolRequired(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{SearchSymbolDefinitions: true}

	schema, err := compactSymbolsSchema(cfg)
	if err != nil {
		t.Fatalf("compactSymbolsSchema: %v", err)
	}
	branch := findOneOfBranch(schema, "definitions")
	if branch == nil {
		t.Fatal("definitions branch not found")
	}
	if !slices.Contains(branch.Required, "symbol") {
		t.Fatalf("definitions required = %#v, want symbol", branch.Required)
	}
}

// Clients that read only the branches need the types there. Descriptions are sent once.
func TestCompactSchemasDescribeEachFieldOnce(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.PageSizeDefault, cfg.PageSizeMax = 25, 80
	cfg.AgentProfile = config.AgentProfileEconomy
	for name, build := range map[string]func(config.Config) (*jsonschema.Schema, error){
		"search": compactSearchSchema, "symbols": compactSymbolsSchema, "read": compactReadSchema, "projects": compactProjectsSchema,
	} {
		schema, err := build(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for field, prop := range schema.Properties {
			if prop.Type == "" && len(prop.Types) == 0 {
				t.Errorf("%s: %s has no type", name, field)
			}
			if prop.Description == "" || strings.Contains(prop.Description, "{page") || strings.Contains(prop.Description, "{response") || strings.Contains(prop.Description, "{include") {
				t.Errorf("%s: %s description = %q", name, field, prop.Description)
			}
			if field == "page_size" && !strings.Contains(prop.Description, "maximum") {
				t.Errorf("%s: page_size does not state its maximum: %q", name, prop.Description)
			}
			for _, branch := range schema.OneOf {
				b := branch.Properties[field]
				if b == nil || field == "operation" {
					continue
				}
				if b.Description != "" {
					t.Errorf("%s: %s is described again in a branch", name, field)
				}
				if b.Type != prop.Type || !slices.Equal(b.Types, prop.Types) {
					t.Errorf("%s: %s is %s%v in a branch, want %s%v", name, field, b.Type, b.Types, prop.Type, prop.Types)
				}
				if isList := b.Type == "array" || slices.Contains(b.Types, "array"); isList != (b.Items != nil && b.Items.Type != "") {
					t.Errorf("%s: %s has items %+v in a branch", name, field, b.Items)
				}
			}
		}
	}

	symbols, err := compactSymbolsSchema(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := symbols.Properties["page_size"].Description; !strings.Contains(got, "default 25, maximum 80") {
		t.Errorf("page_size = %q, want the configured limits", got)
	}
	if got := symbols.Properties["symbol"].Description; !strings.Contains(got, "definitions, references, implementations, cross_project, find: REQUIRED") || !strings.Contains(got, "list: ") {
		t.Errorf("symbol = %q, want what differs by operation", got)
	}
	if got := symbols.Properties["response_mode"].Description; !strings.Contains(got, "default compact") {
		t.Errorf("response_mode = %q, want the default of the economy profile", got)
	}
}

// One type per field at the top level is only right if all operations agree.
func TestCompactOperationsAgreeOnFieldTypes(t *testing.T) {
	groups := map[string][]func() (*jsonschema.Schema, error){
		"search":   {schemaForType[SearchCodeInput], schemaForType[SearchAndReadInput]},
		"symbols":  {schemaForType[SymbolSearchInput], schemaForType[ImplementationSearchInput], schemaForType[CrossProjectReferencesInput], schemaForType[FindSymbolAndReferencesInput], schemaForType[ListSymbolsInput]},
		"read":     {schemaForType[ReadFileInput], schemaForType[ReadContextInput], schemaForType[FileOutlineInput], schemaForType[FileHistoryInput]},
		"projects": {schemaForType[ListProjectsInput], schemaForType[ListFilesInput], schemaForType[ProjectOverviewInput]},
	}
	for name, group := range groups {
		types := map[string]string{}
		for _, build := range group {
			schema, err := build()
			if err != nil {
				t.Fatal(err)
			}
			for field, prop := range schema.Properties {
				got := prop.Type + strings.Join(prop.Types, ",")
				if want, ok := types[field]; ok && got != want {
					t.Errorf("%s: %s is %s and %s", name, field, want, got)
				}
				types[field] = got
			}
		}
	}
}

func TestCompactReadSchemaRequiresLineNumberForContext(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	schema, err := compactReadSchema(cfg)
	if err != nil {
		t.Fatalf("compactReadSchema: %v", err)
	}
	contextBranch := findOneOfBranch(schema, "context")
	if contextBranch == nil {
		t.Fatal("context branch not found")
	}
	if !slices.Contains(contextBranch.Required, "line_number") {
		t.Fatalf("context branch required = %#v, want line_number", contextBranch.Required)
	}
	fileBranch := findOneOfBranch(schema, "file")
	if fileBranch == nil {
		t.Fatal("file branch not found")
	}
	if slices.Contains(fileBranch.Required, "line_number") {
		t.Fatalf("file branch should not require line_number: %#v", fileBranch.Required)
	}
}

func findOneOfBranch(schema *jsonschema.Schema, operation string) *jsonschema.Schema {
	for _, branch := range schema.OneOf {
		if branch == nil {
			continue
		}
		opProp := branch.Properties["operation"]
		if opProp == nil || opProp.Const == nil {
			continue
		}
		if *opProp.Const == operation {
			return branch
		}
	}
	return nil
}

func TestExpandContextDescriptionReflectsEconomyProfile(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{SearchCode: true}
	cfg.AgentProfile = config.AgentProfileEconomy
	schema, err := compactSearchSchema(cfg)
	if err != nil {
		t.Fatalf("compactSearchSchema: %v", err)
	}
	prop := schema.Properties["expand_context"]
	if prop == nil || !strings.Contains(prop.Description, "off by default") {
		t.Fatalf("expand_context description = %#v, want economy profile wording", prop)
	}

	cfg.AgentProfile = config.AgentProfileRich
	cfg.AutoExpandContext = true
	schema, err = compactSearchSchema(cfg)
	if err != nil {
		t.Fatalf("compactSearchSchema rich: %v", err)
	}
	prop = schema.Properties["expand_context"]
	if prop == nil || !strings.Contains(prop.Description, "on by default") {
		t.Fatalf("expand_context description = %#v, want rich profile wording", prop)
	}

	cfg.AutoExpandContext = false
	if schema, err = compactSearchSchema(cfg); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties["expand_context"].Description; !strings.Contains(got, "off by default") {
		t.Fatalf("expand_context = %q, want the configured default", got)
	}
}

// SC-004: the schema must never advertise a field the selected operation will
// reject. The 0.5.1 fix hoisted every operation's fields to the top level so
// strict clients stop stripping them, which made the top-level bag the union of
// all operations while each oneOf branch keeps additionalProperties:false.
//
// The matrix is walked from the composed schema rather than hand-listed, so a
// newly added field cannot quietly reopen the gap.
func TestNoAdvertisedFieldIsRejectedByItsOperation(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = config.Capabilities{SearchCode: true, GetFileContext: true}
	schema, err := compactSearchSchema(cfg)
	if err != nil {
		t.Fatalf("compactSearchSchema: %v", err)
	}
	if desc := schema.Properties["max_results"].Description; !strings.HasPrefix(desc, "operation=read only. ") {
		t.Errorf("max_results description = %q, want it to start with its operation", desc)
	}
	if desc := schema.Properties["page_size"].Description; strings.HasPrefix(desc, "operation=") {
		t.Errorf("page_size description = %q, want no restriction on operation", desc)
	}

	for _, branch := range schema.OneOf {
		op, ok := (*branch.Properties["operation"].Const).(string)
		if !ok {
			t.Fatalf("branch operation const is %T, want string", *branch.Properties["operation"].Const)
		}

		for field := range schema.Properties {
			if field == "operation" {
				continue
			}
			if _, acceptedByBranch := branch.Properties[field]; acceptedByBranch {
				continue
			}
			// Advertised at the top level but absent from this branch: the
			// description must scope it, or an agent reading the top-level bag
			// will send it and be rejected with UNKNOWN_FIELD.
			desc := schema.Properties[field].Description
			if !strings.HasPrefix(desc, "operation=") {
				t.Errorf("field %q is advertised at the top level but rejected by operation %q, "+
					"and its description does not start with the operations that accept it: %q",
					field, op, desc)
			}
		}
	}
}

// Paging is lossless; the schema must not tell agents to raise page_size
// instead of following next_cursor.
func TestPageSizeDescriptionsPromiseLosslessPaging(t *testing.T) {
	schemas := map[string]func() (*jsonschema.Schema, error){
		"SearchCodeInput":             schemaForType[SearchCodeInput],
		"SymbolSearchInput":           schemaForType[SymbolSearchInput],
		"ImplementationSearchInput":   schemaForType[ImplementationSearchInput],
		"CrossProjectReferencesInput": schemaForType[CrossProjectReferencesInput],
		"SearchAndReadInput":          schemaForType[SearchAndReadInput],
		"ListFilesInput":              schemaForType[ListFilesInput],
	}
	for name, build := range schemas {
		schema, err := build()
		if err != nil {
			t.Fatalf("%s schema: %v", name, err)
		}
		description := schema.Properties["page_size"].Description
		if strings.Contains(description, "not reachable") || strings.Contains(description, "dropped and") {
			t.Errorf("%s page_size description claims results are lost: %q", name, description)
		}
		if !strings.Contains(description, "next_cursor") {
			t.Errorf("%s page_size description should point to next_cursor: %q", name, description)
		}
	}
}
