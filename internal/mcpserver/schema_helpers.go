// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// configuredSchema infers a JSON schema for an input type and fills in the
// defaults and limits of this server.
func configuredSchema[T any](cfg config.Config) (*jsonschema.Schema, error) {
	schema, err := schemaForType[T]()
	if err != nil {
		return nil, err
	}
	s := Service{cfg: cfg}
	limits := func(size int) string {
		if cfg.PageSizeMax <= 0 {
			return fmt.Sprintf("default %d", size)
		}
		return fmt.Sprintf("default %d, maximum %d", min(size, cfg.PageSizeMax), cfg.PageSizeMax)
	}
	mode, err := s.resolveResponseMode("")
	if err != nil {
		return nil, err
	}
	fill := strings.NewReplacer(
		"{page_size}", limits(s.pageSize(0)),
		"{file_page_size}", limits(filePageSize),
		"{response_mode}", "default "+mode,
		"{include_links}", fmt.Sprintf("default %t", s.includeLinks(nil)),
	)
	for _, prop := range schema.Properties {
		prop.Description = fill.Replace(prop.Description)
	}
	if prop := schema.Properties["expand_context"]; prop != nil {
		prop.Description = expandContextDescription(s.shouldExpandContext(nil) && mode != "compact")
	}
	return schema, nil
}

// inputSchemaForType infers a JSON schema for T with the configured defaults.
func inputSchemaForType[T any](cfg config.Config) any {
	schema, err := configuredSchema[T](cfg)
	if err != nil {
		panic(fmt.Sprintf("inputSchemaForType: %v", err))
	}
	data, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("marshal input schema: %v", err))
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		panic(fmt.Sprintf("unmarshal input schema: %v", err))
	}
	return out
}
