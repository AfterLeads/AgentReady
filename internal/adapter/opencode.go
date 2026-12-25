package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
)

// OpenCodePlugin is the optional part that adds the live guard plugin (adapter install opencode --with plugin).
const OpenCodePlugin = "plugin"

// OpenCodePluginPath is where OpenCode loads the project's plugins from.
const OpenCodePluginPath = ".opencode/plugins/agentready.ts"

// The places where a plugin template takes its values, each as a JavaScript literal: the engine's path, AgentReady's
// user folder and the chat commands.
const (
	enginePlaceholder   = "__AGENTREADY_ENGINE__"
	homePlaceholder     = "__AGENTREADY_HOME__"
	commandsPlaceholder = "__AGENTREADY_COMMANDS__"
)

// OpenCodePluginFile renders the plugin for an OpenCode major version ("1" or "2"): the template with the engine's
// absolute path, the user folder it uses and the commands the plugin answers.
func OpenCodePluginFile(kit fs.FS, format, engine, home string) ([]byte, error) {
	b, err := fs.ReadFile(kit, "plugins/opencode-v"+format+".ts")
	if err != nil {
		return nil, fmt.Errorf("no OpenCode plugin for version %s.x: %w", format, err)
	}
	type command struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	var list []command
	for _, c := range chatcmd.Commands {
		list = append(list, command{c.Full(), strings.TrimSpace(c.Summary + " " + c.Args)})
	}
	text := string(b)
	for _, v := range []struct {
		at    string
		value any
	}{{enginePlaceholder, engine}, {homePlaceholder, home}, {commandsPlaceholder, list}} {
		text = strings.Replace(text, v.at, jsLiteral(v.value), 1)
	}
	return []byte(text), nil
}

// jsLiteral writes a value as JavaScript reads it. "<" and ">" stay as they are, for a person who reads the file.
func jsLiteral(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // strings and lists of them only
	return strings.TrimSpace(b.String())
}

// OpenCodePluginFormat reads the format of a plugin file this package rendered: "1" or "2", "" for another file.
func OpenCodePluginFormat(data []byte) string {
	head, _, _ := strings.Cut(string(data), "\nimport ")
	for _, f := range []string{"1", "2"} {
		if strings.Contains(head, "For OpenCode "+f+".x.") {
			return f
		}
	}
	return ""
}

// OpenCodePermissions renders the OpenCode V2 permission rules from the guard policy. OpenCode
// matches a rule against the whole value, "*" also crossing "/", and the last matching rule wins; the adapter's
// rules are appended after the user's, so a deny here is not undone by a broader allow there. Paths are written both
// relative to the project and with a leading "*/", so absolute paths match as well.
func OpenCodePermissions(in Input) []OpenCodeRule {
	var out []OpenCodeRule
	for _, r := range policyRules(in.Rules) {
		switch r.kind {
		case "shell":
			out = append(out, OpenCodeRule{"shell", r.pattern + " *", "deny"})
		case "read":
			out = append(out, OpenCodeRule{"read", r.pattern, "deny"}, OpenCodeRule{"read", "*/" + r.pattern, "deny"})
		case "edit":
			p := in.VaultDir + "/" + strings.TrimSuffix(r.pattern, "**")
			if strings.HasSuffix(p, "/") {
				p += "*"
			}
			out = append(out, OpenCodeRule{"edit", p, "deny"}, OpenCodeRule{"edit", "*/" + p, "deny"})
		}
	}
	return out
}

// OpenCodeRule is one entry of OpenCode's ordered "permissions" list.
type OpenCodeRule struct{ Action, Resource, Effect string }

// OpenCodeConfig is the part of opencode.json the adapter owns: the instruction entry for the vault's AGENTREADY.md
// and the permission rules.
func OpenCodeConfig(in Input) []byte {
	root := &node{kind: 'o'}
	root.set("instructions", &node{kind: 'a', arr: []*node{jsonString(in.VaultDir + "/AGENTREADY.md")}})
	if in.OpenCodeMajor == "1" {
		root.set("permission", openCodePermission(in))
		return root.bytes()
	}
	perms := &node{kind: 'a', arr: []*node{}}
	for _, r := range OpenCodePermissions(in) {
		o := &node{kind: 'o'}
		o.set("action", jsonString(r.Action))
		o.set("resource", jsonString(r.Resource))
		o.set("effect", jsonString(r.Effect))
		perms.arr = append(perms.arr, o)
	}
	root.set("permissions", perms)
	return root.bytes()
}

