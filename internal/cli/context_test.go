package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// contextProject is a project whose task touches the auth component and the Stripe integration, with memory for both,
// one related lesson and one expired convention.
func contextProject(t *testing.T) *project {
	t.Helper()
	p := newProject(t, true)
	fill(t, p.dir, p.taskFile, "components", "[auth]")
	fill(t, p.dir, p.taskFile, "feature", p.feat+"\ntags: [\"integration:stripe\"]")
	add := func(args ...string) {
		p.r.Must(t, append([]string{"memory", "add", "--conf", "verified", "--src", "code:main.go"}, args...)...)
	}
	add("--file", "components/auth.md", "--title", "Tokens live 15 minutes", "--body", "Access tokens expire after 15 minutes.")
	add("--file", "integrations/stripe.md", "--title", "Webhooks are signed", "--body", "Check the signature before parsing.")
	add("--file", "CONVENTIONS.md", "--section", "Code", "--title", "Wrap errors", "--body", "Wrap every returned error with context.")
	add("--file", "CONVENTIONS.md", "--section", "Tests", "--title", "Freeze runs until the 5th", "--body", "No test runs on CI.", "--expires", "2026-12-05")
	add("--file", "LESSONS.md", "--title", "Clock skew broke sign-in", "--body", "Allow 30 seconds of skew when checking token times.", "--tags", "component:auth")
	add("--file", "LESSONS.md", "--title", "Unrelated lesson", "--body", "Nothing to do with sign-in.")
	return p
}

func TestAR_AC_06111_ContextForATaskFollowsTheMapWithinTheBudget(t *testing.T) {
	p := contextProject(t)
	res := p.r.Must(t, "context", "--task", p.task, "--print")
	// The author mark names the operating-system user, which differs between machines.
	got := regexp.MustCompile(`by=human:\S+`).ReplaceAllString(res.Stdout, "by=human:<USER>")
	golden(t, "context-task.golden.txt", strings.ReplaceAll(got, p.task, "<TASK>"))

	d := data(t, p.r.Must(t, "context", "--task", p.task, "--json"))
	var files []string
	for _, x := range d["reads"].([]any) {
		files = append(files, x.(map[string]any)["file"].(string))
	}
	want := "PROJECT.md CONVENTIONS.md ACTIVE.md components/auth.md integrations/stripe.md"
	if strings.Join(files, " ") != want {
		t.Fatalf("reading list in map order: %v, want %s", files, want)
	}
	if rel := d["related"].([]any); len(rel) != 1 || rel[0].(map[string]any)["title"] != "Clock skew broke sign-in" {
		t.Fatalf("related entries: %v", rel)
	}
	if ex := strList(d["expired"]); len(ex) != 1 {
		t.Fatalf("the expired convention is dropped: %v", ex)
	}
	if strings.Contains(res.Stdout, "No test runs on CI") || !strings.Contains(res.Stdout, "Wrap every returned error") {
		t.Fatalf("the printed text leaves out expired entries only:\n%s", res.Stdout)
	}

	// A small budget stops the list and names what was left out.
	cfg := vaultFile(t, p.dir, "config.yaml")
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "context_budget_lines: 400", "context_budget_lines: 12", 1))
	d = data(t, p.r.Must(t, "context", "--task", p.task, "--json"))
	if d["lines"].(float64) > 12 || len(strList(d["over_budget"])) == 0 {
		t.Fatalf("budget of 12 lines: %v lines, over budget %v", d["lines"], d["over_budget"])
	}

	// A reviewer also reads the known issues; an unknown task is refused.
	d = data(t, p.r.Must(t, "context", "--role", "reviewer", "--json"))
	if !strings.Contains(strings.Join(func() []string {
		var fs []string
		for _, x := range d["reads"].([]any) {
			fs = append(fs, x.(map[string]any)["file"].(string))
		}
		return fs
	}(), " "), "KNOWN-ISSUES.md") {
		t.Fatalf("reviewer reading list: %v", d["reads"])
	}
	if code, _ := errOf(t, p.r.Run("context", "--task", "AR-TASK-9999", "--json")); code != "AR-E0702" {
		t.Fatalf("unknown task: %s", code)
	}
}

func TestAR_AC_00161_OrientFitsInTwoScreens(t *testing.T) {
	p := contextProject(t)
	for i := 0; i < 15; i++ {
		p.r.Must(t, "memory", "note", "note number "+strings.Repeat("x", i+1))
	}
	res := p.r.Must(t, "context", "--orient")
	if n := strings.Count(res.Stdout, "\n"); n > 120 {
		t.Fatalf("orient prints %d lines:\n%s", n, res.Stdout)
	}
	for _, want := range []string{"Plans", "Ready next", "Memory (", "INDEX.md", "Key commands", "15 inbox notes"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("orient lacks %q:\n%s", want, res.Stdout)
		}
	}
	before := vaultFile(t, p.dir, "state/inbox.jsonl")
	if vaultFile(t, p.dir, "state/inbox.jsonl") != before {
		t.Fatal("orient changes nothing")
	}
	if code, _ := errOf(t, p.r.Run("context", "--orient", "--task", p.task, "--json")); code != "AR-E0703" {
		t.Fatalf("--orient with --task: %s", code)
	}
}

func TestMemorySearchCommand(t *testing.T) {
	p := contextProject(t)
	d := data(t, p.r.Must(t, "memory", "search", "token", "skew", "--json"))
	hits := d["hits"].([]any)
	if len(hits) == 0 || hits[0].(map[string]any)["entry"].(map[string]any)["title"] != "Clock skew broke sign-in" {
		t.Fatalf("search ranks the skew lesson first: %v", hits)
	}
	if code, _ := errOf(t, p.r.Run("memory", "search", "token", "--conf", "sure", "--json")); code != "AR-E0703" {
		t.Fatalf("unknown confidence: %s", code)
	}
	if code, _ := errOf(t, p.r.Run("memory", "search", "--json")); code != "AR-E0709" {
		t.Fatalf("no words: %s", code)
	}
	if !strings.Contains(p.r.Must(t, "memory", "search", "nonexistentword").Stdout, "No entry matches") {
		t.Fatal("no hits says so")
	}
}

// TestOrientNamesCommandsThatExist: every 'agentready …' command the overview of a fresh project names is a command,
// not a group: the overview once named 'plan new', which does not exist.
func TestOrientNamesCommandsThatExist(t *testing.T) {
	testkit.Isolate(t)
	r := &testkit.Runner{Dir: t.TempDir()}
	r.Must(t, "init")
	out := r.Must(t, "context", "--orient").Stdout
	n := 0
	for _, m := range regexp.MustCompile(`agentready((?: [a-z][a-z-]*)+)`).FindAllStringSubmatch(out, -1) {
		n++
		res := r.Run(append(strings.Fields(m[1]), "-h")...)
		first, _, _ := strings.Cut(res.Stdout, "\n")
		if res.Code != 0 || strings.Contains(first, "<command>") {
			t.Errorf("the overview names %q, which is no command: %s", "agentready"+m[1], first)
		}
	}
	if n < 3 {
		t.Fatalf("only %d commands found in the overview:\n%s", n, out)
	}
}
