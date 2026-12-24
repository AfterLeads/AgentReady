package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/checks"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
)

// CheckNames are the checks 'agentready check' runs, by their short names (builtin:<name> as a gate).
func CheckNames() []string {
	out := make([]string, 0, len(config.CheckGates))
	for _, g := range config.CheckGates {
		out = append(out, strings.TrimPrefix(g, "builtin:"))
	}
	return out
}

// checkGates turns the names a person gives into gates. With none, every check runs but builtin:docs, which runs
// only when a configured gate runs it, because it judges a change against its target and is set up per repository.
func (e *Engine) checkGates(names []string) ([]string, error) {
	if len(names) == 0 {
		var out []string
		for _, g := range config.CheckGates {
			if g != checks.DocsGate || e.profileRuns(g) {
				out = append(out, g)
			}
		}
		return out, nil
	}
	var out []string
	for _, n := range names {
		g := n
		if !strings.HasPrefix(g, "builtin:") {
			g = "builtin:" + g
		}
		if !slices.Contains(config.CheckGates, g) {
			return nil, core.M("AR-E0703", "{value}", n, "{what}", "check", "{allowed}", strings.Join(CheckNames(), ", "))
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

// profileRuns reports whether a configured gate runs run.
func (e *Engine) profileRuns(run string) bool {
	for _, g := range e.Cfg.Gates {
		if g.Run == run {
			return true
		}
	}
	return false
}

// checkTreeOf is the tree a check run reads: the working tree, or with staged a checkout of the index into a
// temporary directory, so that what is judged is exactly what the next commit holds.
func (e *Engine) checkTreeOf(staged bool) (checkTree, func(), error) {
	branch, _ := e.Work.Branch()
	if !staged {
		dirty, err := e.dirtyFiles()
		if err != nil {
			return checkTree{}, nil, err
		}
		t, err := workingTree(e.Work.Dir, branch, dirty)
		return t, func() {}, err
	}
	parent, err := os.MkdirTemp("", "agentready-staged-")
	if err != nil {
		return checkTree{}, nil, err
	}
	done := func() { _ = platform.RemoveAll(parent) }
	dir := filepath.Join(parent, "index")
	if _, err := e.Work.Run("checkout-index", "--all", "--prefix="+filepath.ToSlash(dir)+"/"); err != nil {
		done()
		return checkTree{}, nil, err
	}
	files, err := e.Work.RunBytes(nil, "ls-files", "-z", "--cached")
	if err != nil {
		done()
		return checkTree{}, nil, err
	}
	staged0, err := e.Work.RunBytes(nil, "diff", "--cached", "--name-only", "-z", "--no-renames")
	if err != nil {
		done()
		return checkTree{}, nil, err
	}
	t := checkTree{root: dir, branch: branch, dirty: splitZ(staged0)}
	for _, f := range splitZ(files) {
		if platform.Exists(filepath.Join(dir, filepath.FromSlash(f))) {
			t.paths = append(t.paths, f)
		}
	}
	return t, done, nil
}

func splitZ(b []byte) []string {
	var out []string
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// CheckRun is one run of the repository checks.
type CheckRun struct {
	Report checks.Report
	Staged bool
	All    []checks.Finding // everything found, before the baseline and the exceptions
}

// Check runs the named checks (all of them by default) over the working tree, or the index with staged, and sorts
// what they find by the exceptions and the baseline. It changes nothing.
func (e *Engine) Check(names []string, staged bool) (*CheckRun, error) {
	gates, err := e.checkGates(names)
	if err != nil {
		return nil, err
	}
	t, done, err := e.checkTreeOf(staged)
	if err != nil {
		return nil, err
	}
	defer done()
	var all []checks.Finding
	for _, g := range gates {
		found, err := e.collect(g, t)
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}
	s, err := e.sortFindings(all)
	if err != nil {
		return nil, err
	}
	return &CheckRun{Staged: staged, All: all, Report: checks.Report{Tool: brand.Binary, Version: brand.Version, Checks: gates,
		Files: len(t.paths), Sorted: s}}, nil
}

// CheckAccepted is what accepting the current findings recorded.
type CheckAccepted struct {
	Entries  int `json:"entries"`
	Findings int `json:"findings"`
}

// CheckAccept records every current finding of every check that is not excepted as the baseline, so that only
// later findings fail. The baseline is replaced as a whole: a finding that was fixed leaves it.
func (e *Engine) CheckAccept(reason string) (*CheckAccepted, error) {
	if utf8.RuneCountInString(strings.TrimSpace(reason)) < 10 { // characters, not bytes: a reason in Arabic counts the same
		return nil, core.M("AR-E0703", "{value}", "--reason", "{what}", "reason", "{allowed}", "a reason of at least 10 characters")
	}
	run, err := e.Check(nil, false)
	if err != nil {
		return nil, err
	}
	kept := slices.Concat(run.Report.Sorted.Known, run.Report.Sorted.New)
	b := checks.Baseline{Version: 1, Accepted: e.Now().UTC().Format(time.RFC3339), Reason: strings.TrimSpace(reason),
		Entries: checks.Entries(kept)}
	out := &CheckAccepted{Entries: len(b.Entries), Findings: len(kept)}
	err = e.Mutate("check accept", func(t *Tx) error {
		if err := e.V.WriteJSON(BaselinePath, b); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "checks.accepted", Subject: map[string]string{},
			Data: map[string]any{"entries": out.Entries, "findings": out.Findings, "reason": b.Reason}}); err != nil {
			return err
		}
		t.Commit("check: accepted " + itoa(out.Findings) + " findings as the baseline")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
