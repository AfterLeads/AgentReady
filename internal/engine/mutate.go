package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/verify"
)

// MaxMutants is how many faults one planted fault check plants at most: each one costs a run of the feature profile.
const MaxMutants = 12

// MutationView is the result of `feature mutate`.
type MutationView struct {
	Feature string         `json:"feature"`
	Head    string         `json:"head"`
	Gates   []string       `json:"gates"`
	Planted int            `json:"planted"`
	Caught  int            `json:"caught"`
	Score   int            `json:"score"` // percent caught; 100 when nothing could be planted
	Mutants []MutantResult `json:"mutants"`
}

// MutantResult is one planted fault and whether a gate failed on it.
type MutantResult struct {
	lazy.Mutant
	Caught bool   `json:"caught"`
	By     string `json:"by,omitempty"` // the gate that failed
}

func (m MutantResult) label() string {
	return m.Path + ":" + strconv.Itoa(m.Line) + " " + m.From + " → " + m.To
}

// FeatureMutate plants faults, one at a time, in the source lines the feature added since it left its target, and runs
// the command gates of its feature profile on a fresh checkout of its head for each. A fault the gates do not catch
// shows a line whose behaviour no test checks. Nothing in the repository changes; the result goes to the worklog, and
// Lazy mode reads it when lazy.mutation_min is above 0.
func (e *Engine) FeatureMutate(id string) (*MutationView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	head, ok, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
	if err != nil || !ok {
		return nil, notFound(fs.Branch, "feature branch", "the branch of "+f.ID+" is gone")
	}
	base, err := e.Repo.MergeBase(e.targetOf(fs), head)
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	var gates []config.Gate
	ids, _ := e.Cfg.ProfileGates("feature")
	for _, gid := range ids {
		if g, ok := e.Cfg.Gate(gid); ok && !strings.HasPrefix(g.Run, "builtin:") && !slices.Contains(config.CheckGates, g.Run) {
			gates = append(gates, g)
		}
	}
	if len(gates) == 0 {
		return nil, core.M("AR-E0201", "{problem}", "gate_profiles.feature has no command gate", "{where}",
			"the planted fault check runs the feature profile's test commands; add the test gate to gate_profiles.feature")
	}
	v := &MutationView{Feature: f.ID, Head: head, Mutants: []MutantResult{}}
	for _, g := range gates {
		v.Gates = append(v.Gates, g.ID)
	}
	lines, err := e.addedSourceLines(base, head)
	if err != nil {
		return nil, err
	}
	dir, cleanup, err := e.isolatedTree(head)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	run := func() string { // the first gate that does not pass, or ""
		for _, g := range gates {
			if r := e.mutantGate(g, dir); r != "" {
				return r
			}
		}
		return ""
	}
	if failed := run(); failed != "" {
		return nil, core.M("AR-E0201", "{problem}", "the feature profile does not pass at "+gitx.ShortOid(head)+" (gate "+failed+")", "{where}",
			"faults can only be planted in code whose tests pass: run 'agentready feature verify "+f.ID+"' and fix it first")
	}
	for _, m := range lazy.Mutants(lines, MaxMutants) {
		path := filepath.Join(dir, filepath.FromSlash(m.Path))
		orig, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := strings.Split(string(orig), "\n")
		if m.Line < 1 || m.Line > len(text) {
			continue
		}
		text[m.Line-1] = strings.TrimRight(m.Text, "\r")
		if err := platform.WriteFile(path, []byte(strings.Join(text, "\n")), 0o644); err != nil {
			return nil, err
		}
		r := MutantResult{Mutant: m}
		if by := run(); by != "" {
			r.Caught, r.By = true, by
			v.Caught++
		}
		if err := platform.WriteFile(path, orig, 0o644); err != nil {
			return nil, err
		}
		v.Planted++
		v.Mutants = append(v.Mutants, r)
	}
	v.Score = 100
	if v.Planted > 0 {
		v.Score = v.Caught * 100 / v.Planted
	}
	var missed []string
	for _, r := range v.Mutants {
		if !r.Caught {
			missed = append(missed, r.label())
		}
	}
	err = e.Mutate("feature mutate", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "lazy.mutation", Subject: map[string]string{"feature": f.ID},
			Data: map[string]any{"head": head, "planted": v.Planted, "caught": v.Caught, "missed": orEmpty(missed)}}); err != nil {
			return err
		}
		t.Commit("feature mutate " + f.ID + ": " + strconv.Itoa(v.Caught) + " of " + strconv.Itoa(v.Planted) + " planted faults caught")
		return nil
	})
	return v, err
}

// mutantGate runs one gate's command in dir and returns its id when it does not pass, "" when it passes.
func (e *Engine) mutantGate(g config.Gate, dir string) string {
	timeout := DefaultGateTimeout
	if g.Timeout > 0 {
		timeout = time.Duration(g.Timeout) * time.Second
	}
	extra := []string{"AGENTREADY=1", "AGENTREADY_MUTANT=1"}
	for _, k := range sortedKeys(g.Env) {
		extra = append(extra, k+"="+g.Env[k])
	}
	pr, err := platform.Run(platform.Cmd{Args: platform.ShellArgs(g.Run), Dir: dir, Extra: extra, Timeout: timeout, Cap: OutputCap})
	if err != nil || pr.TimedOut || pr.ExitCode != 0 {
		return g.ID
	}
	if g.Parser != "" && g.Parser != "none" && g.Report == "" {
		if results, perr := verify.Parse(g.Parser, pr.Stdout); perr == nil && verify.Count(results).Failed > 0 {
			return g.ID
		}
	}
	return ""
}

// addedSourceLines lists the lines added from base to head in files that are neither tests nor documentation.
func (e *Engine) addedSourceLines(base, head string) ([]lazy.Line, error) {
	out, err := e.Repo.Run("-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-renames", "--no-ext-diff", base, head, "--")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	rules := lazy.Rules{TestGlobs: e.Cfg.Tests.Globs, DocGlobs: e.Cfg.Docs.Globs}
	var lines []lazy.Line
	path, num := "", 0
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			path = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			if path == "/dev/null" || rules.IsTest(path) || rules.IsDoc(path) {
				path = ""
			}
		case strings.HasPrefix(l, "@@ "):
			// @@ -a,b +c,d @@: the new side starts at c.
			if f := strings.Fields(l); len(f) >= 3 {
				c := strings.TrimPrefix(f[2], "+")
				c, _, _ = strings.Cut(c, ",")
				num, _ = strconv.Atoi(c)
			}
		case strings.HasPrefix(l, "+") && path != "":
			lines = append(lines, lazy.Line{Path: path, Num: num, Text: l[1:]})
			num++
		}
	}
	return lines, nil
}

// mutationOf is the planted fault check at head, or nil.
func mutationOf(fs *state.Feature, head string) *state.Mutation {
	if fs == nil || fs.Mutation == nil || fs.Mutation.Head != head {
		return nil
	}
	return fs.Mutation
}
