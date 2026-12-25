package engine

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/platform"
)

// Pull-request mode: with git.merge.mode: pr a feature reaches its target through a pull request that a
// human merges on GitHub with the merge-commit method. 'pr create' opens it with a generated body; 'pr sync' records
// the human's merge as the approval (channel github-pr) when the merged head is the reviewed head.

// GHEnv names the GitHub CLI to run instead of gh on the PATH (used by the tests' fake gh).
const GHEnv = "AGENTREADY_GH"

// ghTimeout bounds one gh call.
const ghTimeout = 2 * time.Minute

// gh runs the GitHub CLI in the main working tree and returns its standard output.
func (e *Engine) gh(stdin string, args ...string) (string, error) {
	prog := strings.TrimSpace(e.getenv(GHEnv))
	if prog == "" {
		prog = "gh"
	}
	c := platform.Cmd{Args: append([]string{prog}, args...), Dir: e.Repo.Dir, Timeout: ghTimeout, Extra: []string{"GH_PROMPT_DISABLED=1", "NO_COLOR=1"}}
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	res, err := platform.Run(c)
	if errors.Is(err, platform.ErrNotFound) {
		return "", core.M("AR-E0816", "{program}", prog)
	}
	if err != nil {
		return "", core.M("AR-E0855", "{cmd}", ghCmd(args), "{reason}", firstLine(err.Error()))
	}
	if res.ExitCode != 0 {
		reason := lastLines(string(res.Stderr), 3)
		if strings.TrimSpace(string(res.Stderr)) == "" {
			reason = lastLines(string(res.Stdout), 3)
		}
		return string(res.Stdout), core.M("AR-E0855", "{cmd}", ghCmd(args), "{reason}", reason).With("stderr", string(res.Stderr))
	}
	return string(res.Stdout), nil
}

func ghCmd(args []string) string {
	if len(args) > 2 {
		args = args[:2]
	}
	return "gh " + strings.Join(args, " ")
}

