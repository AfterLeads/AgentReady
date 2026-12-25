// Package adapter holds the kit (the canonical skills and agent roles), its lint rules and the files it
// renders into a vault; the per-tool adapters build on it.
package adapter

import (
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// SkillNames are the five canonical skills, in the order the root file and the index list them.
var SkillNames = []string{"agentready-context", "agentready-plan", "agentready-start", "agentready-resume", "agentready-review"}

// RoleNames are the four agent roles.
var RoleNames = []string{"agentready-reviewer", "agentready-implementer", "agentready-explorer", "agentready-tester"}

// Limits of the skill format, from the Agent Skills format.
const (
	MaxNameChars        = 64
	MaxDescriptionChars = 1024
	MaxBodyLines        = 500
)

// Command is one command of the engine's command tree, for the command check.
type Command struct {
	Path    string
	Mutates bool
}

// Skill is one parsed skill.
type Skill struct {
	Name         string            `yaml:"name" json:"name"`
	Description  string            `yaml:"description" json:"description"`
	License      string            `yaml:"license,omitempty" json:"license,omitempty"`
	AllowedTools string            `yaml:"allowed-tools,omitempty" json:"allowed_tools,omitempty"`
	Metadata     map[string]string `yaml:"metadata,omitempty" json:"metadata,omitempty"`
	Dir          string            `yaml:"-" json:"dir"`
	Body         string            `yaml:"-" json:"-"`
	BodyLine     int               `yaml:"-" json:"-"` // the file line the body starts on
	References   []string          `yaml:"-" json:"references,omitempty"`
}

// Role is one parsed agent role.
type Role struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
	Tools       string `yaml:"tools" json:"tools"`
	Skill       string `yaml:"skill" json:"skill"`
	Model       string `yaml:"model" json:"model"`
	File        string `yaml:"-" json:"file"`
	Body        string `yaml:"-" json:"-"`
}

// Kit is a parsed kit.
type Kit struct {
	Skills []*Skill
	Roles  []*Role
}

// Problem is one kit lint finding.
type Problem struct {
	Rule string `json:"rule"`
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	Msg  string `json:"message"`
}

func splitFrontmatter(data string) (front, body string, bodyLine int, ok bool) {
	s := strings.ReplaceAll(data, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return "", s, 1, false
	}
	end := strings.Index(s[4:], "\n---\n")
	if end < 0 {
		return "", s, 1, false
	}
	front = s[4 : 4+end]
	body = s[4+end+5:]
	return front, body, strings.Count(s[:4+end+5], "\n") + 1, true
}

// Load parses the kit under fsys (skills/<name>/SKILL.md, agents/<role>.md). Files that cannot be parsed are
// reported as problems.
func Load(fsys fs.FS) (*Kit, []Problem) {
	k := &Kit{}
	var ps []Problem
	dirs, _ := fs.ReadDir(fsys, "skills")
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		file := path.Join("skills", d.Name(), "SKILL.md")
		b, err := fs.ReadFile(fsys, file)
		if err != nil {
			ps = append(ps, Problem{"KIT-FORMAT", file, 0, "the skill directory has no SKILL.md"})
			continue
		}
		front, body, line, ok := splitFrontmatter(string(b))
		sk := &Skill{Dir: d.Name(), Body: body, BodyLine: line}
		if !ok || yaml.Unmarshal([]byte(front), sk) != nil {
			ps = append(ps, Problem{"KIT-FORMAT", file, 1, "the frontmatter is missing or not valid YAML"})
		}
		refs, _ := fs.ReadDir(fsys, path.Join("skills", d.Name(), "references"))
		for _, r := range refs {
			if !r.IsDir() {
				sk.References = append(sk.References, "references/"+r.Name())
			}
		}
		k.Skills = append(k.Skills, sk)
	}
	files, _ := fs.ReadDir(fsys, "agents")
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") {
			continue
		}
		file := path.Join("agents", f.Name())
		b, _ := fs.ReadFile(fsys, file)
		front, body, _, ok := splitFrontmatter(string(b))
		r := &Role{File: file, Body: body}
		if !ok || yaml.Unmarshal([]byte(front), r) != nil {
			ps = append(ps, Problem{"KIT-FORMAT", file, 1, "the frontmatter is missing or not valid YAML"})
		}
		k.Roles = append(k.Roles, r)
	}
	sort.Slice(k.Skills, func(i, j int) bool { return order(SkillNames, k.Skills[i].Dir) < order(SkillNames, k.Skills[j].Dir) })
	sort.Slice(k.Roles, func(i, j int) bool { return order(RoleNames, k.Roles[i].Name) < order(RoleNames, k.Roles[j].Name) })
	return k, ps
}

