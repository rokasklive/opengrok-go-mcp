// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type compactValidator struct {
	tools map[string]compactToolValidation
}

type compactToolValidation struct {
	enabled    []string
	operations map[string]operationValidation
}

type operationValidation struct {
	required []string
	fields   map[string]fieldValidation
}

type fieldValidation struct {
	kind       reflect.Kind
	elemKind   reflect.Kind
	slice      bool
	acceptNull bool
	expected   string
}

func (v *compactValidator) registerOperations(toolName string, operations []string, inputTypes map[string]reflect.Type) {
	if len(operations) == 0 {
		return
	}
	if v.tools == nil {
		v.tools = make(map[string]compactToolValidation)
	}
	tool := compactToolValidation{
		enabled:    append([]string(nil), operations...),
		operations: make(map[string]operationValidation, len(operations)),
	}
	for _, operation := range operations {
		inputType := inputTypes[operation]
		tool.operations[operation] = validationForType(inputType)
	}
	v.tools[toolName] = tool
}

// registerTool is for a tool that is one operation, without a name.
func (v *compactValidator) registerTool(toolName string, inputType reflect.Type) {
	v.registerOperations(toolName, []string{""}, map[string]reflect.Type{"": inputType})
}

func validationForType(inputType reflect.Type) operationValidation {
	for inputType != nil && inputType.Kind() == reflect.Pointer {
		inputType = inputType.Elem()
	}
	out := operationValidation{fields: map[string]fieldValidation{}}
	if inputType == nil || inputType.Kind() != reflect.Struct {
		return out
	}
	for i := 0; i < inputType.NumField(); i++ {
		field := inputType.Field(i)
		name := jsonFieldName(field)
		if name == "" || name == "-" {
			continue
		}
		out.fields[name] = fieldValidationForType(field.Type)
		if fieldRequired(field) {
			out.required = append(out.required, name)
		}
	}
	return out
}

func fieldRequired(field reflect.StructField) bool {
	tag, ok := field.Tag.Lookup("json")
	if !ok {
		return true
	}
	name, opts, _ := strings.Cut(tag, ",")
	if name == "-" {
		return false
	}
	for _, opt := range strings.Split(opts, ",") {
		if opt == "omitempty" {
			return false
		}
	}
	return true
}

func fieldValidationForType(fieldType reflect.Type) fieldValidation {
	acceptNull := false
	for fieldType.Kind() == reflect.Pointer {
		acceptNull = true
		fieldType = fieldType.Elem()
	}
	if fieldType == reflect.TypeFor[json.RawMessage]() {
		return fieldValidation{acceptNull: true, expected: "JSON"}
	}
	if fieldType.Kind() == reflect.Slice {
		elem := fieldType.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		return fieldValidation{
			kind:       fieldType.Kind(),
			elemKind:   elem.Kind(),
			slice:      true,
			acceptNull: true, // the schema allows it
			expected:   expectedTypeName(fieldType.Kind(), elem.Kind()),
		}
	}
	return fieldValidation{
		kind:       fieldType.Kind(),
		acceptNull: acceptNull,
		expected:   expectedTypeName(fieldType.Kind(), reflect.Invalid),
	}
}

func expectedTypeName(kind reflect.Kind, elemKind reflect.Kind) string {
	if kind == reflect.Slice {
		return "array of " + expectedTypeName(elemKind, reflect.Invalid) + "s"
	}
	switch kind {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	default:
		return "JSON " + kind.String()
	}
}

func (v *compactValidator) middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
				if body, ok := v.validate(call.Params); ok {
					return structuredToolErrorBodyResult(body)
				}
			}
			return next(ctx, method, req)
		}
	}
}

func (v *compactValidator) validate(params *mcp.CallToolParamsRaw) (ToolErrorBody, bool) {
	tool, ok := v.tools[params.Name]
	if !ok {
		return ToolErrorBody{}, false
	}

	args := map[string]json.RawMessage{}
	if len(params.Arguments) > 0 {
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return ToolErrorBody{}, false
		}
	}

	if op, ok := tool.operations[""]; ok {
		return op.validate("", args, nil)
	}

	operationRaw, ok := args["operation"]
	if !ok {
		return missingRequiredFieldBody("", "operation", nil), true
	}
	operation, ok := rawString(operationRaw)
	if !ok {
		return invalidFieldTypeBody("operation", "string", jsonTypeName(operationRaw)), true
	}
	op, ok := tool.operations[operation]
	if !ok {
		return v.unknownOperationBody(params.Name, operation), true
	}
	delete(args, "operation")
	return op.validate(operation, args, tool.operations)
}

