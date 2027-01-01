// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// compactOperationSchema pairs an operation name with its typed input schema branch.
type compactOperationSchema struct {
	Name   string
	Schema *jsonschema.Schema
}

// composeDiscriminatedSchema builds a top-level schema discriminated by operation,
// with one oneOf branch per enabled operation. Each branch pins operation via const
// and has the names and types of the fields that the operation accepts and requires.
// Some clients read only the branches, and others only the top level. Descriptions are
// only at the top level, to send them once.
func composeDiscriminatedSchema(operations []compactOperationSchema) (*jsonschema.Schema, error) {
	if len(operations) == 0 {
		return nil, fmt.Errorf("composeDiscriminatedSchema: no operations")
	}

	enum := make([]any, 0, len(operations))
	opNames := make([]string, 0, len(operations))
	oneOf := make([]*jsonschema.Schema, 0, len(operations))
	// properties holds every field the server can read for ANY operation,
	// declared at the top level so strict MCP clients (which validate and strip
	// arguments against root-level properties, ignoring oneOf branches) keep
	// per-operation fields like query/symbol/file_path instead of dropping them.
	// The oneOf branches below remain the precise per-operation validation.
	properties := map[string]*jsonschema.Schema{
		"operation": {
			Type: "string",
			// Enum/Description filled in after the loop once opNames is known.
		},
	}
	texts := map[string]*fieldTexts{}
	for _, op := range operations {
		if op.Name == "" {
			return nil, fmt.Errorf("composeDiscriminatedSchema: empty operation name")
		}
		if op.Schema == nil {
			return nil, fmt.Errorf("composeDiscriminatedSchema: nil schema for operation %q", op.Name)
		}
		enum = append(enum, op.Name)
		opNames = append(opNames, op.Name)
		oneOf = append(oneOf, operationBranch(op.Name, op.Schema))
		// Surface each operation's fields at the top level (optional).
		for name, prop := range op.Schema.Properties {
			if _, exists := properties[name]; !exists {
				properties[name] = prop
			}
			if texts[name] == nil {
				texts[name] = &fieldTexts{operations: map[string][]string{}}
			}
			texts[name].add(op.Name, prop.Description)
		}
	}
	for name, text := range texts {
		properties[name].Description = text.join()
	}

	properties["operation"].Enum = enum
	properties["operation"].Description = "Discriminator — enabled operations: " + strings.Join(opNames, ", ")
	annotateOperationScope(properties, oneOf, opNames)

	return &jsonschema.Schema{
		Type:       "object",
		Properties: properties,
		Required:   []string{"operation"},
		OneOf:      oneOf,
	}, nil
}

// annotateOperationScope marks every top-level property that only some
// operations accept. The top-level bag is the union of all operations' fields
// (so strict clients stop stripping them), but each oneOf branch enforces
// additionalProperties:false — so without this an agent reads a field from the
// root, sends it, and gets UNKNOWN_FIELD. Fields every operation accepts are
// left alone; annotating those would be noise on every schema.
func annotateOperationScope(
	properties map[string]*jsonschema.Schema,
	branches []*jsonschema.Schema,
	opNames []string,
) {
	owners := make(map[string][]string, len(properties))
	for i, branch := range branches {
		for name := range branch.Properties {
			if name == "operation" {
				continue
			}
			owners[name] = append(owners[name], opNames[i])
		}
	}

	for name, prop := range properties {
		if name == "operation" {
			continue
		}
		accepted := owners[name]
		if len(accepted) == 0 || len(accepted) == len(opNames) {
			continue
		}
		scope := "operation=" + strings.Join(accepted, " or ") + " only"
		if others := slices.DeleteFunc(slices.Clone(opNames), func(name string) bool { return slices.Contains(accepted, name) }); len(others) < len(accepted) {
			scope = "not for operation=" + strings.Join(others, " or ")
		}
		if prop.Description == "" {
			prop.Description = scope + "."
			continue
		}
		prop.Description = scope + ". " + prop.Description
	}
}

// fieldTexts collects the descriptions of one field, by the operations that have it.
type fieldTexts struct {
	order      []string
	operations map[string][]string
}

func (f *fieldTexts) add(operation, text string) {
	if _, ok := f.operations[text]; !ok {
		f.order = append(f.order, text)
	}
	f.operations[text] = append(f.operations[text], operation)
}

// join returns the description, or if operations differ, that of each.
func (f *fieldTexts) join() string {
	if len(f.order) == 1 {
		return f.order[0]
	}
	parts := make([]string, len(f.order))
	for i, text := range f.order {
		parts[i] = strings.Join(f.operations[text], ", ") + ": " + strings.TrimSuffix(text, ".")
	}
	return strings.Join(parts, ". ")
}

// typeOnly returns a schema with nothing but the type, and that of the items of a list.
func typeOnly(schema *jsonschema.Schema) *jsonschema.Schema {
	if schema == nil {
		return nil
	}
	return &jsonschema.Schema{Type: schema.Type, Types: schema.Types, Items: typeOnly(schema.Items)}
}

func operationBranch(operation string, inputSchema *jsonschema.Schema) *jsonschema.Schema {
	opConst := any(operation)
	properties := map[string]*jsonschema.Schema{
		"operation": {Const: &opConst},
	}
	for name, prop := range inputSchema.Properties {
		if name != "operation" {
			properties[name] = typeOnly(prop)
		}
	}

	required := []string{"operation"}
	for _, field := range inputSchema.Required {
		if field == "operation" {
			continue
		}
		if !slices.Contains(required, field) {
			required = append(required, field)
		}
	}

	branch := &jsonschema.Schema{
		Type:       "object",
		Properties: properties,
		Required:   required,
	}
	if inputSchema.AdditionalProperties != nil {
		branch.AdditionalProperties = inputSchema.AdditionalProperties
	}
	return branch
}

// schemaForType infers a JSON schema for a Go input type.
func schemaForType[T any]() (*jsonschema.Schema, error) {
	return jsonschema.For[T](nil)
}

func expandContextDescription(onByDefault bool) string {
	if onByDefault {
		return "false leaves out the lines of file context around each match; on by default"
	}
	return "true includes lines of file context around each match; off by default"
}