func order(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return len(list)
}

// Skill returns the named skill, or nil.
func (k *Kit) Skill(name string) *Skill {
	for _, s := range k.Skills {
		if s.Name == name {
			return s
		}
	}
	return nil
}

var (
	nameRE    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	codeSpan  = regexp.MustCompile("`([^`\n]+)`")
	refRE     = regexp.MustCompile(`references/[A-Za-z0-9._-]+\.md`)
	wordRE    = regexp.MustCompile(`^[a-z][a-z-]*$`)
	commandRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9-])agentready ((?:[a-z][a-z-]* ?){1,4})`)
)

// CommandsIn returns the engine commands a text names inside code spans and fenced blocks, each once, in order of
// first appearance, resolved against the command tree by longest match. Words that match no command are returned in
// unknown.
func CommandsIn(text string, tree []Command) (found []string, unknown []string) {
	paths := map[string]bool{}
	for _, c := range tree {
		paths[c.Path] = true
	}
	var code []string
	inFence := false
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			code = append(code, l)
			continue
		}
		for _, m := range codeSpan.FindAllStringSubmatch(l, -1) {
			code = append(code, m[1])
		}
	}
	seen := map[string]bool{}
	for _, c := range code {
		for _, m := range commandRE.FindAllStringSubmatch(c, -1) {
			words := strings.Fields(m[1])
			var hit string
			for n := len(words); n > 0; n-- {
				if p := strings.Join(words[:n], " "); paths[p] {
					hit = p
					break
				}
			}
			switch {
			case hit != "":
				if !seen[hit] {
					seen[hit] = true
					found = append(found, hit)
				}
			case len(words) > 0 && wordRE.MatchString(words[0]):
				u := strings.Join(words, " ")
				if !seen["?"+u] {
					seen["?"+u] = true
					unknown = append(unknown, u)
				}
			}
		}
	}
	return found, unknown
}

// Lint checks a kit: the five skills and three roles exist with valid names
// and descriptions, bodies stay within 500 lines, referenced files exist and every file under references/ is
// named, every engine command exists, each skill opens with the two preflight checks, and the structure rules of
// the context, plan, start and resume skills hold.
func Lint(fsys fs.FS, tree []Command) []Problem {
	k, ps := Load(fsys)
	mut := map[string]bool{}
	for _, c := range tree {
		mut[c.Path] = c.Mutates
	}
	have := map[string]bool{}
	for _, s := range k.Skills {
		file := "skills/" + s.Dir + "/SKILL.md"
		have[s.Dir] = true
		add := func(rule string, line int, msg string) { ps = append(ps, Problem{rule, file, line, msg}) }
		if s.Name != s.Dir {
			add("KIT-NAME", 2, "name "+quote(s.Name)+" differs from the directory name "+quote(s.Dir))
		}
		if len(s.Name) == 0 || len(s.Name) > MaxNameChars || !nameRE.MatchString(s.Name) {
			add("KIT-NAME", 2, "name must be 1 to 64 lowercase letters, digits and single hyphens")
		}
		if d := strings.TrimSpace(s.Description); d == "" || len(d) > MaxDescriptionChars {
			add("KIT-DESCRIPTION", 3, "description must be 1 to 1024 characters")
		}
		if n := strings.Count(strings.TrimRight(s.Body, "\n"), "\n") + 1; n > MaxBodyLines {
			add("KIT-BODY", s.BodyLine, "the body has "+strconv.Itoa(n)+" lines; the limit is 500 (move detail to references/)")
		}
		named := map[string]bool{}
		for _, r := range refRE.FindAllString(s.Body, -1) {
			named[r] = true
			if !contains(s.References, r) {
				add("KIT-REFERENCE", lineOf(s, r), r+" is named but does not exist")
			}
		}
		for _, r := range s.References {
			if !named[r] {
				add("KIT-REFERENCE", 0, r+" exists but the body never names it")
			}
		}
		texts := []string{s.Body}
		for _, r := range s.References {
			b, _ := fs.ReadFile(fsys, path.Join("skills", s.Dir, r))
			texts = append(texts, string(b))
		}
		var cmds []string
		for _, t := range texts {
			found, unknown := CommandsIn(t, tree)
			cmds = append(cmds, found...)
			for _, u := range unknown {
				add("KIT-COMMAND", lineOf(s, "agentready "+u), "agentready "+u+" is not an engine command")
			}
		}
		pre := s.Body
		if i := strings.Index(pre, "\n## "); i >= 0 {
			if j := strings.Index(pre[i+4:], "\n## "); j >= 0 {
				pre = pre[:i+4+j]
			}
		}
		if !strings.Contains(pre, "`agentready version`") || !strings.Contains(pre, "`agentready status`") {
			add("KIT-PREFLIGHT", s.BodyLine, "the first section must check `agentready version` and `agentready status`")
		}
		switch s.Name {
		case "agentready-context":
			ps = append(ps, lintContext(s, file, cmds, mut)...)
		case "agentready-plan":
			ps = append(ps, inOrder(s, file, "KIT-PLAN-STAGES", []string{"**Orient.**", "**Understand**", "**Clarify.**",
				"**Research.**", "**Specify.**", "**Decompose.**", "**Self-check and propose.**", "**Independent review.**",
				"**Approval request.**"})...)
			ps = append(ps, mustContain(s, file, "KIT-PLAN-RULES", "- Ask in batches of at most five questions", "- Never implement")...)
			ps = append(ps, mustContain(s, file, "KIT-PLAN-WORKFLOW", "## Choose the workflow", "`agentready plan suggest", "--workflow",
				"Never ask them to choose from the list")...)
		case "agentready-start":
			ps = append(ps, inOrder(s, file, "KIT-START-LOOP", []string{"`agentready session start", "`agentready next`",
				"`agentready feature start", "`agentready task start", "`agentready step done", "`agentready task done",
				"`agentready feature verify", "`agentready review request", "`agentready approval request",
				"`agentready merge", "`agentready phase close"})...)
			ps = append(ps, mustContain(s, file, "KIT-START-RULES", "Stop at every human gate", "May be delegated",
				"Never delegated", "agentready next --parallel", "--worktree")...)
		case "agentready-resume":
			ps = append(ps, inOrder(s, file, "KIT-RESUME-ORDER", []string{"`agentready session start", "`agentready resume`",
				"Reconcile", "Carry on"})...)
			ps = append(ps, mustContain(s, file, "KIT-RESUME-RULES", "No new work before", "Never discard")...)
		case "agentready-review":
			ps = append(ps, mustContain(s, file, "KIT-REVIEW-RULES", "Never pass to be helpful", "Run the verification yourself")...)
		}
	}
	for _, n := range SkillNames {
		if !have[n] {
			ps = append(ps, Problem{"KIT-SET", "skills/" + n, 0, "the canonical skill " + n + " is missing"})
		}
	}
	for _, s := range k.Skills {
		if !contains(SkillNames, s.Dir) {
			ps = append(ps, Problem{"KIT-SET", "skills/" + s.Dir, 0, "not one of the five canonical skills"})
		}
	}
	roles := map[string]bool{}
	for _, r := range k.Roles {
		roles[r.Name] = true
		if r.File != "agents/"+r.Name+".md" || !contains(RoleNames, r.Name) {
			ps = append(ps, Problem{"KIT-ROLE", r.File, 2, "the role name must be one of " + strings.Join(RoleNames, ", ") + " and match the file name"})
		}
		if strings.TrimSpace(r.Description) == "" || strings.TrimSpace(r.Tools) == "" {
			ps = append(ps, Problem{"KIT-ROLE", r.File, 1, "a role needs a description and its tools"})
		}
		if r.Skill != "none" && !have[r.Skill] {
			ps = append(ps, Problem{"KIT-ROLE", r.File, 1, "skill " + quote(r.Skill) + " does not exist"})
		}
		switch {
		case r.Name == "agentready-implementer":
		case r.Name == "agentready-tester":
			if strings.Contains(r.Tools, "edit") || strings.Contains(r.Tools, "all") || strings.Contains(strings.ReplaceAll(r.Tools, "write tests", ""), "write") {
				ps = append(ps, Problem{"KIT-ROLE", r.File, 1, "the tester writes test files only"})
			}
		case strings.Contains(r.Tools, "edit") || strings.Contains(r.Tools, "all") || strings.Contains(r.Tools, "write"):
			ps = append(ps, Problem{"KIT-ROLE", r.File, 1, "the reviewer and the explorer are read-only"})
		}
	}
	for _, n := range RoleNames {
		if !roles[n] {
			ps = append(ps, Problem{"KIT-SET", "agents/" + n + ".md", 0, "the role " + n + " is missing"})
		}
	}
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].File != ps[j].File {
			return ps[i].File < ps[j].File
		}
		return ps[i].Line < ps[j].Line
	})
	return ps
}

