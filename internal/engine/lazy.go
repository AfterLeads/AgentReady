package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/deps"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/guard"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
	"github.com/afterleads/agentready/internal/review"
	"github.com/afterleads/agentready/internal/state"
)

// LazyVerdict is what Lazy mode decides about a feature on its way into the phase's integration branch.
type LazyVerdict struct {
	Feature  string   `json:"feature"`
	Head     string   `json:"head,omitempty"`
	Target   string   `json:"target,omitempty"`
	Mandate  string   `json:"mandate,omitempty"` // the plan approval whose mandate decides
	Area     string   `json:"area,omitempty"`    // the epic whose earned trust applies
	Trust    string   `json:"trust,omitempty"`   // watched, standard or trusted
	Tier     string   `json:"tier,omitempty"`
	Reasons  []string `json:"tier_reasons,omitempty"`
	Decision string   `json:"decision"` // auto, checkpoint, human, stop, not-ready
	Why      []string `json:"why,omitempty"`
	Held     []string `json:"held,omitempty"`
	Tests    []string `json:"tests,omitempty"` // the test files the feature adds or changes, which a reviewer can seal
}

// lazyOn reports whether Lazy mode decides merges: profile lazy with the mandate channel.
func (e *Engine) lazyOn() bool { return e.mandateOn() }

// lazyHeld reports whether what Lazy mode asks on top still counts: while it is on, and after somebody other than the
// person switched it off, because an agent must not get rid of a check that way.
func (e *Engine) lazyHeld() bool {
	return e.lazyOn() || e.State.LazyFrom != nil && e.State.LazyFrom.Kept
}

// mandateFor maps the mandate that holds to the decision rules.
func mandateFor(l config.Lazy) lazy.Mandate {
	tier := func(s string) lazy.Tier {
		n, _ := strconv.Atoi(strings.TrimPrefix(s, "T"))
		return lazy.Tier(n)
	}
	m := lazy.Mandate{AutoTier: tier(l.AutoTier), CheckpointTier: tier(l.CheckpointTier), ReviewersForT2: l.ReviewersT2,
		MinMutationScore: float64(l.MutationMin) / 100, MinCriteriaCoverage: 1}
	switch l.Independence {
	case "family":
		m.MinIndependence = lazy.IndepFamily
	case "model":
		m.MinIndependence = lazy.IndepModel
	default: // session and auto accept one model; the verdict then applies the one-model safeguards
		m.MinIndependence = lazy.IndepSession
	}
	return m
}

// lazyVerdict decides a feature that targets an integration branch under Lazy mode. unmet are the other merge
// prerequisites that fail. It reads git and the state and changes nothing.
func (e *Engine) lazyVerdict(s *items.Set, f *items.Feature, fs *state.Feature, head string, unmet []string) *LazyVerdict {
	v := &LazyVerdict{Feature: f.ID, Head: head}
	if fs != nil {
		v.Target = e.targetOf(fs)
	}
	human := func(why ...string) *LazyVerdict {
		v.Decision, v.Why = string(lazy.Human), append(v.Why, why...)
		return v
	}
	mv, err := e.Mandate(f.Plan)
	if err != nil {
		return human("the mandate could not be read: " + err.Error())
	}
	if mv.Status != MandateActive {
		return human("no mandate holds for " + mv.Plan + " (" + mv.Status + ": " + mv.Reason + ")")
	}
	v.Mandate = mv.Approval
	if n := len(e.State.LazyUnseen); n >= mv.Holds.MaxUnseenMerges {
		return human(strconv.Itoa(n) + " features were approved under the mandate since your last look; the next one waits for 'agentready mandate checkpoint'")
	}
	if fs == nil || head == "" || !IsIntegration(v.Target) {
		return human("the feature does not target its phase's integration branch")
	}
	base, err := e.Repo.MergeBase("refs/heads/"+v.Target, head)
	if err != nil || base == "" {
		return human("the merge base with " + v.Target + " could not be read")
	}
	change, tests, err := e.lazyChange(f, base, head)
	if err != nil {
		return human("the change could not be read: " + err.Error())
	}
	for _, t := range tests {
		if t.Head != "" {
			v.Tests = append(v.Tests, t.Path)
		}
	}
	rules := lazy.Rules{SecurityGlobs: e.Cfg.Review.SecurityGlobs, ProtectedPaths: e.Cfg.Guard.ProtectedPaths, TestGlobs: e.Cfg.Tests.Globs,
		DocGlobs: e.Cfg.Docs.Globs, MaxLines: e.Cfg.Budgets.ChangedLines}
	tier, reasons := lazy.Classify(change, rules)
	v.Tier = tier.String()
	for _, r := range reasons {
		v.Reasons = append(v.Reasons, r.Tier.String()+": "+r.Why)
	}
	ev := lazy.Evidence{Tier: tier, TierReasons: reasons, Unmet: unmet, Integrity: lazy.CheckTests(tests)}
	ev.Reviewers, ev.ImplementerModels = e.lazyReviewers(f.ID, head)
	ev.CriteriaTotal, ev.CriteriaCovered = e.lazyCriteria(s, f)
	if f.HumanTest != nil {
		ev.DemoSteps = len(f.HumanTest.Steps)
	}
	sealedWhy := ""
	ev.SealedTests, ev.SealedTouched, sealedWhy = e.sealedEvidence(fs, f.ID, head)
	if mu := mutationOf(fs, head); mu != nil {
		ev.MutationRan, ev.MutationScore = true, 1
		if mu.Planted > 0 {
			ev.MutationScore = float64(mu.Caught) / float64(mu.Planted)
		}
	}
	m := mandateFor(*mv.Holds)
	v.Area = f.Epic
	led := e.areaLedger(f.Epic)
	v.Trust = levelName(led.Level)
	m.AutoTier = trustedAutoTier(led.Level, m)
	out := lazy.Assure(ev, m)
	if sealedWhy != "" && (out.Decision == lazy.Auto || out.Decision == lazy.Checkpoint) {
		out.Decision, out.Why = lazy.Human, append([]string{sealedWhy}, out.Why...)
	} else if sealedWhy != "" && out.Decision == lazy.Human {
		out.Why = append(out.Why, sealedWhy)
	}
	v.Decision, v.Why, v.Held = string(out.Decision), append(v.Why, out.Why...), out.Held
	return v
}

