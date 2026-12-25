package engine

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
)

// IntegrationPrefix starts the name of every phase integration branch.
const IntegrationPrefix = "integration/"

// IntegrationBranch names the integration branch of a plan's phase: integration/<plan>-phase-<nn>.
func IntegrationBranch(plan string, n int) string {
	return IntegrationPrefix + strings.ToLower(plan) + "-phase-" + fmt.Sprintf("%02d", n)
}

// IsIntegration reports whether a branch is a phase integration branch.
func IsIntegration(branch string) bool { return strings.HasPrefix(branch, IntegrationPrefix) }

// integrationMode reports integration-branch mode: approval.granularity phase (the phase-gated profile). Features
// then branch from and merge into their phase's integration branch; one approval at the phase gate covers it.
func (e *Engine) integrationMode() bool { return e.Policy().Granularity == "phase" }

// phaseIntegrates reports whether a phase works on its integration branch: in integration-branch mode, and also after
// the mode was left (Lazy mode switched off, another profile) once a feature of the phase targets that branch. Its merged
// features are only there, so the phase finishes as it began.
func (e *Engine) phaseIntegrates(s *items.Set, phase, branch string) bool {
	if e.integrationMode() {
		return true
	}
	for id, f := range s.Features {
		if fs := e.State.Features[id]; f.Phase == phase && fs != nil && fs.Branch != "" && e.targetOf(fs) == branch {
			return true
		}
	}
	return false
}

// featureIntegration returns the integration branch a feature works against in integration-branch mode.
func (e *Engine) featureIntegration(s *items.Set, f *items.Feature) (string, error) {
	if f.Phase == "" {
		return "", core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}",
			"R1 approval.granularity is phase, and "+f.ID+" belongs to no phase: give it a phase, so that it has an integration branch")
	}
	_, p, n, err := findPhase(s, f.Phase)
	if err != nil {
		return "", err
	}
	return IntegrationBranch(p.ID, n), nil
}

// mergeIntegration merges a phase's integration branch into the protected branch with --no-ff, behind a one-time
// token, at the phase gate. The protected branch must still be an ancestor of the integration head, so the merged
// tree is exactly the tree that passed the phase profile. It returns the merge commit; when the protected branch
// already contains the head (an earlier close stopped after the merge) it returns that branch's tip.
func (e *Engine) mergeIntegration(d *PhaseDoD) (string, error) {
	into, branch, head := d.Into, d.Target, d.Head
	tw := e.checkedOutIn("refs/heads/" + into)
	place, switched, orig := e.Work, false, ""
	if tw != "" {
		place = gitx.Repo{Dir: tw}
	}
	if dirty, err := e.dirtyIn(place); err != nil {
		return "", err
	} else if len(dirty) > 0 {
		return "", core.M("AR-E0804", "{cmd}", "phase close", "{files}", strings.Join(dirty, ", ")).With("files", dirty)
	}
	if tw == "" {
		orig, _ = e.Work.Branch()
		if _, err := e.Work.Run("switch", "--quiet", into); err != nil {
			return "", gitx.Wrap(err)
		}
		switched = true
	}
	back := func() {
		if switched {
			_, _ = e.Work.Run("switch", "--quiet", orig)
		}
	}
	defer back()
	if _, err := e.syncBranch(place, into); err != nil {
		return "", err
	}
	tip, ok, err := e.Repo.RevParse("refs/heads/" + into)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", notFound(into, "protected branch", "create the default branch first")
	}
	if in, _ := e.Repo.IsAncestor(head, tip); in {
		return tip, nil
	}
	if in, _ := e.Repo.IsAncestor(tip, head); !in {
		return "", core.M("AR-E0818", "{into}", into, "{branch}", branch, "{tip}", gitx.ShortOid(tip))
	}
	msg := "Merge " + branch + " into " + into + "\n\nAgentReady: phase " + d.Phase + " (" + d.Title + ") of " + d.Plan +
		"\n\nAgentReady-Phase: " + d.Phase + "\nAgentReady-Run: " + d.Run + "\n"
	if d.Approval != "" {
		msg += "AgentReady-Approval: " + d.Approval + "\n"
	}
	tok, err := e.newToken("phase "+d.Phase, "refs/heads/"+into, tip, "")
	if err != nil {
		return "", err
	}
	committer := place
	committer.Extra = append(append([]string{}, place.Extra...), "AGENTREADY_TOKEN="+tok.ID)
	_, merr := place.Run("merge", "--no-ff", "--no-commit", "--quiet", "--no-edit", "refs/heads/"+branch)
	if merr == nil {
		_, merr = committer.RunBytes([]byte(msg), "commit", "--quiet", "--no-edit", "-F", "-")
	}
	_ = e.consumeToken(tok)
	if merr != nil {
		_, _ = place.Run("merge", "--abort")
		return "", gitx.Wrap(merr)
	}
	commit, _, err := e.Repo.RevParse("refs/heads/" + into)
	return commit, err
}