// readOnlyTools are the allowed-tools entries the context skill may name.
var readOnlyTools = regexp.MustCompile(`^(Read|Grep|Glob|Bash\(agentready (context|status|version):\*\))$`)

// contextImperatives may appear in the context skill only inside its Prohibitions section.
var contextImperatives = []string{"resume", "continue the task", "start the task", "implement", "create a plan"}

func lintContext(s *Skill, file string, cmds []string, mut map[string]bool) []Problem {
	var ps []Problem
	for _, c := range cmds {
		if mut[c] {
			ps = append(ps, Problem{"KIT-CONTEXT-READONLY", file, lineOf(s, "agentready "+c), "agentready " + c + " changes state; the context skill is read-only"})
		}
	}
	for _, t := range splitTools(s.AllowedTools) {
		if !readOnlyTools.MatchString(t) {
			ps = append(ps, Problem{"KIT-CONTEXT-READONLY", file, 4, "allowed tool " + quote(t) + " is not read-only"})
		}
	}
	if strings.TrimSpace(s.AllowedTools) == "" {
		ps = append(ps, Problem{"KIT-CONTEXT-READONLY", file, 1, "the context skill must list its read-only allowed-tools"})
	}
	body := s.Body
	if i := strings.Index(body, "\n## Prohibitions"); i >= 0 {
		rest := body[i+1:]
		if j := strings.Index(rest, "\n## "); j >= 0 {
			body = body[:i+1] + rest[j:]
		} else {
			body = body[:i+1]
		}
	} else {
		ps = append(ps, Problem{"KIT-CONTEXT-READONLY", file, s.BodyLine, "the context skill must keep its Prohibitions section"})
	}
	low := strings.ToLower(body)
	for _, w := range contextImperatives {
		if strings.Contains(low, w) {
			ps = append(ps, Problem{"KIT-CONTEXT-READONLY", file, lineOf(s, w), quote(w) + " appears outside the Prohibitions section"})
		}
	}
	return ps
}

