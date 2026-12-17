package engine

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/request"
)

// The remote protection helper: it prints the branch-protection settings that match the project's
// merge mode and, after a human approves a remote-protect request, applies them on GitHub through gh.

// Protection is the body of GitHub's "update branch protection" call.
type Protection struct {
	RequiredStatusChecks       *StatusChecks `json:"required_status_checks"`
	EnforceAdmins              bool          `json:"enforce_admins"`
	RequiredPullRequestReviews *ReviewsRule  `json:"required_pull_request_reviews"`
	Restrictions               *struct{}     `json:"restrictions"`
	RequiredLinearHistory      bool          `json:"required_linear_history"`
	AllowForcePushes           bool          `json:"allow_force_pushes"`
	AllowDeletions             bool          `json:"allow_deletions"`
	RequiredConversationRes    bool          `json:"required_conversation_resolution"`
}

// StatusChecks names the checks that must pass before a merge.
type StatusChecks struct {
	Strict   bool     `json:"strict"`
	Contexts []string `json:"contexts"`
}

// ReviewsRule requires a pull request.
type ReviewsRule struct {
	RequiredApprovingReviewCount int  `json:"required_approving_review_count"`
	DismissStaleReviews          bool `json:"dismiss_stale_reviews"`
}

// ProtectionView is what remote protect shows or did.
type ProtectionView struct {
	Repo     string        `json:"repo"` // owner/name on github.com
	Remote   string        `json:"remote"`
	Branch   string        `json:"branch"`
	Mode     string        `json:"mode"` // git.merge.mode
	Settings *Protection   `json:"settings,omitempty"`
	Ruleset  *Ruleset      `json:"ruleset,omitempty"` // with --rulesets, in place of Settings
	Command  string        `json:"command"`
	Explain  []string      `json:"explain"`
	Limits   []string      `json:"limits"`
	Request  *ApprovalView `json:"request,omitempty"`

	rulesetID int64 // the existing ruleset to update; 0 creates one
}

