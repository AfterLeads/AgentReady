package config

import (
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/core"
	"go.yaml.in/yaml/v4"
)

// Load reads path strictly (AR-REQ-0107): unknown keys and wrong value types are errors carrying
// file, line and column (AR-AC-01071, exit code 3); omitted keys keep their documented defaults.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, derr := Decode(data)
	if derr != nil {
		if ce, ok := derr.(*core.Error); ok && ce.File == "" {
			ce.File = path
		}
		return Config{}, derr
	}
	return cfg, nil
}

// Decode decodes the canonical configuration bytes strictly onto the defaults.
func Decode(data []byte) (Config, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return Config{}, &core.Error{Code: core.ExitConfigInvalid, Op: "decode config.yaml",
			Msg: firstYamlLine(err.Error())}
	}
	if root.Kind == 0 {
		return Defaults(), nil // an empty file is all defaults
	}
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = *root.Content[0] // the document node wraps the actual mapping
	}
	spec := buildSpec(reflect.TypeFor[Config]())
	if diags := walk(&root, spec, ""); len(diags) > 0 {
		n := diags[0]
		return Config{}, &core.Error{Code: core.ExitConfigInvalid, Op: "decode config.yaml",
			Msg: n.msg, File: "", Line: n.line, Col: n.col}
	}
	cfg := Defaults()
	var parsed Config
	if err := root.Decode(&parsed); err != nil {
		return Config{}, &core.Error{Code: core.ExitConfigInvalid, Op: "decode config.yaml", Msg: err.Error()}
	}
	mergeFields(reflect.ValueOf(&cfg).Elem(), reflect.ValueOf(&parsed).Elem())
	return cfg, nil
}

func firstYamlLine(msg string) string {
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		return msg[:i]
	}
	return msg
}

// diagnostic carries the node position of one strictness violation.
type diagnostic struct {
	msg  string
	line int
	col  int
}

// walk validates node against spec recursively: unknown keys and scalar-kind mismatches are
// diagnostics with the exact position of the offending node.
func walk(node *yaml.Node, spec typeSpec, path string) []diagnostic {
	var out []diagnostic
	where := func(n *yaml.Node, format string, args ...any) diagnostic {
		return diagnostic{msg: fmt.Sprintf(format, args...) + suffix(path), line: n.Line, col: n.Column}
	}
	switch spec.kind {
	case kindMapping:
		if node.Kind != yaml.MappingNode {
			out = append(out, where(node, "expected a mapping, found %s", kindName(node)))
			return out
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode, valNode := node.Content[i], node.Content[i+1]
			sub, ok := spec.subs[keyNode.Value]
			if !ok && spec.openKeys {
				out = append(out, walk(valNode, *spec.item, path+"."+keyNode.Value)...)
				continue
			}
			if !ok {
				out = append(out, where(keyNode, "unknown key %q", keyNode.Value))
				continue
			}
			out = append(out, walk(valNode, sub, path+"."+keyNode.Value)...)
		}
	case kindSequence:
		if node.Kind != yaml.SequenceNode {
			out = append(out, where(node, "expected a list, found %s", kindName(node)))
			return out
		}
		for _, item := range node.Content {
			out = append(out, walk(item, *spec.item, path)...)
		}
	default:
		if node.Kind != yaml.ScalarNode {
			out = append(out, where(node, "expected %s, found %s", spec.kind, kindName(node)))
			return out
		}
		if !scalarOK(node, spec.kind) {
			out = append(out, where(node, "expected %s, found %s", spec.kind, kindName(node)))
		}
	}
	return out
}

func suffix(path string) string {
	if path == "" {
		return ""
	}
	return " (at " + strings.TrimPrefix(path, ".") + ")"
}

func kindName(node *yaml.Node) string {
	switch node.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	case yaml.ScalarNode:
		return "a scalar of type " + node.Tag
	}
	return "an unknown node"
}

func scalarOK(node *yaml.Node, k kind) bool {
	switch k {
	case kindString:
		return node.Tag == "!!str"
	case kindInt:
		return node.Tag == "!!int"
	case kindBool:
		return node.Tag == "!!bool"
	}
	return true
}

// typeSpec describes one node of the configuration schema, derived from the model by reflection so
// the strict walk, the defaults and the generated JSON schema can never drift apart.
type typeSpec struct {
	kind     kind
	subs     map[string]typeSpec
	openKeys bool
	item     *typeSpec
}

type kind int

const (
	kindString kind = iota
	kindInt
	kindBool
	kindMapping
	kindSequence
)

func kindNameOfType(t reflect.Type) kind {
	switch t.Kind() {
	case reflect.String:
		return kindString
	case reflect.Int:
		return kindInt
	case reflect.Bool:
		return kindBool
	case reflect.Slice:
		return kindSequence
	case reflect.Struct:
		return kindMapping
	case reflect.Map:
		return kindMapping
	}
	return kindString
}

func (k kind) String() string { return kindNameValue(k) }

func kindNameValue(k kind) string {
	switch k {
	case kindString:
		return "a string"
	case kindInt:
		return "an integer"
	case kindBool:
		return "a boolean"
	case kindMapping:
		return "a mapping"
	case kindSequence:
		return "a list"
	}
	return "a value"
}

func (t typeSpec) String() string { return kindNameValue(t.kind) }

// buildSpec derives the schema of t from its yaml tags.
func buildSpec(t reflect.Type) typeSpec {
	spec := typeSpec{kind: kindNameOfType(t)}
	switch spec.kind {
	case kindSequence:
		item := buildSpec(t.Elem())
		spec.item = &item
	case kindMapping:
		if t.Kind() == reflect.Map {
			spec.openKeys = true
			item := buildSpec(t.Elem())
			spec.item = &item
			return spec
		}
		spec.subs = map[string]typeSpec{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := strings.Split(f.Tag.Get("yaml"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			spec.subs[name] = buildSpec(f.Type)
		}
	}
	return spec
}

// mergeFields copies every non-zero field of src onto dst (dst starts as the defaults), recursing
// into structs; lists and maps replace wholesale when present.
func mergeFields(dst, src reflect.Value) {
	for i := 0; i < src.NumField(); i++ {
		s, d := src.Field(i), dst.Field(i)
		if !s.IsValid() || !d.CanSet() {
			continue
		}
		switch s.Kind() {
		case reflect.Struct:
			mergeFields(d, s)
		case reflect.Slice, reflect.Map:
			if s.Len() > 0 {
				d.Set(s)
			}
		default:
			if !s.IsZero() {
				d.Set(s)
			}
		}
	}
}
