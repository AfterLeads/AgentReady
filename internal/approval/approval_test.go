package approval_test

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func record() *approval.Record {
	consumed := (*string)(nil)
	return &approval.Record{
		V: 1, ID: "AR-APR-0007", Kind: approval.KindMerge, Status: approval.Pending,
		CreatedAt: "2026-12-11T09:00:00.000Z", ExpiresAt: "2026-12-14T09:00:00.000Z",
		Subject: approval.Subject{Feature: "AR-FEAT-0001", Branch: "feat/p01-sign-in", Head: "744d64ee3f59cd374dd4726e949465f3711f81f8",
			Tree: "0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c", Target: "main", Plan: "AR-PLAN-0001", PlanRevision: 2,
			PlanHash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
			Tasks:    []string{"AR-TASK-0001", "AR-TASK-0002"}, Reviews: []string{"AR-REV-0003"}, Runs: []string{"AR-RUN-0011", "AR-RUN-0012"}},
		RequestedBy: approval.Requester{Session: "AR-SES-0001", Tool: "claude-code", Model: "a-model"},
		Summary: approval.Summary{Title: "Sign in", Commits: 4, Files: 6, Insertions: 120, Deletions: 8, Closes: []string{"AR-REQ-0001", "AR-REQ-0002"},
			Review: "AR-REV-0003 PASS (round 2) · 0 blocker · 0 major · 1 minor", Verify: "AR-RUN-0012 PASS at 744d64e · gate feature passed · coverage 84.2 %"},
		HumanTest:  []approval.Step{{Do: "open the sign-in page and enter a known user", Expect: "the dashboard opens"}, {Do: "enter a wrong password three times", Expect: "the form asks to wait a minute"}},
		ConsumedAt: consumed,
	}
}

func key() []byte { return []byte(strings.Repeat("k", 32)) }

func TestAR_AC_08011_ARecordStoresItsBinding(t *testing.T) {
	r := record()
	if err := approval.Sign(key(), r); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := approval.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	s := m["subject"].(map[string]any)
	for _, k := range []string{"branch", "head", "tree", "target", "plan", "plan_revision", "plan_hash", "tasks", "reviews", "runs"} {
		if _, ok := s[k]; !ok {
			t.Fatalf("subject lacks %s: %v", k, s)
		}
	}
	for _, k := range []string{"v", "id", "kind", "status", "created_at", "expires_at", "requested_by", "decision", "consumed_at", "mac"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("record lacks %s", k)
		}
	}
	if got.Subject.Head != r.Subject.Head || got.Subject.PlanHash != r.Subject.PlanHash || len(got.Subject.Runs) != 2 || approval.Verify(key(), got) != nil {
		t.Fatalf("round trip: %+v", got.Subject)
	}
}

func TestAR_AC_08051_TheSealCoversTheWholeRecord(t *testing.T) {
	r := record()
	if err := approval.Sign(key(), r); err != nil {
		t.Fatal(err)
	}
	if len(r.MAC) != 64 || approval.Verify(key(), r) != nil {
		t.Fatalf("seal: %q", r.MAC)
	}
	changes := map[string]func(*approval.Record){
		"head":     func(x *approval.Record) { x.Subject.Head = strings.Repeat("0", 40) },
		"status":   func(x *approval.Record) { x.Status = approval.Approved },
		"decision": func(x *approval.Record) { x.Decision = &approval.Decision{By: "human", Channel: "tty", Approved: true} },
		"tasks":    func(x *approval.Record) { x.Subject.Tasks = append(x.Subject.Tasks, "AR-TASK-0009") },
		"expiry":   func(x *approval.Record) { x.ExpiresAt = "2030-01-01T00:00:00.000Z" },
		"no mac":   func(x *approval.Record) { x.MAC = "" },
	}
	for name, change := range changes {
		c := record()
		_ = approval.Sign(key(), c)
		change(c)
		if approval.Verify(key(), c) == nil {
			t.Fatalf("a changed %s keeps its seal", name)
		}
	}
	if approval.Verify([]byte(strings.Repeat("x", 32)), r) == nil {
		t.Fatal("another key verifies the seal")
	}
}