// PRCreated is the result of pr create.
type PRCreated struct {
	Feature string   `json:"feature"`
	Number  int      `json:"number"`
	URL     string   `json:"url"`
	Branch  string   `json:"branch"`
	Target  string   `json:"target"`
	Head    string   `json:"head"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Updated bool     `json:"updated"` // an open pull request of the feature got the new head, title and body
	Already bool     `json:"already"` // the open pull request already shows this head
	Pushed  []string `json:"pushed"`
}

var prNumber = regexp.MustCompile(`/pull/(\d+)\b`)

// PRCreate pushes the feature branch and opens its pull request with a generated title and body. Every
// prerequisite of a merge but the approval must hold: the human's merge on GitHub is the approval.
func (e *Engine) PRCreate(id string) (*PRCreated, error) {
	if _, err := e.RequireSession("pr create"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(id)]
	if f == nil {
		return nil, notFound(id, "feature", "run 'agentready plan show <plan>'")
	}
	if e.Cfg.Git.Merge.Mode != "pr" {
		return nil, core.M("AR-E0853", "{feature}", f.ID)
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	target := e.targetOf(fs)
	if fs.Status == "integrated" {
		return nil, core.M("AR-E0974", "{feature}", f.ID, "{target}", target, "{commit}", gitx.ShortOid(fs.MergeCommit), "{approval}", orDash(fs.PRURL))
	}
	if err := e.integrityGuard("pr create "+f.ID, target); err != nil {
		return nil, err
	}
	remote := e.Cfg.Git.Remote
	if !e.Repo.HasRemote(remote) {
		return nil, core.M("AR-E0854", "{remote}", remote)
	}
	v, err := e.FeatureStatus(f.ID)
	if err != nil {
		return nil, err
	}
	var unmet []string
	for _, p := range v.Prerequisites {
		if !p.Pass && p.ID != "F4" { // the human's merge on GitHub is the approval
			unmet = append(unmet, p.ID+" "+p.Text+": "+strings.Join(p.Detail, "; "))
		}
	}
	if len(unmet) > 0 {
		return nil, core.M("AR-E0971", "{feature}", f.ID, "{n}", strconv.Itoa(len(unmet)), "{conditions}", strings.Join(unmet, "; ")).With("conditions", unmet)
	}
	head, _, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return nil, err
	}
	res := &PRCreated{Feature: f.ID, Branch: fs.Branch, Target: target, Head: head, Pushed: []string{}}
	res.Title, res.Body = e.prTitle(f), e.prBody(s, f, fs.Branch, target, head)
	if fs.PR != 0 && fs.PRHead == head && fs.PRState == "open" {
		res.Number, res.URL, res.Already = fs.PR, fs.PRURL, true
		return res, nil
	}
	if err := e.pushBranch(fs.Branch, f.ID, "pr create"); err != nil {
		return nil, err
	}
	res.Pushed = append(res.Pushed, fs.Branch)
	if fs.PR != 0 && fs.PRState == "open" {
		if _, err := e.gh(res.Body, "pr", "edit", strconv.Itoa(fs.PR), "--title", res.Title, "--body-file", "-"); err != nil {
			return nil, err
		}
		res.Number, res.URL, res.Updated = fs.PR, fs.PRURL, true
	} else {
		out, err := e.gh(res.Body, "pr", "create", "--base", target, "--head", fs.Branch, "--title", res.Title, "--body-file", "-")
		if err != nil {
			return nil, err
		}
		lines := strings.Fields(strings.TrimSpace(out))
		if len(lines) > 0 {
			res.URL = lines[len(lines)-1]
		}
		m := prNumber.FindStringSubmatch(res.URL)
		if m == nil {
			return nil, core.M("AR-E0855", "{cmd}", "gh pr create", "{reason}", "its output names no pull request: "+firstLine(out))
		}
		res.Number, _ = strconv.Atoi(m[1])
	}
	err = e.Mutate("pr create", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "pr.created", Subject: map[string]string{"feature": f.ID}, Data: map[string]any{
			"number": res.Number, "url": res.URL, "branch": fs.Branch, "target": target, "head": head, "updated": res.Updated}}); err != nil {
			return err
		}
		tx.Commit("pull request #" + strconv.Itoa(res.Number) + " for " + f.ID + " at " + gitx.ShortOid(head))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// prTitle is the pull-request title: the feature's kind and identifier, with its title only when
// privacy.public_titles is true.
func (e *Engine) prTitle(f *items.Feature) string {
	kind := f.Kind
	if kind == "" {
		kind = "feat"
	}
	if e.Cfg.Privacy.PublicTitles && f.Title != "" {
		return kind + "(" + f.ID + "): " + f.Title
	}
	return kind + ": " + f.ID
}

// prBody is the pull-request body: identifiers, the review and the evidence; titles and human-test text only when
// privacy.public_titles is true.
func (e *Engine) prBody(s *items.Set, f *items.Feature, branch, target, head string) string {
	public := e.Cfg.Privacy.PublicTitles
	var b strings.Builder
	line := func(k, v string) { b.WriteString("- **" + k + ":** " + v + "\n") }
	b.WriteString("## " + f.ID)
	if public && f.Title != "" {
		b.WriteString(" " + f.Title)
	}
	b.WriteString("\n\n")
	line("Branch", "`"+branch+"` → `"+target+"` at `"+gitx.ShortOid(head)+"`")
	if f.Plan != "" {
		line("Plan", f.Plan+orEmptyPrefix(" · ", f.Phase))
	}
	line("Requirements", orNone(strings.Join(f.Requirements, ", ")))
	line("Acceptance", orNone(strings.Join(f.Acceptance, ", ")))
	b.WriteString("\n### Tasks\n\n")
	tasks := e.featureTasks(s, f.ID)
	if len(tasks) == 0 {
		b.WriteString("none\n")
	}
	for _, t := range tasks {
		b.WriteString("- " + t)
		if it := s.Tasks[t]; public && it != nil && it.Title != "" {
			b.WriteString(" " + it.Title)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n### Review and evidence\n\n")
	if rv := e.passedReview(f.ID); rv != "" {
		line("Review", rv+" PASS at `"+gitx.ShortOid(head)+"`")
	} else {
		line("Review", "none")
	}
	if fs := e.State.Features[f.ID]; fs != nil && fs.VerifyRun != "" {
		result := "FAIL"
		if fs.VerifyOK {
			result = "PASS"
		}
		line("Feature verification", fs.VerifyRun+" "+result+" at `"+gitx.ShortOid(fs.VerifiedAt)+"`")
	}
	b.WriteString("\n### Human test\n\n")
	switch {
	case f.HumanTest == nil:
		b.WriteString("none recorded\n")
	case len(f.HumanTest.Steps) > 0 && public:
		for i, st := range f.HumanTest.Steps {
			b.WriteString(strconv.Itoa(i+1) + ". " + st.Do + " — expect: " + st.Expect + "\n")
		}
	case len(f.HumanTest.Steps) > 0:
		b.WriteString(countOf(len(f.HumanTest.Steps), "step") + " in the feature record (`agentready feature status " + f.ID + "`)\n")
	case public:
		b.WriteString("none: " + f.HumanTest.None + "\n")
	default:
		b.WriteString("none (the reason is in the feature record)\n")
	}
	b.WriteString("\n---\nMerge with **Create a merge commit**. Your merge is the approval: `agentready pr sync` records it when the " +
		"merged head is `" + gitx.ShortOid(head) + "`, the reviewed head.\n\nAgentReady-Feature: " + f.ID + "\n")
	return b.String()
}

func orEmptyPrefix(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

// PRSyncItem is the outcome of pr sync for one feature.
type PRSyncItem struct {
	Feature string `json:"feature"`
	Number  int    `json:"number"`
	URL     string `json:"url"`
	State   string `json:"state"` // open, closed, merged, recorded, violation
	Head    string `json:"head,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Target  string `json:"target,omitempty"`
	By      string `json:"by,omitempty"`
	Note    string `json:"note"`
	Synced  bool   `json:"synced"` // the local target was fast-forwarded to the merge
}