// splitTools splits an allowed-tools value on spaces outside parentheses.
func splitTools(v string) []string {
	var out []string
	depth, start := 0, -1
	for i, r := range v {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ' ' && depth == 0:
			if start >= 0 {
				out = append(out, v[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, v[start:])
	}
	return out
}

func inOrder(s *Skill, file, rule string, marks []string) []Problem {
	at := 0
	for _, m := range marks {
		i := strings.Index(s.Body[at:], m)
		if i < 0 {
			if strings.Contains(s.Body, m) {
				return []Problem{{rule, file, lineOf(s, m), quote(m) + " is out of order"}}
			}
			return []Problem{{rule, file, s.BodyLine, quote(m) + " is missing"}}
		}
		at += i + len(m)
	}
	return nil
}

func mustContain(s *Skill, file, rule string, want ...string) []Problem {
	var ps []Problem
	for _, w := range want {
		if !strings.Contains(s.Body, w) {
			ps = append(ps, Problem{rule, file, s.BodyLine, quote(w) + " is missing"})
		}
	}
	return ps
}

func lineOf(s *Skill, needle string) int {
	i := strings.Index(strings.ToLower(s.Body), strings.ToLower(needle))
	if i < 0 {
		return 0
	}
	return s.BodyLine + strings.Count(s.Body[:i], "\n")
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func quote(s string) string { return "\"" + s + "\"" }
