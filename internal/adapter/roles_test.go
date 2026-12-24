package adapter_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", filepath.FromSlash(name))
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Fatalf("%s differs (go test ./internal/adapter -update):\n%s", path, got)
	}
}

func roles(t *testing.T) map[string]*adapter.Role {
	t.Helper()
	k, ps := adapter.Load(assets.Kit)
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	out := map[string]*adapter.Role{}
	for _, r := range k.Roles {
		out[r.Name] = r
	}
	return out
}

func render(t *testing.T, r *adapter.Role, tool string, o adapter.RoleOptions) string {
	t.Helper()
	b, ok := adapter.RenderRole(r, tool, o)
	if !ok {
		t.Fatalf("no rendering for %s", tool)
	}
	return string(b)
}

func TestAR_AC_07162_AR_AC_11051_ReviewerIsReadOnlyWithItsSkillAndModel(t *testing.T) {
	rev := roles(t)["agentready-reviewer"]
	for _, tool := range adapter.RoleTools {
		golden(t, "roles/"+tool+"/agentready-reviewer.md", []byte(render(t, rev, tool, adapter.RoleOptions{})))
		got := render(t, rev, tool, adapter.RoleOptions{ReviewModel: "provider/model-x"})
		golden(t, "roles/"+tool+"/agentready-reviewer.model.md", []byte(got))
		if !strings.Contains(got, "model: provider/model-x") && !strings.Contains(got, `model: "provider/model-x"`) &&
			!strings.Contains(got, `model = "provider/model-x"`) {
			t.Errorf("%s: the review.model override is missing", tool)
		}
		if !strings.Contains(got, "agentready-review") {
			t.Errorf("%s: the review skill is not preloaded", tool)
		}
	}
	claude := render(t, rev, adapter.ToolClaude, adapter.RoleOptions{})
	if !strings.Contains(claude, "tools: Read, Grep, Glob, Bash\n") || !strings.Contains(claude, "skills:\n  - agentready-review\n") {
		t.Fatalf("Claude Code reviewer: read and search tools only, review skill preloaded:\n%s", claude)
	}
	oc := render(t, rev, adapter.ToolOpenCode, adapter.RoleOptions{})
	if !strings.Contains(oc, "action: edit\n    resource: \"*\"\n    effect: deny") || strings.Contains(oc, "git push") {
		t.Fatalf("OpenCode reviewer denies edits and allows no git writes:\n%s", oc)
	}
	if !strings.Contains(render(t, rev, adapter.ToolCursor, adapter.RoleOptions{}), "readonly: true") {
		t.Fatal("Cursor reviewer is read-only")
	}
}

func TestAR_AC_11061_ImplementerAndExplorerMatchTheGoldenFiles(t *testing.T) {
	rs := roles(t)
	for _, name := range []string{"agentready-implementer", "agentready-explorer"} {
		for _, tool := range adapter.RoleTools {
			got := render(t, rs[name], tool, adapter.RoleOptions{ReviewModel: "ignored-for-other-roles"})
			golden(t, "roles/"+tool+"/"+name+".md", []byte(got))
			if strings.Contains(got, "ignored-for-other-roles") {
				t.Errorf("%s/%s takes the reviewer's model", tool, name)
			}
		}
	}
	if strings.Contains(render(t, rs["agentready-implementer"], adapter.ToolClaude, adapter.RoleOptions{}), "tools:") {
		t.Fatal("the implementer keeps every tool, under the guard")
	}
	if !strings.Contains(render(t, rs["agentready-explorer"], adapter.ToolClaude, adapter.RoleOptions{}), "disallowedTools: Edit, Write, NotebookEdit") {
		t.Fatal("the explorer cannot edit")
	}
	if _, ok := adapter.RenderRole(rs["agentready-explorer"], "unknown-tool", adapter.RoleOptions{}); ok {
		t.Fatal("an unknown tool has no rendering")
	}
}

// The tester writes acceptance tests and nothing else: OpenCode may edit only test files (the last matching rule
// wins), Claude Code keeps Write and Edit under the guard's hooks, and every tool gets the tester's allowlist.
func TestTesterWritesTestFilesOnly(t *testing.T) {
	rs := roles(t)
	r := rs["agentready-tester"]
	if r == nil || r.ReadOnly() || !r.TestsOnly() || !r.Limited() {
		t.Fatalf("the tester role: %+v", r)
	}
	for _, tool := range adapter.RoleTools {
		golden(t, "roles/"+tool+"/agentready-tester.md", []byte(render(t, r, tool, adapter.RoleOptions{})))
	}
	oc := render(t, r, adapter.ToolOpenCode, adapter.RoleOptions{TestGlobs: []string{"**/*_test.go"}})
	deny := strings.Index(oc, "resource: \"*\"\n    effect: deny")
	allow := strings.Index(oc, "resource: \"**/*_test.go\"\n    effect: allow")
	if deny < 0 || allow < deny || !strings.Contains(oc, "resource: \"*_test.go\"\n    effect: allow") ||
		!strings.Contains(oc, "agentready tests seal *") || strings.Contains(oc, "agentready review *") {
		t.Fatalf("the OpenCode tester:\n%s", oc)
	}
	if cx := render(t, r, adapter.ToolCodex, adapter.RoleOptions{TestGlobs: []string{"spec/**/*_spec.rb"}}); !strings.Contains(cx, "`spec/**/*_spec.rb`") {
		t.Fatalf("the Codex tester names the project's test files (tests.globs):\n%s", cx)
	}
	cc := render(t, r, adapter.ToolClaude, adapter.RoleOptions{})
	if !strings.Contains(cc, "tools: Read, Grep, Glob, Bash, Write, Edit") || !strings.Contains(cc, "You may create and edit test files only") {
		t.Fatalf("the Claude Code tester:\n%s", cc)
	}
}
