package main

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/eventlog"
)

// schemaDoc describes one generated JSON Schema: the Go type it is built from and a description for every field,
// keyed by "<GoType>.<json name>". A field without a description is a gap the generator refuses to publish.
type schemaDoc struct {
	File  string
	Title string
	Type  reflect.Type
}

func schemaDocs() []schemaDoc {
	return []schemaDoc{
		{"docs/reference/schemas/envelope.json", "agentready --json output", reflect.TypeFor[cli.Envelope]()},
		{"docs/reference/schemas/event.json", "agentready worklog event", reflect.TypeFor[eventlog.Event]()},
	}
}

var fieldDescriptions = map[string]string{
	"Envelope.ok":       "True when the command succeeded.",
	"Envelope.command":  "The command path with dots between words, for example session.start.",
	"Envelope.version":  "The agentready version that answered.",
	"Envelope.api":      "The version of this envelope. It changes only when a field is removed or changes meaning.",
	"Envelope.data":     "The command's result. Its shape depends on the command; null when the command refused.",
	"Envelope.warnings": "Problems that did not stop the command. Always present, possibly empty.",
	"Envelope.error":    "Why the command refused or failed, or null on success.",
	"Error.code":        "The stable message code, for example AR-E0001. messages.md lists every code.",
	"Error.category":    "The exit category. exit-codes.md maps each category to its exit code.",
	"Error.what":        "What went wrong, in one sentence.",
	"Error.why":         "Why it matters or what caused it.",
	"Error.do":          "The next step that resolves it.",
	"Error.details":     "Extra machine-readable facts about the refusal.",
	"Warning.code":      "The stable message code.",
	"Warning.message":   "The warning in plain words.",
	"Event.v":           "The event format version.",
	"Event.seq":         "The position of the event in the worklog, starting at 1.",
	"Event.ts":          "When the engine recorded the event, in UTC with milliseconds.",
	"Event.type":        "The event type. events.md lists every type.",
	"Event.actor":       "Who caused the event.",
	"Event.subject":     "The identifiers the event is about, such as session or task.",
	"Event.data":        "Type-specific facts. events.md lists them for each type.",
	"Event.git":         "Where the repository stood when the event happened.",
	"Event.key":         "An idempotency key, when the command was given one.",
	"Event.prev":        "The hash of the previous event, or 64 zeros for the first.",
	"Event.hash":        "sha256: and the hex SHA-256 of the canonical JSON of this event without hash.",
	"Actor.role":        "implementer, reviewer or human.",
	"Actor.session":     "The session that acted, if any.",
	"Actor.tool":        "The agent tool, for example claude-code.",
	"Actor.model":       "The model the tool reported, if any.",
	"Actor.os_user":     "The operating-system user that ran the command.",
	"Git.worktree":      "The worktree name, main for the primary checkout.",
	"Git.branch":        "The checked-out branch.",
	"Git.head":          "The commit at HEAD.",
	"Git.dirty":         "True when the worktree had uncommitted changes.",
}

// schemaFor builds a JSON Schema (draft 2020-12) for t. undocumented collects fields without a description.
func schemaFor(d schemaDoc, desc map[string]string, undocumented *[]string) map[string]any {
	s := typeSchema(d.Type, desc, undocumented)
	s["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	s["title"] = d.Title
	return s
}

func typeSchema(t reflect.Type, desc map[string]string, undocumented *[]string) map[string]any {
	nullable := false
	if t.Kind() == reflect.Pointer {
		t, nullable = t.Elem(), true
	}
	var s map[string]any
	switch t.Kind() {
	case reflect.Bool:
		s = map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		s = map[string]any{"type": "integer"}
	case reflect.String:
		s = map[string]any{"type": "string"}
	case reflect.Slice:
		s = map[string]any{"type": "array", "items": typeSchema(t.Elem(), desc, undocumented)}
	case reflect.Map:
		s = map[string]any{"type": "object", "additionalProperties": typeSchema(t.Elem(), desc, undocumented)}
	case reflect.Interface:
		s = map[string]any{}
	case reflect.Struct:
		props := map[string]any{}
		var required []string
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			p := typeSchema(f.Type, desc, undocumented)
			key := t.Name() + "." + name
			if text := desc[key]; text != "" {
				p["description"] = text
			} else {
				*undocumented = append(*undocumented, key)
			}
			props[name] = p
			if !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		sort.Strings(required)
		s = map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	default:
		s = map[string]any{}
	}
	if nullable {
		if typ, ok := s["type"].(string); ok {
			s["type"] = []string{typ, "null"}
		}
	}
	return s
}

// schemaGaps lists the schema fields that have no description.
func schemaGaps(docs []schemaDoc, desc map[string]string) []string {
	var out []string
	for _, d := range docs {
		var missing []string
		schemaFor(d, desc, &missing)
		for _, k := range missing {
			out = append(out, "schema field "+k+" ("+d.File+") has no description")
		}
	}
	return out
}

func schemaGenerator(d schemaDoc) func() string {
	return func() string {
		var ignored []string
		b, _ := json.MarshalIndent(schemaFor(d, fieldDescriptions, &ignored), "", "  ")
		return string(b) + "\n"
	}
}