// lazyChange lists what a feature changed from the merge base to its head, and the test files before and after.
func (e *Engine) lazyChange(f *items.Feature, base, head string) (lazy.Change, []lazy.TestFile, error) {
	c := lazy.Change{Risk: strings.ToLower(f.Risk), Tags: f.Tags}
	// -z gives every path as it is: without it git quotes a name holding a quote, a backslash or a tab, and a
	// quoted .github/workflows/a"b.yml would no longer match the patterns of its tier.
	num := map[string][2]int{}
	out, err := e.Repo.Run("diff", "--numstat", "-z", "--no-renames", base, head, "--")
	if err != nil {
		return c, nil, gitx.Wrap(err)
	}
	for _, l := range strings.Split(out, "\x00") {
		x := strings.SplitN(l, "\t", 3)
		if len(x) == 3 {
			a, _ := strconv.Atoi(strings.TrimSpace(x[0])) // a binary file counts as 0 lines
			d, _ := strconv.Atoi(x[1])
			num[x[2]] = [2]int{a, d}
		}
	}
	out, err = e.Repo.Run("diff", "--name-status", "-z", "--no-renames", base, head, "--")
	if err != nil {
		return c, nil, gitx.Wrap(err)
	}
	rules := lazy.Rules{TestGlobs: e.Cfg.Tests.Globs}
	var tests []lazy.TestFile
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		status := strings.TrimSpace(fields[i])
		if status == "" {
			continue
		}
		p, st := fields[i+1], status[0]
		c.Files = append(c.Files, lazy.File{Path: p, Status: st, Added: num[p][0], Removed: num[p][1], Existed: st != 'A'})
		if deps.Classify(p) != deps.None {
			c.DepsChanged = true
		}
		if rules.IsTest(p) {
			tf := lazy.TestFile{Path: p}
			if st != 'A' {
				tf.Base, _ = e.Repo.Run("show", base+":"+p)
			}
			if st != 'D' {
				tf.Head, _ = e.Repo.Run("show", head+":"+p)
			}
			tests = append(tests, tf)
		}
	}
	return c, tests, nil
}

// lazyReviewers are the review parts that passed the feature at its head, and the models of the implementer
// sessions. A part counts as fresh when its session is a reviewer session, which never held the feature's tasks:
// AgentReady gives it its own role and token and none of the implementer's notes. Every implementer session counts
// as a builder, which can only lower the independence the verdict sees.
func (e *Engine) lazyReviewers(feature, head string) ([]lazy.Reviewer, []string) {
	var out []lazy.Reviewer
	for _, rv := range e.reviewsOf(review.KindFeature, feature) {
		if rv.Status != "submitted" || rv.Verdict != review.Pass || rv.Head != head {
			continue
		}
		for _, p := range rv.Parts {
			if p.Verdict != review.Pass || p.Submitted == "" {
				continue
			}
			model := p.Model
			fresh := false
			if ss := e.State.Sessions[p.Session]; ss != nil {
				fresh = ss.Role == "reviewer"
				if model == "" {
					model = ss.Model
				}
			}
			out = append(out, lazy.Reviewer{Session: p.Session, Model: model, Fresh: fresh})
		}
	}
	var models []string
	for _, id := range sortedKeys(e.State.Sessions) {
		if ss := e.State.Sessions[id]; ss.Role == "implementer" && ss.Model != "" {
			models = append(models, ss.Model)
		}
	}
	return out, models
}