// openCodePermission is the same rules in the form of OpenCode 1.x: per tool, an object of patterns whose last match
// wins.
func openCodePermission(in Input) *node {
	out := &node{kind: 'o'}
	for _, r := range OpenCodePermissions(in) {
		name := r.Action
		if name == "shell" {
			name = "bash"
		}
		if out.get(name) == nil {
			out.set(name, &node{kind: 'o'})
		}
		out.get(name).set(r.Resource, jsonString(r.Effect))
	}
	return out
}

// OpenCodeConfigMajor reads which OpenCode version a fragment that OpenCodeConfig rendered is for.
func OpenCodeConfigMajor(fragment []byte) string {
	if root, err := parseJSON(fragment); err == nil && root.get("permission") != nil {
		return "1"
	}
	return "2"
}

// openCodeCommand is a thin slash command that loads the matching skill, for clients that do not list skills as
// slash commands.
func openCodeCommand(s *Skill) []byte {
	var b strings.Builder
	b.WriteString("---\ndescription: " + yamlString(firstSentence(s.Description)) + "\n---\n")
	b.WriteString("Load the skill `" + s.Name + "` and follow it.\n")
	return []byte(b.String())
}

// firstSentence keeps a command description short: OpenCode shows it in its command list.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i+1]
	}
	return s
}

func init() {
	Register(&Tool{Name: ToolOpenCode, Summary: "OpenCode (skills, commands and subagents in .opencode/, instructions and permission rules in opencode.json; the live guard plugin with --with plugin)",
		Matrix: []string{"active", "active", "instructions entry", "native + commands", "subagent", "permission rules; plugin (with plugin)", "plugin (with plugin)",
			"its commands only, plugin (with plugin)", "plugin (with plugin)", "plugin (with plugin), else first command", "plugin (with plugin)"},
		ChatOption: OpenCodePlugin,
		Options: map[string]string{
			OpenCodePlugin: "the live guard plugin in .opencode/plugins/ that sends tool calls through the guard and runs the stop gates (written only when its self-test passes)",
		},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".opencode/skills")
			if err != nil {
				return nil, err
			}
			k, _ := Load(in.Kit)
			for _, name := range SkillNames {
				if s := k.Skill(name); s != nil {
					files = append(files, File{Path: ".opencode/commands/" + name + ".md", Data: openCodeCommand(s), Mode: ModeWhole})
				}
			}
			if !in.With(OpenCodePlugin) || in.PluginFormat == "" {
				// The plugin runs the chat commands itself, and a file of the same name would hide them. Without it the file
				// says what the person can do instead.
				for _, c := range chatcmd.Commands {
					files = append(files, File{Path: ".opencode/commands/" + c.Full() + ".md", Data: chatCommandFile(c, "", "$ARGUMENTS"), Mode: ModeWhole})
				}
			}
			roles := append([]*Role{}, k.Roles...)
			sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
			opt := in.Roles
			opt.OpenCodeMajor = in.OpenCodeMajor
			for _, r := range roles {
				if b, ok := RenderRole(r, ToolOpenCode, opt); ok {
					files = append(files, File{Path: RolePath(ToolOpenCode, r), Data: b, Mode: ModeWhole})
				}
			}
			files = append(files, File{Path: "opencode.json", Data: OpenCodeConfig(in), Mode: ModeJSON, Alt: OpenCodeAlt,
				AltData: func(user, second []byte) []byte { return CarryOpenCodeWords(user, second, OpenCodeConfig(in)) }})
			// The engine sets PluginFormat only when the plugin's self-test passed.
			if in.With(OpenCodePlugin) && in.PluginFormat != "" {
				b, err := OpenCodePluginFile(in.Kit, in.PluginFormat, in.Engine, in.Home)
				if err != nil {
					return nil, err
				}
				files = append(files, File{Path: OpenCodePluginPath, Data: b, Mode: ModeWhole})
			}
			return files, nil
		}})
}