// ---- release tag ----

// ReleaseTagged is the result of release tag.
type ReleaseTagged struct {
	Tag     string `json:"tag"`
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	Already bool   `json:"already"`
	Pushed  bool   `json:"pushed"`
	Run     string `json:"run,omitempty"` // the passing run of the release profile, when gate_profiles.release lists gates
}

// ReleaseTag creates an annotated release tag at the tip of a protected branch. The name must
// match git.tags.release; any other branch is refused. Tagging the same commit again changes nothing.
func (e *Engine) ReleaseTag(name, branch, message string) (*ReleaseTagged, error) {
	if _, err := e.RequireSession("release tag"); err != nil {
		return nil, err
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "refs/tags/")
	pattern := e.Cfg.Git.Tags.Release
	re, err := regexp.Compile(pattern)
	if err != nil || !re.MatchString(name) || !e.Repo.CheckRefName("x/"+name) {
		return nil, core.M("AR-E0819", "{tag}", name, "{pattern}", pattern)
	}
	if branch == "" {
		branch = e.defaultBase()
	}
	if !e.protected(branch) {
		return nil, core.M("AR-E0829", "{branch}", branch, "{why}", "a release tag "+name+" marks a commit of a protected branch, which only reviewed and approved work reaches",
			"{do}", "pass --branch with a protected branch, or leave it out to tag the default branch")
	}
	if err := e.integrityGuard("release tag "+name, branch); err != nil {
		return nil, err
	}
	commit, ok, err := e.Repo.RevParse("refs/heads/" + branch)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(branch, "protected branch", "create the default branch first")
	}
	res := &ReleaseTagged{Tag: name, Branch: branch, Commit: commit}
	if at, exists, err := e.Repo.RevParse("refs/tags/" + name + "^{commit}"); err != nil {
		return nil, err
	} else if exists {
		if at != commit {
			return nil, core.M("AR-E0852", "{tag}", name, "{commit}", gitx.ShortOid(at), "{branch}", branch, "{head}", gitx.ShortOid(commit))
		}
		res.Already = true
		return res, nil
	}
	if res.Run, err = e.releaseGate(branch, commit); err != nil {
		return nil, err
	}
	if strings.TrimSpace(message) == "" {
		message = "Release " + name
	}
	err = e.Mutate("release tag", func(t *Tx) error {
		if _, err := e.Repo.Run("tag", "-a", "-m", message+"\n\nAgentReady-Release: "+name+" on "+branch, "--", name, commit); err != nil {
			return gitx.Wrap(err)
		}
		data := map[string]any{"tag": name, "branch": branch, "commit": commit}
		if res.Run != "" {
			data["run"] = res.Run
		}
		if err := t.Emit(eventlog.Event{Type: "release.tagged", Subject: map[string]string{}, Data: data}); err != nil {
			return err
		}
		t.Commit("release " + name + " tagged on " + branch + " at " + gitx.ShortOid(commit))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if e.Cfg.Git.Push == "auto" && e.Repo.HasRemote(e.Cfg.Git.Remote) {
		if _, err := e.Repo.Run("push", "--quiet", e.Cfg.Git.Remote, "refs/tags/"+name); err == nil {
			res.Pushed = true
		}
	}
	return res, nil
}

// releaseGate finds the passing run of the release profile at the commit, on a clean tree, when gate_profiles.release
// lists gates; with none it asks for nothing.
func (e *Engine) releaseGate(branch, commit string) (string, error) {
	if gates, _ := e.Cfg.ProfileGates("release"); len(gates) == 0 {
		return "", nil
	}
	newest := "no run of the release profile yet"
	runs := e.verifyRuns(func(r *VerifyRecord) bool { return r.Profile == "release" })
	for _, r := range runs {
		if r.Head == commit && !r.Dirty && r.Result == "pass" {
			return r.ID, nil
		}
	}
	if len(runs) > 0 {
		r := runs[0]
		newest = "the newest run is " + r.ID + " " + strings.ToUpper(r.Result) + " at " + gitx.ShortOid(r.Head)
		if r.Dirty {
			newest += " on a changed working tree"
		}
	}
	return "", core.M("AR-E0997", "{branch}", branch, "{commit}", gitx.ShortOid(commit), "{newest}", newest)
}