// lazyCriteria counts the feature's acceptance criteria and those with a passing named test at task done or a
// criterion evidence note.
func (e *Engine) lazyCriteria(s *items.Set, f *items.Feature) (total, covered int) {
	have := map[string]bool{}
	for _, tid := range sortedKeys(s.Tasks) {
		if s.Resolve(s.Tasks[tid].Feature) != f.ID {
			continue
		}
		if ts := e.State.Tasks[tid]; ts != nil {
			for c, tests := range ts.Tests {
				if len(tests) > 0 {
					have[c] = true
				}
			}
		}
	}
	for _, n := range e.State.Notes {
		if n.Kind == "criterion" {
			have[n.Ref] = true
		}
	}
	for _, c := range f.Acceptance {
		total++
		if have[c] {
			covered++
		}
	}
	return total, covered
}

// lazyPrerequisite is F4 under Lazy mode: the mandate approves an auto or checkpoint verdict; anything else needs a
// person's approval of the merge, as without Lazy mode.
func (e *Engine) lazyPrerequisite(s *items.Set, feature string, v *LazyVerdict) Prerequisite {
	p := Prerequisite{ID: "F4", Text: "a valid approval covers the head and the plan revision", Detail: []string{}}
	switch v.Decision {
	case string(lazy.Auto), string(lazy.Checkpoint):
		p.Pass = true
		what := "approved under the mandate of " + v.Mandate + " (" + v.Tier
		if v.Decision == string(lazy.Checkpoint) {
			what += ", listed for your next checkpoint"
		}
		p.Detail = append(p.Detail, what+")")
		return p
	case string(lazy.NotReady):
		p.Detail = append(p.Detail, "Lazy mode decides once the other prerequisites hold")
		return p
	}
	if h := e.approvalPrerequisite(s, feature); h.Pass {
		h.Detail = append(h.Detail, "Lazy mode asked a person: "+strings.Join(v.Why, "; "))
		return h
	}
	p.Detail = append(p.Detail, "Lazy mode asks a person: "+strings.Join(v.Why, "; "))
	p.Command = "agentready approval request --feature " + feature
	if v.Decision == string(lazy.Stop) {
		p.Command = "a person looks first: the run is stopped"
	}
	return p
}

var levelNames = []string{"watched", "standard", "trusted"}

func levelName(l lazy.Level) string {
	if int(l) >= 0 && int(l) < len(levelNames) {
		return levelNames[l]
	}
	return "standard"
}

// areaLedger is the earned trust of an area; an area with no record starts at standard.
func (e *Engine) areaLedger(area string) lazy.Ledger {
	l := lazy.Ledger{Level: lazy.Standard}
	if a := e.State.LazyAreas[area]; a != nil {
		for i, n := range levelNames {
			if n == a.Level {
				l.Level = lazy.Level(i)
			}
		}
		l.Streak = a.Streak
	}
	return l
}

// trustedAutoTier is the auto tier after the trust an area earned: watched merges only T0 without a listing, standard
// keeps what the person granted, and trusted widens it to the checkpoint tier (T2 at most). T3 never merges unattended.
func trustedAutoTier(l lazy.Level, m lazy.Mandate) lazy.Tier {
	switch l {
	case lazy.Watched:
		return lazy.T0
	case lazy.Trusted:
		if t := min(lazy.T2, m.CheckpointTier); t > m.AutoTier {
			return t
		}
	}
	return m.AutoTier
}

