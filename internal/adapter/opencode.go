package adapter

import (
	"sort"
	"strings"
)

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
	perms := &node{kind: 'a', arr: []*node{}}
	for _, r := range OpenCodePermissions(in) {
		o := &node{kind: 'o'}
		o.set("action", jsonString(r.Action))
		o.set("resource", jsonString(r.Resource))
		o.set("effect", jsonString(r.Effect))
		perms.arr = append(perms.arr, o)
	}
	root := &node{kind: 'o'}
	root.set("instructions", &node{kind: 'a', arr: []*node{jsonString(in.VaultDir + "/AGENTREADY.md")}})
	root.set("permissions", perms)
	return root.bytes()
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
	Register(&Tool{Name: ToolOpenCode, Summary: "OpenCode (skills, commands and subagents in .opencode/, instructions and permission rules in opencode.json)",
		Matrix: []string{"active", "active", "instructions entry", "native + commands", "subagent", "permission rules", "—", "—", "first command", "—"},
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
			roles := append([]*Role{}, k.Roles...)
			sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
			for _, r := range roles {
				if b, ok := RenderRole(r, ToolOpenCode, in.Roles); ok {
					files = append(files, File{Path: RolePath(ToolOpenCode, r), Data: b, Mode: ModeWhole})
				}
			}
			files = append(files, File{Path: "opencode.json", Data: OpenCodeConfig(in), Mode: ModeJSON, Alt: ".opencode/opencode.json"})
			return files, nil
		}})
}
