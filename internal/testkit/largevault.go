package testkit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
)

// LargeVaultSize says how big a generated vault is.
type LargeVaultSize struct {
	Requirements int // each with one acceptance criterion
	Features     int // spread over the requirements, ten to an epic
	Tasks        int // spread over the features, each after the one before it in its feature
	Events       int // worklog events in total, the ones the commands above wrote included
}

// LargeVaultBudget is the size the performance budget of status and next is measured on: 10,000 items
// and 100,000 events.
var LargeVaultBudget = LargeVaultSize{Requirements: 2000, Features: 2000, Tasks: 6000, Events: 100000}

// LargeVault builds a project whose vault holds the given numbers of items and events, with a current snapshot and
// everything committed, as a long-running project would have: the items are written as files (the command line
// would take minutes), the worklog is filled with sessions, observed commands and checkpoints in hash-chained
// batches, and the snapshot is rebuilt from it once. It returns the project folder.
func LargeVault(t testing.TB, size LargeVaultSize) string {
	t.Helper()
	dir := t.TempDir()
	git := func(d string, args ...string) {
		t.Helper()
		res, err := runGit(d, args...)
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, res)
		}
	}
	git(dir, "init", "-q", "-b", "main")
	git(dir, "config", "user.name", "Large Vault")
	git(dir, "config", "user.email", "large-vault@example.invalid")
	mustWrite(t, filepath.Join(dir, "go.mod"), "module example.com/large\n\ngo 1.22\n")
	git(dir, "add", "-A")
	git(dir, "commit", "-q", "-m", "chore: initial commit")
	clock := &core.FixedClock{T: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	r := &Runner{Dir: dir, Clock: clock}
	for _, args := range [][]string{{"init"}, {"new", "plan", "--mode", "new", "--title", "Large", "--goal", "A large plan"}} {
		if res := r.Run(args...); res.Code != 0 {
			t.Fatalf("%v: %s", args, res.Stderr)
		}
	}
	vault := filepath.Join(dir, ".agentready")
	plans, _ := filepath.Glob(filepath.Join(vault, "plans", "AR-PLAN-0001-*"))
	if len(plans) != 1 {
		t.Fatal("the plan folder is missing")
	}
	planDir := plans[0]

	for i := 1; i <= size.Requirements; i++ {
		mustWrite(t, filepath.Join(vault, "specs", "requirements", fmt.Sprintf("AR-REQ-%04d-req-%d.md", i, i)), fmt.Sprintf(`---
id: AR-REQ-%04d
kind: functional
title: "Requirement %d"
statement: "The system shall handle case %d."
priority: should
status: approved
area: ""
project: main
source: {type: user, ref: "", by: ""}
rationale: ""
baseline: new
depends_on: []
subject: []
acceptance:
  - {id: AR-AC-%04d, text: "Given case %d, when it runs, then it succeeds.", verify: {method: test, level: unit}}
links: {specs: [], decisions: []}
---
`, i, i, i, i, i))
	}
	epics := (size.Features + 9) / 10
	var epicLines []string
	for e := 1; e <= epics; e++ {
		var feats []string
		for f := (e-1)*10 + 1; f <= e*10 && f <= size.Features; f++ {
			feats = append(feats, fmt.Sprintf("AR-FEAT-%04d", f))
		}
		epicLines = append(epicLines, fmt.Sprintf("      - {epic: AR-EPIC-%04d, title: \"Epic %d\", features: [%s]}", e, e, strings.Join(feats, ", ")))
	}
	for f := 1; f <= size.Features; f++ {
		req := (f-1)%max(size.Requirements, 1) + 1
		mustWrite(t, filepath.Join(planDir, "features", fmt.Sprintf("AR-FEAT-%04d-feature-%d.md", f, f)), fmt.Sprintf(`---
id: AR-FEAT-%04d
title: "Feature %d"
kind: feat
branch: "feat/p01-feature-%d"
depends_on: []
requirements: [AR-REQ-%04d]
acceptance: [AR-AC-%04d]
risk: medium
tags: []
lenses: []
scope: ["internal/f%d/**"]
human_test: {none: "covered by the integration test"}
---
Feature %d of the generated plan.
`, f, f, f, req, req, f, f))
	}
	perFeature := size.Tasks / max(size.Features, 1)
	for k := 1; k <= size.Tasks; k++ {
		f := (k-1)/max(perFeature, 1) + 1
		if f > size.Features {
			f = size.Features
		}
		req := (f-1)%max(size.Requirements, 1) + 1
		deps := "[]"
		if (k-1)%max(perFeature, 1) != 0 {
			deps = fmt.Sprintf("[AR-TASK-%04d]", k-1)
		}
		mustWrite(t, filepath.Join(planDir, "tasks", fmt.Sprintf("AR-TASK-%04d-task-%d.md", k, k)), fmt.Sprintf(`---
id: AR-TASK-%04d
feature: AR-FEAT-%04d
title: "Task %d"
depends_on: %s
acceptance: [AR-AC-%04d]
components: []
scope: {paths: ["internal/f%d/**"], max_files: 12, max_lines: 400}
steps:
  - {id: S1, text: "Write failing tests named after the criteria."}
  - {id: S2, text: "Implement case %d."}
gates: []
budget: {attempts: 3, minutes: 90}
cites: []
docs: required
---
`, k, f, k, deps, req, f, k))
	}
	planFile := filepath.Join(planDir, "plan.yaml")
	b, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	i := strings.Index(text, "    epics:\n")
	if i < 0 {
		t.Fatal("plan.yaml has no epics")
	}
	mustWrite(t, planFile, text[:i]+"    epics:\n"+strings.Join(epicLines, "\n")+"\n")
	counters := map[string]int{"AC": size.Requirements + 1, "EPIC": epics + 1, "FEAT": size.Features + 1, "PHASE": 2, "PLAN": 2,
		"REQ": size.Requirements + 1, "TASK": size.Tasks + 1}
	cb, _ := json.MarshalIndent(counters, "", "  ")
	mustWrite(t, filepath.Join(vault, "state", "counters.json"), string(cb)+"\n")

	// The worklog: sessions of a thousand events each, mostly observed commands with a checkpoint every hundred.
	log := eventlog.Log{Dir: filepath.Join(vault, "state", "events"), Clock: clock}
	tip, err := log.Tip()
	if err != nil {
		t.Fatal(err)
	}
	remaining := size.Events - int(tip.Seq)
	for s := 1; remaining > 0; s++ {
		ses := fmt.Sprintf("AR-SES-L%04d", s)
		actor := eventlog.Actor{Role: "implementer", Session: ses, Tool: "generator", Model: "m", OSUser: "large"}
		clock.T = clock.T.Add(time.Hour)
		batch := []eventlog.Event{{Type: "session.started", Actor: actor, Subject: map[string]string{"session": ses},
			Data: map[string]any{"tool": "generator", "model": "m", "role": "implementer", "worktree": "main"}}}
		n := min(remaining, 1000)
		for j := 1; j < n-1; j++ {
			if j%100 == 0 {
				batch = append(batch, eventlog.Event{Type: "checkpoint.created", Actor: actor, Subject: map[string]string{"session": ses},
					Data: map[string]any{"summary": fmt.Sprintf("checkpoint %d", j/100)}})
				continue
			}
			batch = append(batch, eventlog.Event{Type: "cmd.observed", Actor: actor, Subject: map[string]string{"session": ses},
				Data: map[string]any{"tool": "generator", "count": 1, "dropped": 0,
					"commands": []any{map[string]any{"at": core.FormatTime(clock.T), "command": fmt.Sprintf("go test ./internal/f%d/...", j)}}}})
		}
		if n > 1 {
			batch = append(batch, eventlog.Event{Type: "session.ended", Actor: actor, Subject: map[string]string{"session": ses}})
		}
		if _, err := log.Append(batch...); err != nil {
			t.Fatal(err)
		}
		remaining -= len(batch)
	}

	snap, err := state.Rebuild(log)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(vault, "state", "state.json"), string(sb)+"\n")
	git(vault, "add", "-A")
	git(vault, "-c", "user.name=Large Vault", "-c", "user.email=large-vault@example.invalid", "commit", "-q", "--no-verify", "-m", "generated large vault")
	return dir
}

func mustWrite(t testing.TB, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(dir string, args ...string) (string, error) {
	res, err := platform.Run(platform.Cmd{Args: append([]string{"git"}, args...), Dir: dir, Timeout: 5 * time.Minute})
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("exit %d", res.ExitCode)
	}
	return string(res.Stderr), err
}