// PRSync reads every open pull request of the project from GitHub and records each one a human merged.
// A merged head other than the head the pull request was opened at, or a merge without a merge commit, is an
// integrity violation that stops work.
func (e *Engine) PRSync(only string) ([]PRSyncItem, error) {
	if _, err := e.RequireSession("pr sync"); err != nil {
		return nil, err
	}
	if x := e.integrityEscalation(); x != nil {
		return nil, core.M("AR-E0981", "{cmd}", "pr sync", "{escalation}", x.ID, "{cause}", x.Cause)
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	if only != "" {
		only = s.Resolve(only)
	}
	out := []PRSyncItem{}
	for _, fid := range sortedKeys(e.State.Features) {
		fs := e.State.Features[fid]
		if fs.PR == 0 || (only != "" && fid != only) || fs.Status == "integrated" {
			continue
		}
		it, err := e.prSyncOne(fid)
		if err != nil {
			return out, err
		}
		out = append(out, *it)
	}
	if only != "" && len(out) == 0 {
		return nil, core.M("AR-E0856", "{feature}", only)
	}
	return out, nil
}

type ghPR struct {
	State       string `json:"state"`
	HeadRefOid  string `json:"headRefOid"`
	BaseRefName string `json:"baseRefName"`
	URL         string `json:"url"`
	MergedAt    string `json:"mergedAt"`
	MergeCommit *struct {
		Oid string `json:"oid"`
	} `json:"mergeCommit"`
	MergedBy *struct {
		Login string `json:"login"`
	} `json:"mergedBy"`
}

func (e *Engine) prSyncOne(fid string) (*PRSyncItem, error) {
	fs := e.State.Features[fid]
	it := &PRSyncItem{Feature: fid, Number: fs.PR, URL: fs.PRURL, Target: e.targetOf(fs)}
	raw, err := e.gh("", "pr", "view", strconv.Itoa(fs.PR), "--json", "state,headRefOid,baseRefName,url,mergedAt,mergeCommit,mergedBy")
	if err != nil {
		return nil, err
	}
	var pr ghPR
	if err := json.Unmarshal([]byte(raw), &pr); err != nil {
		return nil, core.M("AR-E0855", "{cmd}", "gh pr view", "{reason}", "its output is not the expected JSON: "+firstLine(err.Error()))
	}
	it.Head = pr.HeadRefOid
	if pr.MergedBy != nil {
		it.By = pr.MergedBy.Login
	}
	switch strings.ToUpper(pr.State) {
	case "OPEN":
		it.State, it.Note = "open", "waiting for a human to merge it on GitHub"
		return it, nil
	case "CLOSED":
		it.State, it.Note = "closed", "closed without a merge; run 'agentready pr create "+fid+"' to open a new one"
		return it, e.Mutate("pr sync", func(tx *Tx) error {
			if err := tx.Emit(eventlog.Event{Type: "pr.closed", Subject: map[string]string{"feature": fid}, Data: map[string]any{"number": fs.PR}}); err != nil {
				return err
			}
			tx.Commit("pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " closed without a merge")
			return nil
		})
	case "MERGED":
	default:
		return nil, core.M("AR-E0855", "{cmd}", "gh pr view", "{reason}", "unknown state "+pr.State)
	}
	if pr.MergeCommit != nil {
		it.Commit = pr.MergeCommit.Oid
	}
	// The merged head must be the head the pull request was opened at (the reviewed head), and the merge must be a
	// merge commit whose second parent is that head.
	remote := e.Cfg.Git.Remote
	if pr.BaseRefName != "" {
		it.Target = pr.BaseRefName
	}
	cause := ""
	switch {
	case pr.HeadRefOid != fs.PRHead:
		cause = "pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " was merged at " + gitx.ShortOid(pr.HeadRefOid) + ", not at the reviewed head " + gitx.ShortOid(fs.PRHead)
	case it.Target != e.targetOf(fs):
		cause = "pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " was merged into " + it.Target + ", not into " + e.targetOf(fs)
	case it.Commit == "":
		cause = "pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " reports no merge commit"
	}
	if cause == "" {
		if err := e.Repo.Fetch(remote, it.Target); err != nil {
			return nil, core.M("AR-E0807", "{base}", it.Target, "{remote}", remote, "{reason}", firstLine(err.Error()))
		}
		parents, err := e.Repo.Genuine().Run("rev-list", "--parents", "-n", "1", it.Commit)
		p := strings.Fields(parents)
		// The merge commit must be on the remote's target, not merely in this repository: a commit made here with
		// plumbing is no merge on GitHub. The trusted remote itself says so, since the tracking ref is a local file.
		onRemote := false
		if err == nil {
			d := e.vouches(remote, it.Target, it.Commit, true)
			if d != nil && d.Err != nil {
				return nil, d.Err
			}
			onRemote = d == nil
		}
		switch {
		case err != nil || !onRemote:
			cause = "the merge commit " + gitx.ShortOid(it.Commit) + " of pull request #" + strconv.Itoa(fs.PR) + " is not on " + remote + "/" + it.Target
		case len(p) != 3 || p[2] != fs.PRHead:
			cause = "pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " was not merged with a merge commit of the reviewed head (squash or rebase)"
		}
	}
	if cause != "" {
		it.State, it.Note = "violation", cause
		var opened []string
		err := e.MutateDuringStop("pr sync", func(tx *Tx) error {
			var err error
			opened, _, err = e.recordViolations(tx, []violation{{Key: "PR:" + fid + ":" + strconv.Itoa(fs.PR), Check: "PR", Branch: it.Target, Feat: fid, Commit: it.Commit, Cause: cause}})
			if err != nil {
				return err
			}
			tx.Commit("pull request #" + strconv.Itoa(fs.PR) + " of " + fid + ": integrity violation")
			return nil
		})
		if err != nil {
			return nil, err
		}
		return it, core.M("AR-E0857", "{feature}", fid, "{cause}", cause, "{escalation}", strings.Join(opened, ", ")).With("item", it)
	}
	// Bring the local target to the merge: a fast-forward to the remote-tracking ref, never a merge or reset.
	place := e.Repo
	if tw := e.checkedOutIn("refs/heads/" + it.Target); tw != "" {
		place = gitx.Repo{Dir: tw}
	}
	if dirty, _ := e.dirtyIn(place); len(dirty) == 0 {
		moved, err := e.followRemote(place, remote, it.Target)
		if err != nil {
			var ge *gitx.Error
			if errors.As(err, &ge) {
				return nil, core.M("AR-E0808", "{base}", it.Target, "{remote}", remote)
			}
			return nil, err
		}
		it.Synced = moved
	}
	err = e.Mutate("pr sync", func(tx *Tx) error {
		if err := tx.Emit(eventlog.Event{Type: "pr.merged", Subject: map[string]string{"feature": fid}, Data: map[string]any{
			"number": fs.PR, "url": pr.URL, "head": pr.HeadRefOid, "commit": it.Commit, "target": it.Target, "channel": "github-pr",
			"by": it.By, "merged_at": pr.MergedAt}}); err != nil {
			return err
		}
		tx.Commit("pull request #" + strconv.Itoa(fs.PR) + " of " + fid + " merged into " + it.Target + ": " + gitx.ShortOid(it.Commit))
		return nil
	})
	if err != nil {
		return nil, err
	}
	it.State = "recorded"
	it.Note = "merged on GitHub"
	if it.By != "" {
		it.Note += " by " + it.By
	}
	it.Note += "; recorded as the approval (github-pr)"
	return it, e.WriteProgress()
}

// PRApprovalPrefix starts the approval reference of a task whose feature a human merged as a pull request.
const PRApprovalPrefix = "github-pr#"