// validate checks the arguments of one operation. others are the operations of the
// same tool.
func (op operationValidation) validate(operation string, args map[string]json.RawMessage, others map[string]operationValidation) (ToolErrorBody, bool) {
	// Unknown fields present in the call (excluding the operation discriminator),
	// sorted for deterministic reporting. Surfaced both as the standalone
	// UNKNOWN_FIELD error and folded into a MISSING_REQUIRED_FIELD error so an
	// agent that mistyped a field AND dropped a required one (e.g. offset/limit
	// instead of file_path) learns both causes at once instead of chasing them
	// one round-trip at a time.
	var unknownFields []string
	for field := range args {
		if _, known := op.fields[field]; !known {
			unknownFields = append(unknownFields, field)
		}
	}
	sort.Strings(unknownFields)

	for _, field := range op.required {
		if _, ok := args[field]; !ok {
			return op.missingFieldBody(operation, field, unknownFields, others), true
		}
	}

	for field, raw := range args {
		validation, ok := op.fields[field]
		if !ok {
			continue
		}
		if !validation.valid(raw) {
			return invalidFieldTypeBody(field, validation.expected, jsonTypeName(raw)), true
		}
	}
	if len(unknownFields) > 0 {
		return op.unknownFieldBody(operation, unknownFields, others), true
	}

	return ToolErrorBody{}, false
}

func (op operationValidation) fieldNames() []string {
	names := make([]string, 0, len(op.fields))
	for name := range op.fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func rawString(raw json.RawMessage) (string, bool) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return value, true
}

func (v fieldValidation) valid(raw json.RawMessage) bool {
	decoded, ok := decodeJSONValue(raw)
	if !ok {
		return true
	}
	if decoded == nil {
		return v.acceptNull
	}
	if v.slice {
		values, ok := decoded.([]any)
		if !ok {
			return false
		}
		for _, value := range values {
			if !kindMatches(value, v.elemKind) {
				return false
			}
		}
		return true
	}
	return kindMatches(decoded, v.kind)
}

func decodeJSONValue(raw json.RawMessage) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

func kindMatches(value any, kind reflect.Kind) bool {
	switch kind {
	case reflect.String:
		_, ok := value.(string)
		return ok
	case reflect.Bool:
		_, ok := value.(bool)
		return ok
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		if _, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return true
		}
		// The SDK reads 10.0 and 1e1 as integers too.
		f, err := n.Float64()
		return err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<53
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseUint(n.String(), 10, 64)
		return err == nil
	case reflect.Float32, reflect.Float64:
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseFloat(n.String(), 64)
		return err == nil
	default:
		return true
	}
}