var githubRemote = regexp.MustCompile(`^(?:https://(?:[^/@]+@)?github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// githubRepo reads owner/name from the remote's URL.
func (e *Engine) githubRepo() (string, error) {
	remote := e.Cfg.Git.Remote
	if !e.Repo.HasRemote(remote) {
		return "", core.M("AR-E0854", "{remote}", remote)
	}
	url, err := e.Repo.Run("remote", "get-url", remote)
	if err != nil {
		return "", err
	}
	url = strings.TrimSpace(url)
	m := githubRemote.FindStringSubmatch(url)
	if m == nil {
		return "", core.M("AR-E0858", "{remote}", remote, "{url}", redactURL(url))
	}
	return m[1] + "/" + m[2], nil
}

// redactURL drops credentials from a remote URL before it is shown.
func redactURL(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		if j := strings.Index(u[i+3:], "@"); j >= 0 && !strings.Contains(u[i+3:i+3+j], "/") {
			return u[:i+3] + "…@" + u[i+3+j+1:]
		}
	}
	return u
}

// protectionFor builds the settings for the merge mode: never a force push or a deletion; in pull-request mode a
// pull request is required, also for administrators, and history stays merge commits (no linear-history rule).
func (e *Engine) protectionFor(mode string) (*Protection, []string) {
	p := &Protection{EnforceAdmins: true}
	explain := []string{
		"allow_force_pushes: false and allow_deletions: false: the branch is never rewritten or removed on GitHub either",
		"required_linear_history: false: AgentReady merges with --no-ff, so the history keeps its merge commits",
	}
	if mode == "pr" {
		p.RequiredPullRequestReviews = &ReviewsRule{RequiredApprovingReviewCount: 0, DismissStaleReviews: true}
		explain = append(explain, "required_pull_request_reviews: every change arrives through a pull request, which a human merges; that merge is the approval ('agentready pr sync')",
			"enforce_admins: true: administrators follow the same rule")
	} else {
		explain = append(explain, "no pull-request rule: in local mode 'agentready merge' pushes the approved merge commit itself",
			"enforce_admins: true: the rules above hold for administrators too")
	}
	return p, explain
}

// protectionLimits are the hosting service's limits the human should know before applying.
func protectionLimits() []string {
	return []string{
		"GitHub enforces branch protection on a private repository only with a paid plan (GitHub Pro, Team or Enterprise); on GitHub Free it works on public repositories",
		"only this branch is protected on GitHub; integration branches stay protected by the local hooks",
		"required status checks are left out: add them by name in the repository settings once CI has reported them",
	}
}

// RemoteProtect shows the protection settings for a branch (the default branch unless named) and, with apply, files a
// remote-protect request; 'request run' applies it after the human approved.
func (e *Engine) RemoteProtect(branch string, apply, rulesets bool, reason string) (*ProtectionView, error) {
	repo, err := e.githubRepo()
	if err != nil {
		return nil, err
	}
	if branch == "" {
		branch = e.defaultBase()
	}
	if !e.protected(branch) {
		return nil, core.M("AR-E0829", "{branch}", branch, "{why}", "the helper protects on GitHub only what AgentReady protects locally (git.protected_branches)",
			"{do}", "pass --branch with a protected branch, or leave it out for the default branch")
	}
	mode := e.Cfg.Git.Merge.Mode
	if mode == "" {
		mode = "local"
	}
	v := &ProtectionView{Repo: repo, Remote: e.Cfg.Git.Remote, Branch: branch, Mode: mode, Limits: protectionLimits()}
	if rulesets {
		v.Ruleset, v.Explain = rulesetFor(mode, branch)
		v.Limits = rulesetLimits()
		v.Command = "gh " + request.Shell(rulesetArgv(repo, 0)) + " < ruleset.json"
	} else {
		v.Settings, v.Explain = e.protectionFor(mode)
		v.Command = "gh " + request.Shell(protectArgv(repo, branch)) + " < settings.json"
	}
	if !apply {
		return v, nil
	}
	if rulesets {
		// A ruleset of the same name is updated in place, so applying again repairs drift instead of adding a second one.
		id, err := e.rulesetID(repo, v.Ruleset.Name)
		if err != nil {
			return nil, err
		}
		v.rulesetID = id
	}
	if strings.TrimSpace(reason) == "" {
		reason = "protect " + branch + " on GitHub to match the local rules"
	}
	view, err := e.FileRequest(RequestOptions{Kind: request.RemoteProtect, Reason: reason, protect: v})
	if err != nil {
		return nil, err
	}
	v.Request = view
	return v, nil
}

func protectArgv(repo, branch string) []string {
	return []string{"api", "--method", "PUT", "repos/" + repo + "/branches/" + branch + "/protection", "--input", "-"}
}

// protectRequest fills a remote-protect request.
func (e *Engine) protectRequest(q *approval.Request, v *ProtectionView) (string, error) {
	if v == nil {
		return "", core.M("AR-E0828", "{kind}", q.Kind, "{why}", request.Internal[q.Kind])
	}
	var settings any = v.Settings
	argv, what := protectArgv(v.Repo, v.Branch), "set branch protection on "
	if v.Ruleset != nil {
		settings, argv, what = v.Ruleset, rulesetArgv(v.Repo, v.rulesetID), "create the ruleset "+v.Ruleset.Name+" on "
		if v.rulesetID != 0 {
			what = "update the ruleset " + v.Ruleset.Name + " on "
		}
	}
	body, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	q.Argv, q.Payload, q.Ref = argv, string(body), "refs/heads/"+v.Branch
	q.Exact = "gh " + request.Shell(q.Argv) + " <<< '" + string(body) + "'"
	q.Effect = what + v.Repo + " " + v.Branch + " (" + v.Mode + " mode): " + strings.Join(v.Explain, "; ")
	q.Risk = request.Risk(q.Kind, false)
	return v.Repo + ":" + v.Branch, nil
}

// runRemoteProtect applies an approved remote-protect request through gh.
func (e *Engine) runRemoteProtect(tx *Tx, r *approval.Record) error {
	q := r.Request
	if _, err := e.gh(q.Payload, q.Argv...); err != nil {
		var ce *core.Error
		stderr := ""
		if errors.As(err, &ce) {
			stderr, _ = ce.Details["stderr"].(string)
		}
		low := strings.ToLower(stderr + " " + err.Error())
		repo := repoOfPath(q.Argv[3])
		switch {
		case strings.Contains(low, "upgrade to github pro") || strings.Contains(low, "make this repository public"):
			return core.M("AR-E0859", "{repo}", repo, "{reason}", "branch protection needs a paid plan for a private repository",
				"{limit}", protectionLimits()[0], "{do}", "make the repository public or upgrade the plan, then run 'agentready request run "+r.ID+"' again; until then the local hooks protect the branch")
		case strings.Contains(low, "http 403") || strings.Contains(low, "http 404"):
			return core.M("AR-E0859", "{repo}", repo, "{reason}", lastLines(stderr, 2),
				"{limit}", "changing branch protection needs administrator rights on the repository", "{do}", "ask an administrator to run 'agentready request run "+r.ID+"', or to set the settings shown by 'agentready remote protect' by hand")
		}
		return err
	}
	what := "applied branch protection to "
	if strings.Contains(q.Argv[3], "/rulesets") {
		what = "applied the ruleset to "
	}
	return e.markRan(tx, r, what+strings.TrimPrefix(q.Ref, "refs/heads/")+" on GitHub", true)
}
