package engine

import (
	"errors"
	"github.com/afterleads/agentready/internal/config"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/checks"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/verify"
)

// isolatedTree checks head out, detached, in a new temporary working tree outside the repository and
// returns its directory and the function that removes it.
func (e *Engine) isolatedTree(head string) (string, func(), error) {
	if head == "" {
		return "", nil, core.M("AR-E0201", "{problem}", "an isolated gate needs a commit", "{where}", "commit first: the gate runs on a checkout of the head commit")
	}
	parent, err := os.MkdirTemp("", "agentready-isolated-")
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(parent, "tree")
	if err := e.Work.WorktreeAddDetached(dir, head); err != nil {
		_ = platform.RemoveAll(parent)
		return "", nil, err
	}
	return dir, func() {
		_ = e.Work.WorktreeDiscard(dir)
		_ = platform.RemoveAll(parent)
	}, nil
}

// docsLinkGate is the built-in documentation gate: the relative links and anchors of the Markdown
// files that docs.globs names, tracked or not, must resolve in root.
func (e *Engine) docsLinkGate(res *GateResult, root string) (*GateResult, []byte) {
	files, err := gitx.Repo{Dir: root}.LsWorkFiles()
	if err != nil {
		res.Result, res.Summary = "error", "could not list the files: "+err.Error()
		return res, nil
	}
	docs := map[string][]byte{}
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f), ".md") || !core.GlobAny(e.Cfg.Docs.Globs, f) {
			continue
		}
		if b, rerr := readRegular(filepath.Join(root, filepath.FromSlash(f)), reportLimit); rerr == nil {
			docs[f] = b
		}
	}
	exists := func(p string) bool { return platform.Exists(filepath.Join(root, filepath.FromSlash(p))) }
	broken := verify.DocLinks(docs, exists)
	var out strings.Builder
	for _, b := range broken {
		out.WriteString(b.String() + "\n")
	}
	if len(broken) == 0 {
		res.Result, res.Summary = verify.Pass, strconv.Itoa(len(docs))+" Markdown files, every relative link resolves"
		out.WriteString(res.Summary + "\n")
		return res, []byte(out.String())
	}
	res.Result, res.ExitCode = verify.Fail, 1
	res.Summary = strconv.Itoa(len(broken)) + " broken links in " + strconv.Itoa(len(docs)) + " Markdown files; the first is " + broken[0].String()
	return res, []byte(out.String())
}

// checkReadLimit is the largest file the content checks read; larger files are only measured.
const checkReadLimit = 8 << 20

// workTree is the checks' view of a working tree: the files git lists, measured and read from disk.
type workTree struct {
	root  string
	paths []string
}

func (w workTree) Paths() []string { return w.paths }

func (w workTree) Size(p string) int64 {
	st, err := platform.Stat(filepath.Join(w.root, filepath.FromSlash(p)))
	if err != nil || !st.Mode().IsRegular() {
		return 0
	}
	return st.Size()
}

func (w workTree) Read(p string) ([]byte, bool) {
	b, err := readRegular(filepath.Join(w.root, filepath.FromSlash(p)), checkReadLimit)
	return b, err == nil
}

// errNotRegular is what readRegular returns for a path that is not a regular file.
var errNotRegular = errors.New("not a regular file")

// readRegular reads a file the working tree lists only when it is (or a symbolic link leads to) a regular file: a
// link to a named pipe or a device would block the read for ever, or read without end.
func readRegular(p string, limit int64) ([]byte, error) {
	st, err := platform.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return platform.ReadFile(p, limit)
}

// RepoCheckOptions are the repository checks' settings from the configuration.
func (e *Engine) RepoCheckOptions() checks.Options {
	c := e.Cfg.Checks
	return checks.Options{MaxKB: c.Files.MaxKB, Forbidden: c.Files.Forbidden, TextRules: c.Text.Rules, Ignore: c.Ignore,
		PinActions: c.Workflows.PinActions}
}

