package config

import (
	"reflect"
	"strings"
)

// JSONSchema derives the published JSON Schema of the configuration from the model by reflection —
// the same walk that drives the strict decoder, so the schema, the defaults and the diagnostics can
// never drift apart. Enumerated values are enforced by Validate, not by the schema.
func JSONSchema() map[string]any {
	spec := buildSpec(reflect.TypeFor[Config]())
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"title":                "AgentReady configuration",
		"description":          "Every key carries its default; omitted keys take it (03 §2).",
		"type":                 "object",
		"additionalProperties": false,
		"properties":           schemaProperties(reflect.TypeFor[Config](), spec),
	}
}

func schemaProperties(t reflect.Type, spec typeSpec) map[string]any {
	props := map[string]any{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		props[name] = schemaNode(f.Type, spec.subs[name])
	}
	return props
}

func schemaNode(t reflect.Type, spec typeSpec) map[string]any {
	node := map[string]any{}
	switch spec.kind {
	case kindString:
		node["type"] = "string"
	case kindInt:
		node["type"] = "integer"
	case kindBool:
		node["type"] = "boolean"
	case kindSequence:
		node["type"] = "array"
		node["items"] = schemaNode(t.Elem(), *spec.item)
	case kindMapping:
		if t.Kind() == reflect.Map {
			node["type"] = "object"
			node["additionalProperties"] = schemaNode(t.Elem(), *spec.item)
			return node
		}
		node["type"] = "object"
		node["additionalProperties"] = false
		node["properties"] = schemaProperties(t, spec)
	}
	return node
}
