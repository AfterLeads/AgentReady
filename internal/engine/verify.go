package engine

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/verify"
)

// DefaultGateTimeout applies to a gate without timeout_seconds.
const DefaultGateTimeout = 10 * time.Minute

// reportLimit bounds a report or coverage file read into memory.
const reportLimit = 64 << 20

// GateResult is one gate of a verification run.
type GateResult struct {
	ID          string   `json:"id"`
	Command     string   `json:"command"`
	Tags        []string `json:"tags,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Isolated    bool     `json:"isolated,omitempty"`
	// Skipped is set when the gate's paths matched nothing the work changed, so it did not run.
	Skipped bool `json:"skipped,omitempty"`
	// Reused names the run whose passing result this is: the gate's inputs, settings and engine were unchanged.
	Reused          string              `json:"reused,omitempty"`
	Result          string              `json:"result"` // pass | fail | timeout | error
	ExitCode        int                 `json:"exit_code"`
	DurationMS      int64               `json:"duration_ms"`
	Summary         string              `json:"summary"`
	Parser          string              `json:"parser"`
	Tests           *verify.Counts      `json:"tests,omitempty"`
	Failing         []string            `json:"failing_tests,omitempty"`
	Criteria        verify.Criteria     `json:"criteria"`
	Coverage        *float64            `json:"coverage,omitempty"`
	CoverageMin     int                 `json:"coverage_min,omitempty"`
	CoverageBase    *float64            `json:"coverage_baseline,omitempty"`
	Flaky           bool                `json:"flaky,omitempty"`
	FlakyWith       string              `json:"flaky_with,omitempty"`
	FlakyTests      []string            `json:"flaky_tests,omitempty"`
	Log             string              `json:"log"`
	Truncated       bool                `json:"truncated,omitempty"`
	Results         []verify.TestResult `json:"results,omitempty"`
	coverageProblem string
}

// ToolVersion is one tool of the environment record.
type ToolVersion struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Pin     string `json:"pin,omitempty"`
	Matches bool   `json:"matches"`
	Error   string `json:"error,omitempty"`
}

// VerifyRecord is a verification run (state/runs/AR-RUN-*/run.json).
type VerifyRecord struct {
	ID            string            `json:"id"`
	Kind          string            `json:"kind"` // verify
	Profile       string            `json:"profile"`
	Result        string            `json:"result"` // pass | fail
	Gates         []*GateResult     `json:"gates"`
	Criteria      verify.Criteria   `json:"criteria"`
	Task          string            `json:"task,omitempty"`
	Feature       string            `json:"feature,omitempty"`
	Review        string            `json:"review,omitempty"`
	Session       string            `json:"session,omitempty"`
	Role          string            `json:"role,omitempty"`
	Branch        string            `json:"branch"`
	Head          string            `json:"head"`
	Tree          string            `json:"tree"`
	Dirty         bool              `json:"dirty"`
	DirtyFiles    []string          `json:"dirty_files,omitempty"`
	Evidence      bool              `json:"evidence"` // a clean run: it counts as evidence
	Full          bool              `json:"full"`     // every configured gate ran
	LastKnownGood bool              `json:"last_known_good"`
	Flaky         bool              `json:"flaky"`
	Environment   map[string]string `json:"environment"`
	Tools         []ToolVersion     `json:"tools"`
	Started       string            `json:"started"`
	Finished      string            `json:"finished"`
	DurationMS    int64             `json:"duration_ms"`
	Dir           string            `json:"dir"`
	// Waived lists the gates an approved waiver skipped in this run; WaiverNotes says why a waiver did not apply.
	Waived      []Waived `json:"waived,omitempty"`
	WaiverNotes []string `json:"waiver_notes,omitempty"`
}

// Failed lists the gates that did not pass.
func (r *VerifyRecord) Failed() []string {
	var out []string
	for _, g := range r.Gates {
		if g.Result != verify.Pass {
			out = append(out, g.ID)
		}
	}
	return out
}

// VerifyOptions selects what verify runs.
type VerifyOptions struct {
	Profile string
	Gates   []string
	Task    string
	Feature string
	// Review is the review whose reviewer runs the verification itself; the run is attached to it.
	Review string
	// Progress is told when a gate starts (res nil) and when it has finished.
	Progress func(gate config.Gate, res *GateResult)
	// Fresh runs every gate, reusing no earlier result.
	Fresh bool
}

// ResolveGates returns the gates of a profile, or the named gates.
func (e *Engine) ResolveGates(profile string, ids []string) (string, []config.Gate, error) {
	if len(ids) > 0 {
		var out []config.Gate
		seen := map[string]bool{}
		for _, id := range ids {
			g, ok := e.Cfg.Gate(id)
			if !ok {
				return "", nil, core.M("AR-E0820", "{gate}", id, "{gates}", e.gateIDs())
			}
			if seen[g.ID] { // a gate named twice runs once, and counts once towards a run of every gate
				continue
			}
			seen[g.ID] = true
			out = append(out, g)
		}
		if profile == "" {
			profile = "custom"
		}
		return profile, out, nil
	}
	if profile == "" {
		profile = "task"
	}
	list, ok := e.Cfg.ProfileGates(profile)
	if !ok {
		return "", nil, core.M("AR-E0823", "{profile}", profile)
	}
	if len(list) == 0 {
		return "", nil, core.M("AR-E0821", "{profile}", profile)
	}
	out := make([]config.Gate, 0, len(list))
	seen := map[string]bool{}
	for _, id := range list {
		g, _ := e.Cfg.Gate(id)
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		out = append(out, g)
	}
	return profile, out, nil
}

func (e *Engine) gateIDs() string {
	var ids []string
	for _, g := range e.Cfg.Gates {
		ids = append(ids, g.ID)
	}
	if len(ids) == 0 {
		return "none (config.yaml has no gates)"
	}
	return strings.Join(ids, ", ")
}

// Verify runs gates and stores a run. Gates run one after another without the vault lock. A run on a dirty
// tree is recorded but is not evidence. A failed run returns the record together with AR-E0822.
func (e *Engine) Verify(o VerifyOptions) (*VerifyRecord, error) {
	var rev *state.Review
	if o.Review != "" {
		r, _, err := e.openPart(o.Review)
		if err != nil {
			return nil, err
		}
		if r.Kind != "feature" {
			return nil, core.M("AR-E0910", "{review}", r.ID, "{status}", "a plan review", "{why}", "a plan review checks the plan, not the code",
				"{do}", "run 'agentready plan check "+r.Plan+"' instead")
		}
		rev = r
		if o.Profile == "" && len(o.Gates) == 0 {
			if _, ok := e.Cfg.ProfileGates("feature"); ok {
				o.Profile = "feature"
			}
		}
	}
	profile, gates, err := e.ResolveGates(o.Profile, o.Gates)
	if err != nil {
		return nil, err
	}
	session := e.SessionID()
	rec := &VerifyRecord{Kind: "verify", Profile: profile, Session: session, Started: e.Stamp(), Environment: map[string]string{}, Tools: []ToolVersion{}}
	if session != "" {
		if _, err := e.RequireSession("verify"); err != nil {
			return nil, err
		}
		rec.Role = e.State.Sessions[session].Role
	}
	if o.Task != "" || o.Feature != "" {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		if o.Task != "" {
			t := s.Tasks[s.Resolve(o.Task)]
			if t == nil {
				return nil, notFound(o.Task, "task", "run 'agentready next'")
			}
			rec.Task, rec.Feature = t.ID, t.Feature
		}
		if o.Feature != "" {
			f := s.Features[s.Resolve(o.Feature)]
			if f == nil {
				return nil, notFound(o.Feature, "feature", "run 'agentready plan show <plan>'")
			}
			rec.Feature = f.ID
		}
	} else if rev == nil {
		rec.Task = e.leasedTask(session)
	}
	if rev != nil {
		rec.Review, rec.Feature, rec.Task = rev.ID, rev.Feature, ""
	}
	rec.Full = len(gates) == len(e.Cfg.Gates)
	if err := e.positionOf(rec); err != nil {
		return nil, err
	}
	if o.Task != "" || o.Feature != "" {
		ids := make([]string, 0, len(gates))
		for _, g := range gates {
			ids = append(ids, g.ID)
		}
		waived, void := e.waiversFor(rec, ids)
		rec.Waived, rec.WaiverNotes = waived, void
		if len(waived) > 0 {
			skip := map[string]bool{}
			for _, w := range waived {
				skip[w.Gate] = true
			}
			kept := gates[:0:0]
			for _, g := range gates {
				if !skip[g.ID] {
					kept = append(kept, g)
				}
			}
			gates, rec.Full = kept, false
		}
	}
	// Allocate the run and record that it started: the gates get its identifier and report directory.
	err = e.MutateDuringStop("verify", func(tx *Tx) error {
		id, err := e.V.Allocate(core.KindRUN)
		if err != nil {
			return err
		}
		rec.ID, rec.Dir = id, "state/runs/"+id
		ids := make([]string, 0, len(gates))
		for _, g := range gates {
			ids = append(ids, g.ID)
		}
		if err := platform.MkdirAll(e.V.Path(rec.Dir)); err != nil {
			return err
		}
		return tx.Emit(eventlog.Event{Type: "run.started", Subject: runSubject(rec),
			Data: map[string]any{"profile": profile, "gates": ids, "head": rec.Head, "dirty": rec.Dirty, "waived": rec.Waived}})
	})
	if err != nil {
		return nil, err
	}
	reportDir := e.V.Path(rec.Dir)
	rec.Environment = map[string]string{"AGENTREADY": "1", "AGENTREADY_RUN": rec.ID, "AGENTREADY_REPORT_DIR": reportDir}
	pattern := e.criterionPattern()
	var parts []verify.Criteria
	logs := map[string][]byte{}
	keys := map[string]string{}
	for _, g := range gates {
		if o.Progress != nil {
			o.Progress(g, nil)
		}
		var res *GateResult
		var out []byte
		if len(g.Inputs) > 0 && !g.Isolated {
			keys[g.ID] = e.inputsKey(g, e.Work.Dir)
			if !o.Fresh {
				if res = e.reusedResult(g, keys[g.ID], rec); res != nil {
					out = []byte(res.Summary + "\n")
				}
			}
		}
		if res == nil {
			res, out = e.runGate(g, rec, reportDir, pattern)
		}
		logs[res.Log] = out
		parts = append(parts, res.Criteria)
		rec.Gates = append(rec.Gates, res)
		rec.DurationMS += res.DurationMS
		if o.Progress != nil {
			o.Progress(g, res)
		}
	}
	rec.Criteria = verify.Merge(parts...)
	rec.Tools = e.ToolVersions()
	rec.Finished = e.Stamp()
	rec.Result = verify.Pass
	if len(rec.Failed()) > 0 {
		rec.Result = verify.Fail
	}
	rec.Evidence = !rec.Dirty
	err = e.MutateDuringStop("verify", func(tx *Tx) error {
		for name, out := range logs {
			if err := e.V.Write(name, []byte(secrets.Redact(string(out)))); err != nil {
				return err
			}
		}
		if err := e.redactRunDir(rec.Dir); err != nil {
			return err
		}
		if err := e.detectFlaky(tx, rec); err != nil {
			return err
		}
		rec.LastKnownGood = rec.Result == verify.Pass && rec.Evidence && rec.Full && rec.Branch != ""
		for _, g := range rec.Gates {
			g.Results = nil // the test list is in the gate's report; the record keeps the summary
		}
		if err := e.V.WriteJSON(rec.Dir+"/run.json", rec); err != nil {
			return err
		}
		if err := e.rememberResults(rec, keys); err != nil {
			return err
		}
		results := map[string]string{}
		for _, g := range rec.Gates {
			results[g.ID] = g.Result
		}
		if err := tx.Emit(eventlog.Event{Type: "run.completed", Subject: runSubject(rec), Data: map[string]any{
			"profile": rec.Profile, "result": rec.Result, "gates": results, "covered": rec.Criteria.Covered, "failing_criteria": rec.Criteria.Failing,
			"dirty": rec.Dirty, "evidence": rec.Evidence, "full": rec.Full, "flaky": rec.Flaky, "branch": rec.Branch, "head": rec.Head, "tree": rec.Tree,
			"last_known_good": rec.LastKnownGood, "duration_ms": rec.DurationMS, "protected": e.atProtectedHead(rec)}}); err != nil {
			return err
		}
		if err := e.renewLeases(tx, session); err != nil {
			return err
		}
		tx.Commit("verify " + rec.ID + " (" + rec.Profile + "): " + rec.Result)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if failed := rec.Failed(); len(failed) > 0 {
		return rec, core.M("AR-E0822", "{failed}", strings.Join(failed, ", "), "{n}", strconv.Itoa(len(failed)), "{total}", strconv.Itoa(len(rec.Gates)),
			"{run}", rec.ID, "{dir}", path.Join(brand.VaultDir, rec.Dir)).With("run", rec.ID)
	}
	return rec, nil
}

// redactRunDir redacts the secrets in the text files the gates wrote into the run's folder (their reports, with the
// output a JUnit file keeps): the folder is committed to the vault's history, like the gate logs.
func (e *Engine) redactRunDir(dir string) error {
	root := e.V.Path(filepath.FromSlash(dir))
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, rerr := platform.ReadFile(p, reportLimit)
		if rerr != nil || binary(b) {
			return nil //nolint:nilerr // a file that cannot be read as a report, or a binary one, holds no text to redact
		}
		red := secrets.Redact(string(b))
		if red == string(b) {
			return nil
		}
		rel, rerr := filepath.Rel(e.V.Dir, p)
		if rerr != nil {
			return rerr
		}
		return e.V.Write(filepath.ToSlash(rel), []byte(red))
	})
}

func runSubject(rec *VerifyRecord) map[string]string {
	subj := map[string]string{"run": rec.ID}
	if rec.Task != "" {
		subj["task"] = rec.Task
	}
	if rec.Feature != "" {
		subj["feature"] = rec.Feature
	}
	if rec.Review != "" {
		subj["review"] = rec.Review
	}
	return subj
}

// positionOf records branch, head, tree and the dirty files. The tree of a dirty working tree is written with a
// temporary index, so that two runs on the same uncommitted content compare equal.
func (e *Engine) positionOf(rec *VerifyRecord) error {
	rec.Branch, _ = e.Work.Branch()
	head, err := e.Work.Head()
	if err != nil {
		return err
	}
	rec.Head = head
	dirty, err := e.dirtyFiles()
	if err != nil {
		return err
	}
	rec.Dirty, rec.DirtyFiles = len(dirty) > 0, dirty
	if !rec.Dirty && head != "" {
		rec.Tree, err = e.Work.TreeOf(head)
		return err
	}
	if err := platform.MkdirAll(e.V.Path("tmp")); err != nil {
		return err
	}
	_, rec.Tree, err = e.Work.WorkTree(e.V.Path("tmp", "verify-index-"+strconv.Itoa(platform.PID())), []string{brand.VaultDir})
	return err
}

func (e *Engine) criterionPattern() *regexp.Regexp {
	if re, err := regexp.Compile(e.Cfg.Tests.CriterionPattern); err == nil && e.Cfg.Tests.CriterionPattern != "" {
		return re
	}
	return regexp.MustCompile(`AR[-_]AC[-_][0-9]{4,}`)
}

// runGate executes one gate and reads its report and coverage. It returns the result and the gate's output for the
// log file.
func (e *Engine) runGate(g config.Gate, rec *VerifyRecord, reportDir string, pattern *regexp.Regexp) (*GateResult, []byte) {
	res := &GateResult{ID: g.ID, Command: g.Run, Tags: g.Tags, Environment: g.Environment, Parser: g.Parser, Log: rec.Dir + "/" + g.ID + ".log"}
	if res.Parser == "" {
		res.Parser = "none"
	}
	timeout := DefaultGateTimeout
	if g.Timeout > 0 {
		timeout = time.Duration(g.Timeout) * time.Second
	}
	extra := []string{"AGENTREADY=1", "AGENTREADY_RUN=" + rec.ID, "AGENTREADY_REPORT_DIR=" + reportDir}
	keys := make([]string, 0, len(g.Env))
	for k := range g.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		extra = append(extra, k+"="+g.Env[k])
	}
	if why, skip := e.pathsSkip(g, rec); skip {
		res.Result, res.Summary, res.Skipped = verify.Pass, why, true
		return res, []byte(why + "\n")
	}
	dir := e.Work.Dir
	if g.Isolated {
		// A pristine checkout of the head commit, so untracked and changed files cannot sway the gate.
		tmp, cleanup, ierr := e.isolatedTree(rec.Head)
		if ierr != nil {
			res.Result, res.Summary = "error", "could not make the isolated working tree: "+ierr.Error()
			return res, nil
		}
		defer cleanup()
		dir, res.Isolated = tmp, true
	}
	if g.Run == verify.BuiltinDocsLinks {
		return e.docsLinkGate(res, dir)
	}
	if slices.Contains(config.CheckGates, g.Run) {
		return e.findingsGate(res, g.Run, dir, rec)
	}
	pr, err := platform.Run(platform.Cmd{Args: platform.ShellArgs(g.Run), Dir: dir, Extra: extra, Timeout: timeout, Cap: OutputCap})
	res.DurationMS, res.ExitCode, res.Truncated = pr.Duration.Milliseconds(), pr.ExitCode, pr.Truncated
	out := append(append([]byte{}, pr.Stdout...), pr.Stderr...)
	switch {
	case err != nil:
		res.Result, res.Summary = "error", "could not start: "+err.Error()
		return res, out
	case pr.TimedOut:
		res.Result, res.Summary = "timeout", "timed out after "+timeout.String()
	case pr.ExitCode != 0:
		res.Result, res.Summary = verify.Fail, "exit code "+strconv.Itoa(pr.ExitCode)
	default:
		res.Result, res.Summary = verify.Pass, "exit code 0"
	}
	// Test results: the declared report, or standard output when the gate names none.
	if res.Parser != "none" {
		data, where := pr.Stdout, "standard output"
		if g.Report != "" {
			b, file, rerr := e.readReport(g.Report, reportDir, dir)
			if rerr != nil {
				res.fail("report " + g.Report + " not found")
				return res, out
			}
			data, where = b, file
		}
		results, perr := verify.Parse(res.Parser, data)
		if perr != nil && res.Result == verify.Pass {
			res.fail(res.Parser + " report in " + where + " could not be read: " + perr.Error())
		}
		c := verify.Count(results)
		res.Tests, res.Failing, res.Results = &c, verify.Failing(results), results
		res.Criteria = verify.MapCriteria(results, pattern)
		if res.Result == verify.Pass && c.Failed > 0 {
			res.fail(strconv.Itoa(c.Failed) + " tests failed although the command exited 0")
		}
		res.Summary += " · " + strconv.Itoa(c.Passed) + " passed, " + strconv.Itoa(c.Failed) + " failed, " + strconv.Itoa(c.Skipped) + " skipped"
	} else if res.Result == verify.Pass && len(e.Cfg.Tests.Globs) > 0 {
		// Fallback: the identifiers present in test files, counted because the gate passed.
		res.Criteria = verify.Criteria{Covered: e.scanTestFiles(dir, pattern)}
	}
	if g.Coverage.Format != "" {
		e.readCoverage(g, res, reportDir, dir)
	}
	return res, out
}

// fail fails a gate for a reason found after its command ended. A gate that failed already keeps what it says (the
// exit code, the tests) and gets the reason added, so its summary still names why it failed first.
func (r *GateResult) fail(summary string) {
	if r.Result == verify.Pass {
		r.Result, r.Summary = verify.Fail, summary
		return
	}
	r.Summary += " · " + summary
}

// readReport finds a report in the run's report directory first, then relative to the repository root.
func (e *Engine) readReport(name, reportDir, root string) ([]byte, string, error) {
	var candidates []string
	if filepath.IsAbs(name) {
		candidates = []string{name}
	} else {
		candidates = []string{filepath.Join(reportDir, filepath.FromSlash(name)), filepath.Join(root, filepath.FromSlash(name))}
	}
	for _, c := range candidates {
		if platform.Exists(c) {
			b, err := platform.ReadFile(c, reportLimit)
			return b, name, err
		}
	}
	return nil, name, errors.New("not found")
}

func (e *Engine) readCoverage(g config.Gate, res *GateResult, reportDir, root string) {
	b, _, err := e.readReport(g.Coverage.Report, reportDir, root)
	if err != nil || g.Coverage.Report == "" {
		res.coverageProblem = "coverage report " + g.Coverage.Report + " not found"
		res.fail(res.coverageProblem)
		return
	}
	v, err := verify.ParseCoverage(g.Coverage.Format, b)
	if err != nil {
		res.coverageProblem = err.Error()
		res.fail("coverage: " + err.Error())
		return
	}
	v = verify.Round2(v)
	res.Coverage, res.CoverageMin = &v, g.Coverage.Min
	var base *float64
	if g.Coverage.Ratchet {
		base = e.baselineCoverage(g.ID)
		res.CoverageBase = base
	}
	if why := verify.CheckCoverage(v, g.Coverage.Min, g.Coverage.Ratchet, base); why != "" {
		res.coverageProblem = why
		res.fail(why)
		return
	}
	res.Summary += " · coverage " + verify.Pct(v)
}

// baselineCoverage is a gate's coverage at the target branch's last known good (the default branch).
func (e *Engine) baselineCoverage(gate string) *float64 {
	target := e.State.DefaultBranch
	run := e.State.LKGRun[target]
	if run == "" {
		return nil
	}
	var r VerifyRecord
	if ok, err := e.V.ReadJSON("state/runs/"+run+"/run.json", &r); err != nil || !ok {
		return nil
	}
	for _, g := range r.Gates {
		if g.ID == gate {
			return g.Coverage
		}
	}
	return nil
}

func (e *Engine) scanTestFiles(root string, pattern *regexp.Regexp) []string {
	files, err := gitx.Repo{Dir: root}.LsWorkFiles()
	if err != nil {
		return nil
	}
	contents := map[string][]byte{}
	for _, f := range files {
		if !core.GlobAny(e.Cfg.Tests.Globs, f) {
			continue
		}
		if b, err := readRegular(filepath.Join(root, filepath.FromSlash(f)), 8<<20); err == nil {
			contents[f] = b
		}
	}
	return verify.ScanFiles(contents, pattern)
}

// detectFlaky compares every gate with the latest earlier clean run of the same gate on the same head and tree. A
// different result there is flakiness: the gate and the run are marked, flaky.detected is recorded with the tests
// whose results differ, and a known-issue candidate goes to the memory inbox.
func (e *Engine) detectFlaky(tx *Tx, rec *VerifyRecord) error {
	if rec.Dirty || rec.Head == "" {
		return nil
	}
	earlier := e.verifyRuns(func(r *VerifyRecord) bool {
		return r.ID != rec.ID && !r.Dirty && r.Head == rec.Head && r.Tree == rec.Tree
	})
	for _, g := range rec.Gates {
		for _, prev := range earlier {
			pg := prev.gate(g.ID)
			if pg == nil {
				continue
			}
			if pg.Result != g.Result && (pg.Result == verify.Pass || g.Result == verify.Pass) {
				var prevResults []verify.TestResult
				_, _ = e.V.ReadJSON(prev.Dir+"/"+g.ID+".tests.json", &prevResults)
				g.Flaky, g.FlakyWith, g.FlakyTests = true, prev.ID, verify.Differing(prevResults, g.Results)
				rec.Flaky = true
				if err := tx.Emit(eventlog.Event{Type: "flaky.detected", Subject: map[string]string{"run": rec.ID, "gate": g.ID},
					Data: map[string]any{"earlier": prev.ID, "earlier_result": pg.Result, "result": g.Result, "tests": g.FlakyTests, "head": rec.Head}}); err != nil {
					return err
				}
				note := map[string]any{"id": "flaky-" + rec.ID + "-" + g.ID, "text": "Gate " + g.ID + " is flaky: " + pg.Result + " in " + prev.ID + ", " + g.Result +
					" in " + rec.ID + " on the same tree" + testsText(g.FlakyTests), "tags": []string{"known-issue", "flaky", "gate:" + g.ID},
					"session": rec.Session, "at": rec.Finished}
				if err := e.V.AppendJSONL("state/inbox.jsonl", note); err != nil {
					return err
				}
			}
			break // compare with the latest earlier run of the gate only
		}
	}
	// Keep the test list of each gate next to the run, for later comparisons.
	for _, g := range rec.Gates {
		if len(g.Results) > 0 {
			if err := e.V.WriteJSON(rec.Dir+"/"+g.ID+".tests.json", g.Results); err != nil {
				return err
			}
		}
	}
	return nil
}

func testsText(tests []string) string {
	if len(tests) == 0 {
		return ""
	}
	if len(tests) > 5 {
		return "; tests: " + strings.Join(tests[:5], ", ") + " and " + strconv.Itoa(len(tests)-5) + " more"
	}
	return "; tests: " + strings.Join(tests, ", ")
}

func (r *VerifyRecord) gate(id string) *GateResult {
	for _, g := range r.Gates {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// verifyRuns returns stored verification runs that match, newest first.
func (e *Engine) verifyRuns(match func(*VerifyRecord) bool) []*VerifyRecord {
	return e.runRecords(func(r *VerifyRecord) bool { return r.Kind == "verify" && match(r) })
}

// runRecords lists the stored runs of every kind, verification runs and imports, that match, newest first.
func (e *Engine) runRecords(match func(*VerifyRecord) bool) []*VerifyRecord {
	ents, err := platform.ListDir(e.V.Path("state", "runs"))
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(ents))
	for _, ent := range ents {
		if ent.IsDir() && strings.HasPrefix(ent.Name(), "AR-RUN-") {
			names = append(names, ent.Name())
		}
	}
	newestFirst(names)
	var out []*VerifyRecord
	for _, n := range names {
		var r VerifyRecord
		if ok, err := e.V.ReadJSON("state/runs/"+n+"/run.json", &r); err != nil || !ok {
			continue
		}
		if match(&r) {
			out = append(out, &r)
		}
	}
	return out
}

// newestFirst orders identifiers of one kind from the newest: by their number, so that AR-RUN-10000 comes before
// AR-RUN-9999 (the number is zero-padded to four digits, then grows).
func newestFirst(ids []string) {
	sort.Slice(ids, func(i, j int) bool {
		if len(ids[i]) != len(ids[j]) {
			return len(ids[i]) > len(ids[j])
		}
		return ids[i] > ids[j]
	})
}

// VerifyRun reads a stored verification run.
func (e *Engine) VerifyRun(id string) (*VerifyRecord, error) {
	var r VerifyRecord
	ok, err := e.V.ReadJSON("state/runs/"+id+"/run.json", &r)
	if err != nil {
		return nil, err
	}
	if !ok || r.Kind != "verify" {
		return nil, notFound(id, "verification run", "run 'agentready verify' to create one")
	}
	return &r, nil
}

// ToolVersions runs the version command of every configured tool.
func (e *Engine) ToolVersions() []ToolVersion {
	out := []ToolVersion{}
	for _, t := range e.Cfg.Env.Tools {
		tv := ToolVersion{Name: t.Name, Pin: t.Pin}
		cmd := t.VersionCmd
		if cmd == "" {
			cmd = t.Name + " --version"
		}
		res, err := platform.Run(platform.Cmd{Args: platform.ShellArgs(cmd), Dir: e.Work.Dir, Timeout: 30 * time.Second, Cap: 4096})
		switch {
		case err != nil:
			tv.Error = err.Error()
		case res.TimedOut:
			tv.Error = "timed out"
		case res.ExitCode != 0:
			tv.Error = "exit code " + strconv.Itoa(res.ExitCode)
		default:
			tv.Version = verify.ExtractVersion(string(res.Stdout) + string(res.Stderr))
		}
		tv.Matches = tv.Error == "" && verify.PinMatches(tv.Version, t.Pin)
		out = append(out, tv)
	}
	return out
}

// EnvCheck compares the configured tools with their pins.
func (e *Engine) EnvCheck() ([]ToolVersion, error) {
	tools := e.ToolVersions()
	var bad []string
	for _, t := range tools {
		if !t.Matches {
			what := t.Name + " " + t.Version
			if t.Error != "" {
				what = t.Name + " (" + t.Error + ")"
			}
			bad = append(bad, what+", pinned "+t.Pin)
		}
	}
	if len(bad) > 0 {
		return tools, core.M("AR-E0824", "{n}", strconv.Itoa(len(bad)), "{tools}", strings.Join(bad, "; ")).With("tools", bad)
	}
	return tools, nil
}

// atProtectedHead reports whether a run was made on a clean tree at the head of a protected branch.
func (e *Engine) atProtectedHead(rec *VerifyRecord) bool {
	if rec.Dirty || rec.Branch == "" {
		return false
	}
	_, ok := e.State.Protected[rec.Branch]
	return ok
}