// BuiltinSecrets is the gate that scans the working tree for secrets, as 'secrets scan --project' does.
const BuiltinSecrets = "builtin:secrets"

// docsMinBytes is the least content a required document has.
const docsMinBytes = 50

// checkTree is what a check reads: a directory, the files in it to look at, and the branch and uncommitted files
// of the work it belongs to.
type checkTree struct {
	root   string
	paths  []string
	branch string
	dirty  []string
}

// workingTree is the files of the working tree at root that exist (a deletion is listed until it is staged).
func workingTree(root, branch string, dirty []string) (checkTree, error) {
	files, err := gitx.Repo{Dir: root}.LsWorkFiles()
	if err != nil {
		return checkTree{}, err
	}
	t := checkTree{root: root, branch: branch, dirty: dirty}
	for _, f := range files {
		if platform.Exists(filepath.Join(root, filepath.FromSlash(f))) {
			t.paths = append(t.paths, f)
		}
	}
	return t, nil
}

// collect runs one check gate over a tree and returns everything it finds, before the baseline and exceptions.
func (e *Engine) collect(gate string, t checkTree) ([]checks.Finding, error) {
	switch gate {
	case BuiltinSecrets:
		allow, err := e.secretsAllowlist()
		if err != nil {
			return nil, err
		}
		var out []checks.Finding
		for _, f := range t.paths {
			if f == brand.VaultDir || strings.HasPrefix(f, brand.VaultDir+"/") {
				continue
			}
			// Whatever its size, as 'secrets scan --project' does: a large text file is no reason to miss a key.
			p := filepath.Join(t.root, filepath.FromSlash(f))
			if binary(readHead(p, 8000)) {
				continue
			}
			b, rerr := readRegular(p, 0)
			if rerr != nil || binary(b) {
				continue
			}
			for _, x := range secrets.Scan(f, string(b)) {
				if !allow.Allows(x) {
					out = append(out, checks.Finding{Check: gate, Rule: x.Rule, File: x.Path, Line: x.Line, Message: "possible secret (" + x.Hash + ")"})
				}
			}
		}
		return out, nil
	case checks.DocsGate:
		return checks.Docs(e.docsInput(t)), nil
	}
	return checks.Run(gate, workTree{t.root, t.paths}, e.RepoCheckOptions()), nil
}

// docsInput is builtin:docs' view of the work: the current branch since it left its target (a feature's target,
// or the default branch), with the changes not yet committed. On the target itself no range is known.
func (e *Engine) docsInput(t checkTree) checks.DocsInput {
	d := e.Cfg.Docs
	in := checks.DocsInput{Required: d.Required, MinBytes: docsMinBytes, NotNeeded: d.NotNeeded, ChangelogFile: d.Changelog.File,
		ChangelogTypes: d.Changelog.Types, StaleDays: d.StaleDays, StaleKey: d.StaleKey, DocGlobs: d.Globs, Today: e.Now(),
		Src: workTree{t.root, t.paths}}
	for _, c := range d.Coupling {
		in.Coupling = append(in.Coupling, checks.Coupling{When: c.When, Need: c.Need})
	}
	changed, msgs, ok := e.workChanges(t.branch, t.dirty)
	if ok {
		in.DependsOnChange, in.Changed, in.Messages = true, changed, msgs
	}
	return in
}

// workChanges is the work of a branch since it left its target (a feature's target, or the default branch): the
// files it changed with the uncommitted ones, and its commit messages. ok is false on the target itself, or when the
// range cannot be read; then nothing is known about what changed.
func (e *Engine) workChanges(branch string, dirty []string) (changed, msgs []string, ok bool) {
	target := e.State.DefaultBranch
	if fid := e.featureOfBranch(branch); fid != "" {
		target = e.targetOf(e.State.Features[fid])
	}
	if target == "" || branch == "" || branch == target {
		return nil, nil, false
	}
	base, err := e.Work.MergeBase("refs/heads/"+target, "HEAD")
	if err != nil || base == "" {
		return nil, nil, false
	}
	changed, cerr := e.Work.ChangedFiles(base, "HEAD")
	log, merr := e.Work.RunBytes(nil, "log", "--format=%B%x00", base+"..HEAD")
	if cerr != nil || merr != nil {
		return nil, nil, false
	}
	for _, m := range strings.Split(string(log), "\x00") {
		if m = strings.TrimSpace(m); m != "" {
			msgs = append(msgs, m)
		}
	}
	return append(changed, dirty...), msgs, true
}

