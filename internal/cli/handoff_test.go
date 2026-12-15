package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_05031_SessionEndWritesAHandoffRecord(t *testing.T) {
	p := workProject(t)
	p.r.Must(t, "step", "done", p.task, "S1")
	p.r.Must(t, "question", "add", "--question", "Which token lifetime?", "--blocks", p.feat)
	d := data(t, p.r.Must(t, "session", "end", "--note", "S2 needs the token fixture", "--json"))
	h, _ := d["handoff"].(map[string]any)
	if h == nil {
		t.Fatalf("no handoff in %v", d)
	}
	want := map[string]string{"feature": p.feat, "task": p.task, "step": "S1", "next_step": "S2", "branch": p.branch}
	for k, v := range want {
		if h[k] != v {
			t.Fatalf("handoff %s = %v, want %s", k, h[k], v)
		}
	}
	if items := strList(h["human_items"]); len(items) != 1 || !strings.Contains(items[0], "Which token lifetime?") {
		t.Fatalf("open human items: %v", items)
	}
	text := vaultFile(t, p.dir, h["path"].(string))
	for _, line := range []string{`feature: "` + p.feat + `"`, `task: "` + p.task + `"`, `step: "S1"`, `next_step: "S2"`,
		`branch: "` + p.branch + `"`, `last_known_good: ""`, "human_items: [", "## Waiting on a human", "S2 needs the token fixture",
		"continue at S2"} {
		if !strings.Contains(text, line) {
			t.Fatalf("the handoff record lacks %q:\n%s", line, text)
		}
	}
	if ev := lastEvent(t, p.r, "session.ended"); !strings.Contains(toJSON(ev), h["id"].(string)) {
		t.Fatalf("session.ended does not name the handoff: %v", ev)
	}
	digest := vaultFile(t, p.dir, "memory/history/2026-12.md")
	if !strings.Contains(digest, h["id"].(string)) || !strings.Contains(digest, p.task+" after S1") {
		t.Fatalf("session digest:\n%s", digest)
	}
}

func TestAR_AC_05041_SessionEndSnapshotsReleasesAndCommitsWithoutTouchingTheTree(t *testing.T) {
	p := workProject(t)
	testkit.WriteFile(t, p.dir, "internal/auth/a.go", "package auth\n")
	commit(t, p.dir, "feat(auth): a", p.task)
	testkit.WriteFile(t, p.dir, "internal/auth/a.go", "package auth\n\n// A is unfinished.\nvar A = 1\n")
	testkit.WriteFile(t, p.dir, "internal/auth/b.go", "package auth // new, not added\n")
	before := testkit.Git(t, p.dir, "status", "--porcelain=v1")
	head := testkit.Git(t, p.dir, "rev-parse", "HEAD")
	p.r.Must(t, "session", "end")
	if after := testkit.Git(t, p.dir, "status", "--porcelain=v1"); after != before {
		t.Fatalf("the working tree changed:\n%s\nafter:\n%s", before, after)
	}
	if testkit.Git(t, p.dir, "rev-parse", "HEAD") != head {
		t.Fatal("HEAD moved")
	}
	for f, want := range map[string]string{"internal/auth/a.go": "var A = 1", "internal/auth/b.go": "new, not added"} {
		b, err := os.ReadFile(filepath.Join(p.dir, f))
		if err != nil || !strings.Contains(string(b), want) {
			t.Fatalf("%s: %v %q", f, err, b)
		}
	}
	ck := lastEvent(t, p.r, "checkpoint.created")
	s := toJSON(ck)
	if !strings.Contains(s, `"trigger":"session-end"`) || !strings.Contains(s, "internal/auth/a.go") || !strings.Contains(s, "internal/auth/b.go") ||
		!strings.Contains(s, `"wip_ref":"refs/`) {
		t.Fatalf("the session-end checkpoint: %s", s)
	}
	if ev := lastEvent(t, p.r, "lease.released"); !strings.Contains(toJSON(ev), p.task) {
		t.Fatalf("lease.released: %v", ev)
	}
	if out := p.r.Must(t, "task", "show", p.task, "--json").Stdout; strings.Contains(out, `"lease": {`) {
		t.Fatalf("the lease is still held:\n%s", out)
	}
	vault := filepath.Join(p.dir, ".agentready")
	if st := testkit.Git(t, vault, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Fatalf("the vault is not committed:\n%s", st)
	}
	if msg := testkit.Git(t, vault, "log", "-1", "--format=%s"); !strings.Contains(msg, "ended") {
		t.Fatalf("last vault commit: %s", msg)
	}
}

func TestAR_AC_05082_ResumeTakesOverAnExpiredLeaseAndLeavesALiveOneAlone(t *testing.T) {
	p := workProject(t)
	first := data(t, p.r.Must(t, "status", "--json"))["sessions"].([]any)[0].(map[string]any)["id"].(string)
	as := func(session string) *testkit.Runner {
		return &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": session}}
	}
	// While the lease is live, resume leaves it alone.
	if _, d := resumeReport(t, as(first)); len(d["taken_over"].([]any)) != 0 || eventCount(t, p.r, "lease.takeover") != 0 {
		t.Fatalf("a live lease was taken over: %v", d["taken_over"])
	}
	// After it expires, the next session's resume takes it over and records the takeover.
	p.clock.T = p.clock.T.Add(31 * time.Minute)
	second := p.session(t)
	_, d := resumeReport(t, as(second))
	if got := strList(d["taken_over"]); len(got) != 1 || got[0] != p.task {
		t.Fatalf("taken over: %v", d["taken_over"])
	}
	ev := toJSON(lastEvent(t, p.r, "lease.takeover"))
	if !strings.Contains(ev, `"from":"`+first+`"`) || !strings.Contains(ev, `"session":"`+second+`"`) {
		t.Fatalf("lease.takeover: %s", ev)
	}
	if x := recovery(t, d, p.task); x["class"] == "orphaned" {
		t.Fatalf("the task taken over is still orphaned: %v", x)
	}
	// The new lease is live: the first session's resume does not take it back.
	if _, d := resumeReport(t, as(first)); len(d["taken_over"].([]any)) != 0 || eventCount(t, p.r, "lease.takeover") != 1 {
		t.Fatalf("a live lease was taken over: %v", d["taken_over"])
	}
}

func TestAR_AC_06031_ActiveMdIsRegeneratedAtEveryCheckpoint(t *testing.T) {
	p := workProject(t)
	p.r.Must(t, "step", "done", p.task, "S1")
	got := vaultFile(t, p.dir, "memory/ACTIVE.md")
	if !strings.Contains(got, engine.ActiveMarker) {
		t.Fatalf("no generated-file marker:\n%s", got)
	}
	golden(t, "active.golden.md", got)
	p.r.Must(t, "step", "done", p.task, "S2")
	if got := vaultFile(t, p.dir, "memory/ACTIVE.md"); !strings.Contains(got, "- Step: S3 next (last done S2)") {
		t.Fatalf("ACTIVE.md was not regenerated at the next checkpoint:\n%s", got)
	}
	p.r.Must(t, "session", "end")
	if got := vaultFile(t, p.dir, "memory/ACTIVE.md"); !strings.Contains(got, "- Lease: none (released") {
		t.Fatalf("ACTIVE.md after session end:\n%s", got)
	}
}