func TestAR_AC_00101_TheKeyIsUserOnlyAndOutsideEveryRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTREADY_HOME", home)
	repo := t.TempDir()
	if _, _, err := approval.LoadKey([]string{repo}, false); err == nil {
		t.Fatal("no key and no create is a problem")
	}
	k, path, err := approval.LoadKey([]string{repo}, true)
	if err != nil || len(k) != 32 || path != filepath.Join(home, approval.KeyFile) {
		t.Fatalf("create: %v %d %s", err, len(k), path)
	}
	again, _, err := approval.LoadKey([]string{repo}, false)
	if err != nil || string(again) != string(k) {
		t.Fatalf("the key reads back: %v", err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %o", st.Mode().Perm())
		}
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
		var kp *approval.KeyProblem
		if _, _, err := approval.LoadKey([]string{repo}, false); err == nil || !asProblem(err, &kp) {
			t.Fatalf("a key readable by the group is refused: %v", err)
		}
		_ = os.Chmod(path, 0o600)
	}
	t.Setenv("AGENTREADY_HOME", filepath.Join(repo, ".private"))
	_, _, err = approval.LoadKey([]string{repo}, true)
	if err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Fatalf("a key inside the repository is refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".private", approval.KeyFile)); err == nil {
		t.Fatal("no key was written inside the repository")
	}
}

func asProblem(err error, kp **approval.KeyProblem) bool {
	p, ok := err.(*approval.KeyProblem)
	*kp = p
	return ok
}

func TestAR_AC_08091_PolicyComesFromTheProfileAndCanBeOverridden(t *testing.T) {
	parse := func(src string) approval.Policy {
		t.Helper()
		c, err := config.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return approval.PolicyOf(c)
	}
	p := parse("profile: guarded\n")
	if p.Granularity != "feature" || p.ExpiryHours != 72 || !p.RequireHumanTest || !p.Accepts("tty") || p.Accepts("auto") || p.Auto {
		t.Fatalf("guarded: %+v", p)
	}
	if p := parse("profile: phase-gated\n"); p.Granularity != "phase" {
		t.Fatalf("phase-gated: %+v", p)
	}
	if p := parse("profile: sandbox\n"); !p.Auto || !p.Accepts("auto") {
		t.Fatalf("sandbox: %+v", p)
	}
	p = parse("profile: guarded\napproval:\n    granularity: feature\n    channels: [tty]\n    expiry_hours: 4\n    require_human_test: false\n    phase_gate: human\n")
	if p.ExpiryHours != 4 || p.RequireHumanTest {
		t.Fatalf("override: %+v", p)
	}
	if !p.HumanTestOK(0, "") {
		t.Fatal("no human test is needed when the requirement is off")
	}
	strict := parse("profile: guarded\n")
	if strict.HumanTestOK(0, "") || !strict.HumanTestOK(2, "") || !strict.HumanTestOK(0, "covered by the integration test") {
		t.Fatal("a required human test needs steps or a reason")
	}
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	if got := p.ExpiresAt(now); !got.Equal(now.Add(4 * time.Hour)) {
		t.Fatalf("expiry: %v", got)
	}
	r := record()
	if approval.IsExpired(r, now) || !approval.IsExpired(r, now.Add(73*time.Hour)) {
		t.Fatal("an approval past its expiry is expired")
	}
}

func TestAR_AC_08111_TheCardMatchesTheGoldenOutput(t *testing.T) {
	merge := record()
	plan := &approval.Record{V: 1, ID: "AR-APR-0002", Kind: approval.KindPlanRevision, Status: approval.Pending,
		CreatedAt: "2026-12-11T09:00:00.000Z", ExpiresAt: "2026-12-14T09:00:00.000Z",
		Subject: approval.Subject{Plan: "AR-PLAN-0001", PlanRevision: 2, PlanHash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
			Tasks: []string{}, Reviews: []string{"AR-REV-0004"}, Runs: []string{}},
		Summary: approval.Summary{Title: "Sign-in product", Review: "AR-REV-0004 PASS (round 1) · 0 blocker · 0 major · 0 minor",
			Overview: []string{"1 phase · 2 features · 5 tasks", "changed since revision 1: AR-FEAT-0002 added"}},
		NoTest: "a plan revision is checked by its plan review; read the overview"}
	sandbox := record()
	sandbox.Summary.Sandbox = true
	got := approval.Card(merge) + "\n---\n" + approval.Card(plan) + "\n---\n" + approval.Card(sandbox)
	for _, want := range []string{"AR-TASK-0001", "AR-REV-0003 PASS", "AR-RUN-0012 PASS", "enter a wrong password three times",
		"agentready approve AR-APR-0007", "agentready deny AR-APR-0007"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the card lacks %q", want)
		}
	}
	path := filepath.Join("testdata", "card.golden.txt")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs (go test ./internal/approval -run 08111 -update):\n%s", path, got)
	}
}
