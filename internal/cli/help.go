package cli

import (
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
)

// helpData is the help of a command in the JSON envelope. Its arrays are never null.
type helpData struct {
	Command     string     `json:"command"`
	Usage       string     `json:"usage"`
	Purpose     string     `json:"purpose"`
	Help        string     `json:"help"`
	Subcommands []Example  `json:"subcommands"`
	Flags       []flagHelp `json:"flags"`
	Examples    []Example  `json:"examples"`
	GlobalFlags []flagHelp `json:"global_flags"`
}

// about is what the engine does, for the first line of the help that names no command.
const about = "plans, executes and reviews work through its own commands; every status belongs to the engine"

// topHelp is the help with no command named: what the engine is, its commands and its global flags.
func (c *call) topHelp(commands []*Command) int {
	data := helpData{
		Command:     c.program,
		Usage:       c.program + " <command> [flags]",
		Purpose:     about,
		Help:        "Run " + c.program + " <command> --help for one command.",
		Subcommands: []Example{}, Flags: []flagHelp{}, Examples: []Example{}, GlobalFlags: globalFlagHelp,
	}
	for _, cmd := range commands {
		data.Subcommands = append(data.Subcommands, Example{Args: strings.Join(cmd.Path, " "), What: cmd.Purpose})
	}
	if c.json {
		_ = c.succeed("help", data)
		return 0
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s — %s\n\nUsage:\n  %s\n\nCommands:\n", c.program, about, data.Usage)
	for _, sub := range data.Subcommands {
		fmt.Fprintf(&b, "  %s %s\n      %s\n", c.program, sub.Args, sub.What)
	}
	writeGlobalFlags(&b)
	fmt.Fprintf(&b, "\nRun %s <command> --help for one command.\n", c.program)
	// A stream that cannot be written to is not a failure of the command.
	_, _ = io.WriteString(c.opt.Stdout, b.String())
	return 0
}

// help is the help of one command (AR-REQ-1205): its purpose line, a plain explanation, what it
// takes, and its examples — at least two, which the table test of the command line holds it to.
func (c *call) help(commands []*Command, cmd *Command) int {
	set := newFlagSet()
	if cmd.Flags != nil {
		cmd.Flags(set)
	}
	data := helpData{
		Command:     cmd.Name(),
		Usage:       cmd.Usage(),
		Purpose:     cmd.Purpose,
		Help:        cmd.Help,
		Subcommands: []Example{}, Flags: set.help(), Examples: append([]Example{}, cmd.Examples...), GlobalFlags: globalFlagHelp,
	}
	for _, sub := range subcommands(commands, cmd.Path) {
		data.Subcommands = append(data.Subcommands, Example{Args: strings.Join(sub.Path, " "), What: sub.Purpose})
	}
	if c.json {
		_ = c.succeed("help", data)
		return 0
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n\nUsage:\n  %s", cmd.line(), cmd.Help, cmd.Usage())
	for _, flag := range data.Flags {
		b.WriteString(" " + flagWord(flag))
	}
	b.WriteString("\n")
	if len(data.Subcommands) > 0 {
		b.WriteString("\nSubcommands:\n")
		for _, sub := range data.Subcommands {
			fmt.Fprintf(&b, "  %s %s\n      %s\n", c.program, sub.Args, sub.What)
		}
	}
	if len(data.Flags) > 0 {
		b.WriteString("\nFlags:\n")
		for _, flag := range data.Flags {
			fmt.Fprintf(&b, "  %s\n      %s\n", flagWord(flag), flag.Use)
		}
	}
	b.WriteString("\nExamples:\n")
	for _, example := range data.Examples {
		fmt.Fprintf(&b, "  %s %s\n      %s\n", c.program, example.Args, example.What)
	}
	writeGlobalFlags(&b)
	_, _ = io.WriteString(c.opt.Stdout, b.String())
	return 0
}

// writeGlobalFlags lists the global flags at the end of a help text.
func writeGlobalFlags(b *strings.Builder) {
	b.WriteString("\nGlobal flags, on every command:\n")
	for _, flag := range globalFlagHelp {
		fmt.Fprintf(b, "  %s\n      %s\n", flagWord(flag), flag.Use)
	}
}

// JSONSchemas returns the published JSON Schemas of the machine output (04 §5, AR-REQ-1202): the
// envelope, the help, and the data of every command under the name the envelope gives it. Each is
// generated from the Go type that produces the output, so the two cannot drift apart.
func JSONSchemas() map[string]map[string]any {
	out := map[string]map[string]any{
		"envelope": schemaOf(reflect.TypeFor[Envelope](), "The one shape of the machine output."),
		"help":     schemaOf(reflect.TypeFor[helpData](), "The help of a command in the JSON envelope."),
	}
	for _, cmd := range tree {
		if cmd.Run != nil {
			out[cmd.Name()] = schemaOf(reflect.TypeOf(cmd.Data), "The data of the "+cmd.Name()+" command in the JSON envelope.")
		}
	}
	return out
}

// schemaOf derives the JSON Schema of a type by reflection, under a description.
func schemaOf(t reflect.Type, description string) map[string]any {
	schema := schemaNode(t)
	schema["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema["description"] = description
	return schema
}

// schemaNode is the schema of one type, with the keywords every validator of the standard reads:
// type, properties, required, additionalProperties and items. Nothing refers to another schema, so
// each published file stands alone.
func schemaNode(t reflect.Type) map[string]any {
	if t.Kind() == reflect.Pointer {
		return nullable(schemaNode(t.Elem()))
	}
	switch t.Kind() {
	case reflect.Struct:
		properties := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "" || name == "-" {
				continue
			}
			properties[name] = schemaNode(f.Type)
			if !strings.Contains(","+options+",", ",omitempty,") {
				required = append(required, name)
			}
		}
		sort.Strings(required)
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaNode(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaNode(t.Elem())}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	}
	// interface{}, and any type the engine does not produce: anything at all.
	return map[string]any{}
}

// nullable lets a schema accept null too, for a pointer that was not set.
func nullable(schema map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range schema {
		out[key] = value
	}
	if kind, ok := schema["type"].(string); ok {
		out["type"] = []string{kind, "null"}
	}
	return out
}

// flagWord is a flag as the help prints it: its name, and what it takes when it takes a value —
// nothing for one that is simply given.
func flagWord(flag flagHelp) string {
	if flag.Take == "true | false" {
		return "--" + flag.Name
	}
	return "--" + flag.Name + " " + flag.Take
}