// lazyRequest decides a request under the mandate. Only housekeeping that a person can always undo is approved
// without them: deleting the branch of a feature already merged (its tip stays as an archive tag), and deleting files
// that the feature's own branch created or that git never tracked (a tracked file stays in git's history, an
// untracked one is moved to the vault's backups). Everything else, and anything touching a protected or sensitive
// path, waits for a person as without Lazy mode. It returns the plan approval holding the mandate and why, or "".
func (e *Engine) lazyRequest(q *approval.Request) (mandate, why string) {
	if !e.lazyOn() {
		return "", ""
	}
	s, err := e.LoadItems()
	if err != nil {
		return "", ""
	}
	active := func(feature string) string {
		f := s.Features[s.Resolve(feature)]
		if f == nil {
			return ""
		}
		mv, err := e.Mandate(f.Plan)
		if err != nil || mv.Status != MandateActive {
			return ""
		}
		return mv.Approval
	}
	switch q.Kind {
	case request.DeleteBranch:
		name := strings.TrimPrefix(q.Ref, "refs/heads/")
		for _, id := range sortedKeys(e.State.Features) {
			fs := e.State.Features[id]
			if fs.Branch != name || fs.Status != "integrated" {
				continue
			}
			target := e.targetOf(fs)
			th, ok, err := e.Repo.RevParse("refs/heads/" + target)
			if err != nil || !ok {
				return "", ""
			}
			if in, _ := e.Repo.IsAncestor(q.Oid, th); !in {
				return "", "" // commits on the branch that the target does not have
			}
			if m := active(id); m != "" {
				return m, "the branch of " + id + ", already merged into " + target + "; its tip stays as archive/" + name
			}
		}
	case request.DeleteFile:
		if q.Task == "" || len(q.Files) == 0 {
			return "", ""
		}
		t := s.Tasks[s.Resolve(q.Task)]
		if t == nil {
			return "", ""
		}
		feature := s.Resolve(t.Feature)
		fs := e.State.Features[feature]
		if fs == nil || fs.Branch == "" || fs.Status == "integrated" {
			return "", ""
		}
		base, err := e.Repo.MergeBase("refs/heads/"+e.targetOf(fs), "refs/heads/"+fs.Branch)
		if err != nil || base == "" {
			return "", ""
		}
		rules := lazy.Rules{SecurityGlobs: e.Cfg.Review.SecurityGlobs, ProtectedPaths: e.Cfg.Guard.ProtectedPaths, TestGlobs: e.Cfg.Tests.Globs}
		names, except := guard.SecretNames()
		for _, f := range q.Files {
			// A secrets file the request would move into the vault's backups, which the vault repository keeps: a
			// person decides where it goes.
			if base := strings.ToLower(path.Base(f.Path)); globLower(names, base) && !globLower(except, base) {
				return "", ""
			}
			if tier, _ := lazy.Classify(lazy.Change{Files: []lazy.File{{Path: f.Path, Status: 'D'}}}, rules); tier > lazy.T1 {
				return "", "" // protected, sensitive, CI or agent files: a person decides
			}
			if f.Tracked {
				if at, _ := e.Repo.Ok("cat-file", "-e", base+":"+f.Path); at {
					return "", "" // the file existed before the feature
				}
			}
		}
		if m := active(feature); m != "" {
			return m, "files that " + feature + " created on its own branch, or that git never tracked"
		}
	}
	return "", ""
}

// globLower matches a lower-case name against patterns without regard to case.
func globLower(patterns []string, name string) bool {
	for _, p := range patterns {
		if core.GlobMatch(strings.ToLower(p), name) {
			return true
		}
	}
	return false
}

// tripwireFile counts the guard's denials of the current Lazy mode run, outside the worklog so that an allowed call
// costs no vault commit. It is in the vault's untracked cache, which only the engine writes: in tmp/, which agents
// may write, the agent the tripwire watches could reset its own count.
const tripwireFile = "state/cache/lazy-denials.json"

type denials struct {
	Session string `json:"session"`
	InARow  int    `json:"in_a_row"`
	Total   int    `json:"total"`
}

// lazyTripwire counts a guard decision under Lazy mode and sets the emergency stop when the agent keeps running into
// the guard: lazy.tripwires.denials_in_a_row denials with no allowed call between them, or denials_total in one
// session. Only a person clears the stop. Counting never changes the decision.
func (e *Engine) lazyTripwire(denied bool) {
	if !e.lazyOn() || e.State.Stop != nil {
		return
	}
	var d denials
	path := e.V.Path(filepath.FromSlash(tripwireFile))
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &d)
	}
	if sid := e.SessionID(); d.Session != sid {
		d = denials{Session: sid}
	}
	if !denied {
		if d.InARow == 0 {
			return // nothing to reset: no write for an ordinary allowed call
		}
		d.InARow = 0
	} else {
		d.InARow++
		d.Total++
	}
	if b, err := json.Marshal(d); err == nil {
		_ = platform.MkdirAll(filepath.Dir(path))
		_ = platform.WriteFile(path, b, 0o644)
	}
	t := e.Cfg.Lazy.Tripwires
	if denied {
		t = e.lazyHolds().Tripwires
	}
	reason := ""
	switch {
	case denied && d.InARow >= t.DenialsInARow:
		reason = fmt.Sprintf("Lazy mode tripwire: the guard denied %d calls in a row", d.InARow)
	case denied && d.Total >= t.DenialsTotal:
		reason = fmt.Sprintf("Lazy mode tripwire: the guard denied %d calls in this session", d.Total)
	default:
		return
	}
	_ = e.MutateDuringStop("lazy tripwire", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "stop.set", Data: map[string]any{"reason": reason, "by": "lazy tripwire"}}); err != nil {
			return err
		}
		tx.Commit("stop: " + reason)
		return e.V.Write("state/STOP", []byte(reason+"\n"))
	})
}
