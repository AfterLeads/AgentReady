package checks

import (
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Workflows is the GitHub Actions check.
const Workflows = "builtin:workflows"

// isWorkflow reports a GitHub Actions workflow file.
func isWorkflow(p string) bool {
	dir, base := path.Split(p)
	ext := path.Ext(base)
	return dir == ".github/workflows/" && (ext == ".yml" || ext == ".yaml")
}

var (
	sha40      = regexp.MustCompile(`@[0-9a-f]{40}$`)
	expression = regexp.MustCompile(`\$\{\{(.*?)\}\}`)
	// outsider is a read of the event: a field (github.event.issue.title, github.event['issue']['title']) or the
	// whole event (toJSON(github.event)), but not github.event_name or github.event_path.
	outsider = regexp.MustCompile(`github\.event(?:[.\[][A-Za-z0-9_.\-*\[\]'"]*|\b)|github\.head_ref`)
	headRef  = regexp.MustCompile(`github\.event\.pull_request\.head\.(sha|ref)|github\.head_ref|refs/pull/|github\.event\.workflow_run\.head_(sha|branch)`)
)

// untrusted reports an expression that reads a value an outsider can choose: a branch name, a title, a comment body.
// Numbers, ids and hashes are safe.
func untrusted(expr string) bool {
	for _, m := range outsider.FindAllString(expr, -1) {
		safe := false
		for _, s := range []string{".number", ".id", "_id", ".sha", "_sha", "_number", ".run_attempt"} {
			if strings.HasSuffix(m, s) {
				safe = true
			}
		}
		if !safe {
			return true
		}
	}
	return false
}

// child returns the value of key in a mapping node, or nil.
func child(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// triggers are the events a workflow runs on, whatever form `on` takes.
func triggers(doc *yaml.Node) []string {
	on := child(doc, "on")
	if on == nil {
		on = child(doc, "true") // YAML 1.1 readers turn a bare on into true
	}
	var out []string
	switch {
	case on == nil:
	case on.Kind == yaml.ScalarNode:
		out = append(out, on.Value)
	case on.Kind == yaml.SequenceNode:
		for _, c := range on.Content {
			out = append(out, c.Value)
		}
	case on.Kind == yaml.MappingNode:
		for i := 0; i < len(on.Content); i += 2 {
			out = append(out, on.Content[i].Value)
		}
	}
	return out
}

// writeAll reports permissions set to write-all.
func writeAll(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && n.Value == "write-all"
}

// workflow checks one workflow file. pinActions asks for every action to be pinned to a full commit hash.
func workflow(p string, b []byte, pinActions bool) []Finding {
	var out []Finding
	add := func(rule string, line int, msg string) {
		out = append(out, Finding{Check: Workflows, Rule: rule, File: p, Line: line, Message: msg})
	}
	var file yaml.Node
	if err := yaml.Unmarshal(b, &file); err != nil || len(file.Content) == 0 {
		add("unreadable", 0, "not a readable workflow: "+strings.TrimPrefix(errText(err), "yaml: "))
		return out
	}
	doc := file.Content[0]
	privileged := false
	for _, t := range triggers(doc) {
		if t == "pull_request_target" || t == "workflow_run" {
			privileged = true
		}
	}
	top := child(doc, "permissions")
	if writeAll(top) {
		add("write-all", top.Line, "permissions: write-all gives every job every write permission")
	}
	jobs := child(doc, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		name, job := jobs.Content[i], jobs.Content[i+1]
		perms := child(job, "permissions")
		if writeAll(perms) {
			add("write-all", perms.Line, "job "+name.Value+" has permissions: write-all")
		}
		if top == nil && perms == nil {
			add("permissions", name.Line, "job "+name.Value+" sets no permissions and the workflow none either, so it gets the repository's default token rights; set permissions: {contents: read} and widen per job")
		}
		if uses := child(job, "uses"); uses != nil { // a reusable workflow
			pinned(add, uses, pinActions)
		}
		steps := child(job, "steps")
		if steps == nil {
			continue
		}
		for _, step := range steps.Content {
			with := child(step, "with")
			if v := child(step, "run"); v != nil && injects(v.Value) {
				add("script-injection", v.Line, "a run script expands "+firstUntrusted(v.Value)+", which an outsider can set; pass it through env: and quote the variable")
			}
			uses := child(step, "uses")
			if uses == nil {
				if run := child(step, "run"); privileged && run != nil && headRef.MatchString(run.Value) {
					add("untrusted-checkout", run.Line, "a "+privilegedName(doc)+" workflow fetches the pull request's code, which then runs with the workflow's secrets and write token")
				}
				continue
			}
			if script := child(with, "script"); script != nil && strings.HasPrefix(uses.Value, "actions/github-script@") && injects(script.Value) {
				add("script-injection", script.Line, "a github-script expands "+firstUntrusted(script.Value)+", which an outsider can set; read it from context instead")
			}
			pinned(add, uses, pinActions)
			if strings.HasPrefix(uses.Value, "actions/checkout@") {
				if pc := child(with, "persist-credentials"); pc == nil || pc.Value != "false" {
					add("persist-credentials", uses.Line, "actions/checkout leaves the token in .git/config for later steps; set persist-credentials: false")
				}
				if ref := child(with, "ref"); privileged && ref != nil && headRef.MatchString(ref.Value) {
					add("untrusted-checkout", ref.Line, "a "+privilegedName(doc)+" workflow checks out the pull request's code, which then runs with the workflow's secrets and write token")
				}
			}
		}
	}
	return out
}

func pinned(add func(string, int, string), uses *yaml.Node, pinActions bool) {
	v := uses.Value
	if !pinActions || strings.HasPrefix(v, "./") || (strings.HasPrefix(v, "docker://") && strings.Contains(v, "@sha256:")) || sha40.MatchString(v) {
		return
	}
	add("unpinned-action", uses.Line, v+" is not pinned to a full commit hash; a moved tag runs other code")
}

func injects(script string) bool {
	for _, m := range expression.FindAllStringSubmatch(script, -1) {
		if untrusted(m[1]) {
			return true
		}
	}
	return false
}

func firstUntrusted(script string) string {
	for _, m := range expression.FindAllStringSubmatch(script, -1) {
		if untrusted(m[1]) {
			return strings.TrimSpace(m[0])
		}
	}
	return ""
}

func privilegedName(doc *yaml.Node) string {
	for _, t := range triggers(doc) {
		if t == "pull_request_target" || t == "workflow_run" {
			return t
		}
	}
	return ""
}

func errText(err error) string {
	if err == nil {
		return "empty file"
	}
	return err.Error()
}

func workflows(paths []string, src Source, pinActions bool) []Finding {
	var out []Finding
	for _, p := range paths {
		if !isWorkflow(p) {
			continue
		}
		if b, ok := src.Read(p); ok {
			out = append(out, workflow(p, b, pinActions)...)
		}
	}
	return out
}