// pathsSkip reports why a gate with paths need not run: nothing the work changed matches them. A gate runs whenever
// what changed is unknown (on the target branch itself), so that skipping never hides a failure.
func (e *Engine) pathsSkip(g config.Gate, rec *VerifyRecord) (string, bool) {
	if len(g.Paths) == 0 {
		return "", false
	}
	changed, _, ok := e.workChanges(rec.Branch, rec.DirtyFiles)
	if !ok {
		return "", false
	}
	for _, f := range changed {
		if core.GlobAny(g.Paths, f) {
			return "", false
		}
	}
	return "skipped: none of the " + core.Count(len(changed), "changed file") + " matches " + strings.Join(g.Paths, ", "), true
}

// BaselinePath is the vault file of accepted findings.
const BaselinePath = "state/checks-baseline.json"

// CheckBaseline reads the accepted findings; none when there is no baseline yet.
func (e *Engine) CheckBaseline() (checks.Baseline, error) {
	var b checks.Baseline
	if _, err := e.V.ReadJSON(BaselinePath, &b); err != nil {
		return b, err
	}
	return b, nil
}

// CheckExceptions are checks.exceptions in the checks package's form.
func (e *Engine) CheckExceptions() []checks.Exception {
	var out []checks.Exception
	for _, x := range e.Cfg.Checks.Exceptions {
		out = append(out, checks.Exception{Check: x.Check, Rule: x.Rule, Paths: x.Paths, Until: x.Until, Reason: x.Reason})
	}
	return out
}

// sortFindings applies the exceptions and the baseline.
func (e *Engine) sortFindings(found []checks.Finding) (checks.Sorted, error) {
	b, err := e.CheckBaseline()
	if err != nil {
		return checks.Sorted{}, err
	}
	return checks.Apply(found, b, e.CheckExceptions(), e.Now()), nil
}

// findingsGate is a check run as a gate: it passes when the check finds nothing new, that is nothing outside the
// baseline and the active exceptions.
func (e *Engine) findingsGate(res *GateResult, gate, root string, rec *VerifyRecord) (*GateResult, []byte) {
	t, err := workingTree(root, rec.Branch, rec.DirtyFiles)
	if err == nil {
		var found []checks.Finding
		if found, err = e.collect(gate, t); err == nil {
			var s checks.Sorted
			if s, err = e.sortFindings(found); err == nil {
				return gateOutcome(res, s, len(t.paths))
			}
		}
	}
	res.Result, res.Summary = "error", err.Error()
	return res, nil
}

func gateOutcome(res *GateResult, s checks.Sorted, files int) (*GateResult, []byte) {
	var out strings.Builder
	for _, f := range s.New {
		out.WriteString(f.String() + "\n")
	}
	tail := ""
	if n := len(s.Known) + len(s.Excepted); n > 0 {
		tail = " (" + strconv.Itoa(len(s.Known)) + " in the baseline, " + strconv.Itoa(len(s.Excepted)) + " excepted)"
	}
	if len(s.New) == 0 {
		res.Result, res.Summary = verify.Pass, strconv.Itoa(files)+" files checked, nothing new"+tail
		out.WriteString(res.Summary + "\n")
		return res, []byte(out.String())
	}
	res.Result, res.ExitCode = verify.Fail, 1
	res.Summary = strconv.Itoa(len(s.New)) + " new findings in " + strconv.Itoa(files) + " files" + tail + "; the first is " + s.New[0].String()
	return res, []byte(out.String())
}
