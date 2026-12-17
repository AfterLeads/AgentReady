package engine

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

// Ruleset is the body of GitHub's "create a repository ruleset" call, for one protected branch.
type Ruleset struct {
	Name         string            `json:"name"`
	Target       string            `json:"target"`      // branch
	Enforcement  string            `json:"enforcement"` // active
	BypassActors []any             `json:"bypass_actors"`
	Conditions   RulesetConditions `json:"conditions"`
	Rules        []RulesetRule     `json:"rules"`
}

// RulesetConditions names the branches a ruleset covers.
type RulesetConditions struct {
	RefName RefNames `json:"ref_name"`
}

// RefNames lists the refs a ruleset includes and excludes.
type RefNames struct {
	Include []string `json:"include"`
	Exclude []string `json:"exclude"`
}

// RulesetRule is one rule of a ruleset.
type RulesetRule struct {
	Type       string         `json:"type"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// rulesetName names the ruleset AgentReady keeps for a branch.
func rulesetName(branch string) string { return "agentready " + branch }

// rulesetFor builds the ruleset for the merge mode: never a force push or a deletion, nobody bypasses it, and in
// pull-request mode a pull request merged with a merge commit.
func rulesetFor(mode, branch string) (*Ruleset, []string) {
	r := &Ruleset{Name: rulesetName(branch), Target: "branch", Enforcement: "active", BypassActors: []any{},
		Conditions: RulesetConditions{RefName: RefNames{Include: []string{"refs/heads/" + branch}, Exclude: []string{}}},
		Rules:      []RulesetRule{{Type: "deletion"}, {Type: "non_fast_forward"}}}
	explain := []string{
		"deletion and non_fast_forward: the branch is never removed or rewritten on GitHub either",
		"no required_linear_history rule: AgentReady merges with --no-ff, so the history keeps its merge commits",
		"bypass_actors is empty: administrators follow the same rules",
	}
	if mode == "pr" {
		r.Rules = append(r.Rules, RulesetRule{Type: "pull_request", Parameters: map[string]any{
			"required_approving_review_count": 0, "dismiss_stale_reviews_on_push": true, "require_code_owner_review": false,
			"require_last_push_approval": false, "required_review_thread_resolution": false, "allowed_merge_methods": []string{"merge"}}})
		explain = append(explain, "pull_request with allowed_merge_methods [merge]: every change arrives through a pull request that a human merges with a merge commit; that merge is the approval ('agentready pr sync')")
	} else {
		explain = append(explain, "no pull_request rule: in local mode 'agentready merge' pushes the approved merge commit itself")
	}
	return r, explain
}

func rulesetLimits() []string {
	return []string{
		"GitHub enforces rulesets on a private repository only with a paid plan (GitHub Pro, Team or Enterprise); on GitHub Free they work on public repositories",
		"applying again updates the ruleset named " + rulesetName("<branch>") + " in place; other rulesets and classic branch protection are left alone, and 'agentready remote check' reads them all",
		"required status checks are left out: add them by name once CI has reported them",
	}
}

func rulesetArgv(repo string, id int64) []string {
	if id != 0 {
		return []string{"api", "--method", "PUT", "repos/" + repo + "/rulesets/" + strconv.FormatInt(id, 10), "--input", "-"}
	}
	return []string{"api", "--method", "POST", "repos/" + repo + "/rulesets", "--input", "-"}
}

// repoOfPath reads owner/name from an API path such as repos/acme/app/rulesets.
func repoOfPath(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "repos/"), "/")
	if len(parts) < 2 {
		return p
	}
	return parts[0] + "/" + parts[1]
}

// rulesetID finds the repository's ruleset of that name; 0 when there is none.
func (e *Engine) rulesetID(repo, name string) (int64, error) {
	out, err := e.gh("", "api", "repos/"+repo+"/rulesets?includes_parents=false&per_page=100")
	if err != nil {
		return 0, err
	}
	var list []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return 0, core.M("AR-E0855", "{cmd}", "gh api repos/"+repo+"/rulesets", "{reason}", "the answer is not a list of rulesets")
	}
	for _, r := range list {
		if r.Name == name {
			return r.ID, nil
		}
	}
	return 0, nil
}

// RemoteFinding is one setting remote check compared.
type RemoteFinding struct {
	Setting string `json:"setting"`
	Want    string `json:"want"`
	Have    string `json:"have"`
	OK      bool   `json:"ok"`
}

// RemoteCheck is what remote check found on GitHub for a protected branch.
type RemoteCheck struct {
	Repo     string          `json:"repo"`
	Branch   string          `json:"branch"`
	Mode     string          `json:"mode"`
	Rulesets []string        `json:"rulesets"` // names of the rulesets that apply to the branch
	Classic  bool            `json:"classic"`  // classic branch protection is set
	Findings []RemoteFinding `json:"findings"`
	Drift    int             `json:"drift"`
}

// RemoteCheckBranch reads, through gh, the rules GitHub applies to a protected branch (every ruleset and the classic
// branch protection) and compares them with what the merge mode needs. It changes nothing.
func (e *Engine) RemoteCheckBranch(branch string) (*RemoteCheck, error) {
	repo, err := e.githubRepo()
	if err != nil {
		return nil, err
	}
	if branch == "" {
		branch = e.defaultBase()
	}
	if !e.protected(branch) {
		return nil, core.M("AR-E0829", "{branch}", branch, "{why}", "remote check compares only what AgentReady protects locally (git.protected_branches)",
			"{do}", "pass --branch with a protected branch, or leave it out for the default branch")
	}
	mode := e.Cfg.Git.Merge.Mode
	if mode == "" {
		mode = "local"
	}
	rc := &RemoteCheck{Repo: repo, Branch: branch, Mode: mode, Rulesets: []string{}}
	rules, names, err := e.branchRules(repo, branch)
	if err != nil {
		return nil, err
	}
	rc.Rulesets = names
	classic, err := e.classicProtection(repo, branch)
	if err != nil {
		return nil, err
	}
	rc.Classic = classic != nil
	has := func(t string) *RulesetRule {
		for i := range rules {
			if rules[i].Type == t {
				return &rules[i]
			}
		}
		return nil
	}
	enabled := func(key string) (bool, bool) {
		if classic == nil {
			return false, false
		}
		m, ok := classic[key].(map[string]any)
		if !ok {
			return false, false
		}
		b, ok := m["enabled"].(bool)
		return b, ok
	}
	where := func(rule bool, classicSet bool) string {
		switch {
		case rule && classicSet:
			return "a ruleset and branch protection"
		case rule:
			return "a ruleset"
		case classicSet:
			return "branch protection"
		}
		return "nothing"
	}
	add := func(setting, want, have string, ok bool) {
		rc.Findings = append(rc.Findings, RemoteFinding{Setting: setting, Want: want, Have: have, OK: ok})
		if !ok {
			rc.Drift++
		}
	}
	force, forceSet := enabled("allow_force_pushes")
	noForce := has("non_fast_forward") != nil || (forceSet && !force)
	add("no force push", "refused", "refused by "+where(has("non_fast_forward") != nil, forceSet && !force), noForce)
	if !noForce {
		rc.Findings[len(rc.Findings)-1].Have = "allowed"
	}
	del, delSet := enabled("allow_deletions")
	noDelete := has("deletion") != nil || (delSet && !del)
	add("no deletion", "refused", "refused by "+where(has("deletion") != nil, delSet && !del), noDelete)
	if !noDelete {
		rc.Findings[len(rc.Findings)-1].Have = "allowed"
	}
	linear, _ := enabled("required_linear_history")
	if has("required_linear_history") != nil || linear {
		add("merge commits", "allowed", "refused: linear history is required, so the --no-ff merges are rejected", false)
	} else {
		add("merge commits", "allowed", "allowed", true)
	}
	pr := has("pull_request")
	classicPR := classic != nil && classic["required_pull_request_reviews"] != nil
	required := pr != nil || classicPR
	if mode == "pr" {
		add("pull request", "required", map[bool]string{true: "required by " + where(pr != nil, classicPR), false: "not required"}[required], required)
		if pr != nil {
			methods, _ := pr.Parameters["allowed_merge_methods"].([]any)
			ok := len(methods) == 0
			for _, m := range methods {
				ok = ok || m == "merge"
			}
			add("merge method", "merge commit", map[bool]string{true: "allowed", false: "not allowed by the ruleset"}[ok], ok)
		}
	} else {
		add("pull request", "not required (local mode pushes the merge)", map[bool]string{true: "required, so 'agentready merge' cannot push", false: "not required"}[required], !required)
	}
	return rc, nil
}

// branchRules reads the rules that rulesets apply to the branch.
func (e *Engine) branchRules(repo, branch string) ([]RulesetRule, []string, error) {
	out, err := e.gh("", "api", "repos/"+repo+"/rules/branches/"+branch+"?per_page=100")
	if err != nil {
		if ghNotFound(err) {
			return nil, []string{}, nil
		}
		return nil, nil, err
	}
	var list []struct {
		RulesetRule
		RulesetID int64 `json:"ruleset_id"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, nil, core.M("AR-E0855", "{cmd}", "gh api repos/"+repo+"/rules/branches/"+branch, "{reason}", "the answer is not a list of rules")
	}
	rules, ids := []RulesetRule{}, map[int64]bool{}
	for _, r := range list {
		rules = append(rules, r.RulesetRule)
		ids[r.RulesetID] = true
	}
	names := []string{}
	if len(ids) > 0 {
		if all, err := e.gh("", "api", "repos/"+repo+"/rulesets?per_page=100"); err == nil {
			var rs []struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(all), &rs) == nil {
				for _, r := range rs {
					if ids[r.ID] {
						names = append(names, r.Name)
					}
				}
			}
		}
	}
	return rules, names, nil
}

// classicProtection reads the classic branch protection; nil when the branch has none or the plan does not offer it.
func (e *Engine) classicProtection(repo, branch string) (map[string]any, error) {
	out, err := e.gh("", "api", "repos/"+repo+"/branches/"+branch+"/protection")
	if err != nil {
		var ce *core.Error
		stderr := ""
		if errors.As(err, &ce) {
			stderr, _ = ce.Details["stderr"].(string)
		}
		low := strings.ToLower(stderr + " " + err.Error())
		if ghNotFound(err) || strings.Contains(low, "upgrade to github pro") || strings.Contains(low, "make this repository public") {
			return nil, nil
		}
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		return nil, core.M("AR-E0855", "{cmd}", "gh api repos/"+repo+"/branches/"+branch+"/protection", "{reason}", "the answer is not branch protection")
	}
	return m, nil
}

// ghNotFound says whether a gh call failed with HTTP 404 (for protection: the branch is not protected).
func ghNotFound(err error) bool {
	var ce *core.Error
	stderr := ""
	if errors.As(err, &ce) {
		stderr, _ = ce.Details["stderr"].(string)
	}
	low := strings.ToLower(stderr + " " + err.Error())
	return strings.Contains(low, "http 404") || strings.Contains(low, "not protected")
}