func jsonTypeName(raw json.RawMessage) string {
	value, ok := decodeJSONValue(raw)
	if !ok {
		return "invalid JSON"
	}
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

func missingRequiredFieldBody(operation string, field string, unknownFields []string) ToolErrorBody {
	message := fmt.Sprintf("Missing required field %q.", field)
	suggestion := fmt.Sprintf("Provide %s.", field)
	if operation != "" {
		message = fmt.Sprintf("Operation %q is missing required field %q.", operation, field)
		suggestion = fmt.Sprintf("operation %s requires %s.", operation, field)
	}
	details := map[string]any{
		"operation": operation,
		"field":     field,
	}
	if len(unknownFields) > 0 {
		joined := strings.Join(unknownFields, ", ")
		message += fmt.Sprintf(" Not accepted: %s.", joined)
		suggestion += fmt.Sprintf(" Leave out %s.", joined)
		details["unknown_fields"] = unknownFields
	}
	return ToolErrorBody{
		ErrorCode:  codeMissingRequiredField,
		Message:    message,
		Suggestion: suggestion,
		Details:    details,
	}
}

func invalidFieldTypeBody(field string, expected string, got string) ToolErrorBody {
	return ToolErrorBody{
		ErrorCode:  codeInvalidFieldType,
		Message:    fmt.Sprintf("Invalid type for field %q: got %s, want %s.", field, got, expected),
		Suggestion: fmt.Sprintf("%s must be %s; got %s.", field, expected, got),
		Details: map[string]any{
			"field":    field,
			"expected": expected,
			"got":      got,
		},
	}
}

func (op operationValidation) unknownFieldBody(operation string, unknownFields []string, others map[string]operationValidation) ToolErrorBody {
	field := unknownFields[0]
	knownFields := op.fieldNames()
	message := fmt.Sprintf("Unknown field %q", field)
	accepts := "Accepted fields"
	if operation != "" {
		message += fmt.Sprintf(" for operation %q", operation)
		accepts += " of " + operation
	}
	details := map[string]any{
		"operation":    operation,
		"field":        field,
		"known_fields": knownFields,
	}
	if len(unknownFields) > 1 {
		message += fmt.Sprintf(". All unknown fields: %s", strings.Join(unknownFields, ", "))
		details["unknown_fields"] = unknownFields
	}
	return ToolErrorBody{
		ErrorCode:  codeUnknownField,
		Message:    op.fixes(operation, unknownFields, others) + message + ".",
		Suggestion: accepts + ": " + strings.Join(knownFields, ", ") + ".",
		Details:    details,
	}
}

func (op operationValidation) missingFieldBody(operation, field string, unknownFields []string, others map[string]operationValidation) ToolErrorBody {
	body := missingRequiredFieldBody(operation, field, unknownFields)
	body.Message = op.fixes(operation, unknownFields, others) + body.Message
	return body
}

// similarFields has names that agents know from other tools, or from other operations,
// and what may be meant. The first that the operation accepts is suggested.
var similarFields = map[string][]string{
	"limit":        {"page_size", "end_line"},
	"offset":       {"start_line", "cursor"},
	"count":        {"page_size"},
	"max_results":  {"page_size"},
	"max_count":    {"page_size"},
	"head_limit":   {"page_size"},
	"page_size":    {"max_results", "end_line"},
	"page":         {"cursor"},
	"next_cursor":  {"cursor"},
	"path":         {"file_path", "path_prefix"},
	"file":         {"file_path", "path_prefix", "path"},
	"filename":     {"file_path", "path_prefix", "path"},
	"file_path":    {"path_prefix", "path"},
	"path_prefix":  {"file_path", "path"},
	"directory":    {"path_prefix", "path", "file_path"},
	"exclude":      {"path_exclude"},
	"line":         {"line_number", "start_line"},
	"start":        {"start_line"},
	"end":          {"end_line"},
	"before":       {"lines_before"},
	"after":        {"lines_after"},
	"lines_before": {"before"},
	"lines_after":  {"after"},
	"query":        {"symbol"},
	"pattern":      {"query", "symbol"},
	"regex":        {"query", "symbol"},
	"name":         {"symbol", "query"},
	"symbol":       {"query"},
	"project":      {"projects"},
	"projects":     {"project"},
	"language":     {"file_type"},
}

// fixes says what to send instead of unknown fields. It is empty if nothing is
// known, and otherwise ends with a space.
func (op operationValidation) fixes(operation string, unknownFields []string, others map[string]operationValidation) string {
	var fixes []string
	for _, field := range unknownFields {
		fix := ""
		if i := slices.IndexFunc(similarFields[field], func(name string) bool { _, ok := op.fields[name]; return ok }); i >= 0 {
			fix = fmt.Sprintf("Use %s instead of %s.", similarFields[field][i], field)
			if _, ok := op.fields["end_line"]; ok && slices.Contains([]string{"limit", "offset", "page_size"}, field) {
				fix = "Use start_line and end_line, which are both line numbers, to read a part of a file."
			}
		} else {
			var accepting []string
			for name, other := range others {
				if _, ok := other.fields[field]; ok && name != operation {
					accepting = append(accepting, "operation="+name)
				}
			}
			sort.Strings(accepting)
			if len(accepting) > 0 {
				fix = fmt.Sprintf("Only %s accepts %s.", strings.Join(accepting, " or "), field)
			}
		}
		if fix != "" && !slices.Contains(fixes, fix) {
			fixes = append(fixes, fix)
		}
	}
	if len(fixes) == 0 {
		return ""
	}
	return strings.Join(fixes, " ") + " "
}

// operationAlternative is an enabled operation that does what an operation
// that is off would do, where OpenGrok offers no such function.
type operationAlternative struct {
	tool      string
	operation string
	text      string
}

// operationAlternatives maps an operation that a server can have off to one
// that can do the same. The alternative is named only when the server has it.
var operationAlternatives = map[string]map[string]operationAlternative{
	"opengrok_projects": {
		"files": {
			tool:      "opengrok_search",
			operation: "code",
			text:      "Use opengrok_search with operation=code and mode=path to find files.",
		},
	},
}

// alternativeForOff names an enabled operation that does the same as one that
// is off, or returns "" when none is enabled.
func (v *compactValidator) alternativeForOff(tool, operation string) string {
	alternative, ok := operationAlternatives[tool][operation]
	if !ok {
		return ""
	}
	if !slices.Contains(v.tools[alternative.tool].enabled, alternative.operation) {
		return ""
	}

	return alternative.text
}

func (v *compactValidator) unknownOperationBody(tool string, operation string) ToolErrorBody {
	enabled := v.tools[tool].enabled
	message := fmt.Sprintf("Operation %q is not valid for %s.", operation, tool)
	alternative := ""
	if _, known := compactOperationBlurbs[tool][operation]; known {
		message = fmt.Sprintf("Operation %q of %s is off on this server.", operation, tool)
		if text := v.alternativeForOff(tool, operation); text != "" {
			alternative = text + " "
		}
	}
	return ToolErrorBody{
		ErrorCode: codeUnknownOperation,
		Message:   message,
		Suggestion: fmt.Sprintf(
			"Enabled operations: %s. %sThe resource opengrok://capabilities says why others are off and how to enable them.",
			strings.Join(enabled, ", "), alternative,
		),
		Details: map[string]any{
			"tool":               tool,
			"operation":          operation,
			"enabled_operations": enabled,
		},
	}
}
