package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// fakeGH writes a gh stand-in that logs its arguments to calls, keeps what it reads on stdin, answers 'pr create'
// with a pull-request URL, 'pr view' with view.json, and 'api' with an error read from api-fail when that exists.
func fakeGH(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
d="$(dirname "$0")"
printf '%s\n' "$*" >> "$d/calls"
case "$1 $2" in
"pr create") cat > "$d/body"; echo "Creating pull request for branch"; echo "https://github.com/acme/app/pull/7" ;;
"pr edit") cat > "$d/body" ;;
"pr view") cat "$d/view.json" ;;
api*) cat > "$d/payload"; if [ -f "$d/api-fail" ]; then cat "$d/api-fail" >&2; exit 1; fi; echo '{}' ;;
*) echo "unexpected gh $*" >&2; exit 2 ;;
esac
`
	path := filepath.Join(dir, "gh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func readOr(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// prProject is a review project in pull-request mode with a bare remote and a fake gh.
type prProject struct {
	*reviewProject
	remote, gh, ghDir string
}

func newPRProject(t *testing.T) *prProject {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "remote.git")
	p := newReviewProject(t, "", func(dir string) {
		testkit.Git(t, filepath.Dir(remote), "init", "-q", "--bare", "-b", "main", remote)
		testkit.Git(t, dir, "remote", "add", "origin", remote)
		testkit.Git(t, dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", "origin", "main")
		trustRemote(t, dir, "origin", nil)
		setConfigLine(t, dir, `^(\s+)mode: local$`, "${1}mode: pr")
		testkit.AcceptPolicy(t, dir, nil)
	})
	gh, ghDir := fakeGH(t)
	for _, r := range []*testkit.Runner{p.r, p.impl, p.rev} {
		if r.Env == nil {
			r.Env = map[string]string{}
		}
		r.Env["AGENTREADY_GH"] = gh
	}
	return &prProject{reviewProject: p, remote: remote, gh: gh, ghDir: ghDir}
}

// humanMerge merges the feature branch into main on the remote with a merge commit, as GitHub's "Create a merge
// commit" does, and returns the merge commit.
func (p *prProject) humanMerge(t *testing.T, head string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(clone), "clone", "-q", p.remote, clone)
	testkit.Git(t, clone, "-c", "user.name=Octo Cat", "-c", "user.email=octo@example.invalid", "merge", "-q", "--no-ff", "-m", "Merge pull request #7", head)
	testkit.Git(t, clone, "push", "-q", "origin", "main")
	return strings.TrimSpace(testkit.Git(t, clone, "rev-parse", "HEAD"))
}

func (p *prProject) view(t *testing.T, state, head, commit string) {
	t.Helper()
	mc := "null"
	if commit != "" {
		mc = `{"oid":"` + commit + `"}`
	}
	testkit.WriteFile(t, p.ghDir, "view.json", `{"state":"`+state+`","headRefOid":"`+head+`","baseRefName":"main","url":"https://github.com/acme/app/pull/7",`+
		`"mergedAt":"2026-12-11T10:00:00Z","mergeCommit":`+mc+`,"mergedBy":{"login":"octocat"}}`)
}

func TestAR_AC_09121_AR_AC_01132_PRCreateOpensThePullRequestWithAnIdentifierOnlyBody(t *testing.T) {
	p := newPRProject(t)
	// Local merges are refused in pull-request mode; pr create needs the review first.
	if res := p.impl.Run("merge", p.feat, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0975" {
		t.Fatalf("merge in pr mode: %d %s", res.Code, errCode(t, res))
	}
	if res := p.impl.Run("pr", "create", p.feat, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0971" {
		t.Fatalf("pr create without a review: %d %s", res.Code, errCode(t, res))
	}
	if readOr(t, filepath.Join(p.ghDir, "calls")) != "" {
		t.Fatal("gh ran before the prerequisites held")
	}
	rev := p.passReview(t)
	head := p.git(t, "rev-parse", p.branch)
	out := data(t, p.impl.Must(t, "pr", "create", p.feat, "--json"))
	if out["number"] != float64(7) || out["url"] != "https://github.com/acme/app/pull/7" || out["head"] != head || out["target"] != "main" {
		t.Fatalf("pr create: %v", out)
	}
	title := "feat: " + p.feat
	if out["title"] != title {
		t.Fatalf("title %v, want %s", out["title"], title)
	}
	calls := readOr(t, filepath.Join(p.ghDir, "calls"))
	if want := "pr create --base main --head " + p.branch + " --title " + title + " --body-file -\n"; calls != want {
		t.Fatalf("gh calls:\n%s\nwant:\n%s", calls, want)
	}
	// The branch is on the remote at the head that was reviewed.
	if at := strings.TrimSpace(testkit.Git(t, p.remote, "rev-parse", "refs/heads/"+p.branch)); at != head {
		t.Fatalf("the remote branch is at %s, want %s", at, head)
	}
	body := readOr(t, filepath.Join(p.ghDir, "body"))
	if body != out["body"] {
		t.Fatalf("gh received another body than the one reported")
	}
	// Identifiers only: no feature, task or requirement title and no human-test text.
	for _, private := range []string{"Sign in", "Session on sign-in", "Readable sign-in", "covered by the integration test", "screen reader"} {
		if strings.Contains(body, private) {
			t.Fatalf("the body contains %q:\n%s", private, body)
		}
	}
	norm := strings.NewReplacer(head[:7], "<head>", rev, "<review>").Replace(body)
	norm = regexp.MustCompile(`AR-RUN-\d+`).ReplaceAllString(norm, "<run>")
	golden(t, "pr-body.golden.md", norm)
	ev := lastEvent(t, p.r, "pr.created")["data"].(map[string]any)
	if ev["number"] != float64(7) || ev["head"] != head {
		t.Fatalf("pr.created: %v", ev)
	}
	// Asking again at the same head changes nothing; with public titles the title names the feature.
	setConfigLine(t, p.dir, `^(\s+)public_titles: false$`, "${1}public_titles: true")
	testkit.AcceptPolicy(t, p.dir, nil)
	again := data(t, p.impl.Must(t, "pr", "create", p.feat, "--json"))
	if again["already"] != true || again["title"] != "feat("+p.feat+"): Sign in" || !strings.Contains(again["body"].(string), "Session on sign-in") {
		t.Fatalf("pr create again: %v", again)
	}
	if strings.Count(readOr(t, filepath.Join(p.ghDir, "calls")), "\n") != 1 {
		t.Fatalf("gh ran again for the same head:\n%s", readOr(t, filepath.Join(p.ghDir, "calls")))
	}
}

func TestAR_AC_08041_AMergedPullRequestAtTheReviewedHeadIsTheApproval(t *testing.T) {
	p := newPRProject(t)
	p.passReview(t)
	head := p.git(t, "rev-parse", p.branch)
	p.impl.Must(t, "pr", "create", p.feat)
	// Still open: nothing is recorded.
	p.view(t, "OPEN", head, "")
	list := p.impl.Must(t, "pr", "sync", "--json").JSON(t)["data"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["state"] != "open" {
		t.Fatalf("pr sync while open: %v", list)
	}
	// A human merged it on GitHub with a merge commit of the reviewed head.
	mc := p.humanMerge(t, head)
	p.view(t, "MERGED", head, mc)
	list = p.impl.Must(t, "pr", "sync", "--json").JSON(t)["data"].([]any)
	it := list[0].(map[string]any)
	if it["state"] != "recorded" || it["commit"] != mc || it["by"] != "octocat" {
		t.Fatalf("pr sync after the merge: %v", it)
	}
	ev := lastEvent(t, p.r, "pr.merged")["data"].(map[string]any)
	if ev["channel"] != "github-pr" || ev["head"] != head || ev["commit"] != mc {
		t.Fatalf("pr.merged: %v", ev)
	}
	if st := data(t, p.r.Must(t, "feature", "status", p.feat, "--json")); st["status"] != "integrated" || st["merge_commit"] != mc {
		t.Fatalf("the feature after pr sync: status %v merge_commit %v", st["status"], st["merge_commit"])
	}
	if !p.approved(t) {
		t.Fatal("the task is not approved after the pull request was merged")
	}
	if at := p.git(t, "rev-parse", "main"); at != mc {
		t.Fatalf("local main is at %s, the merge is %s", at, mc)
	}
	// The merge commit is accounted for: the consistency check stays quiet.
	if res := p.r.Run("status"); res.Code != 0 || eventCount(t, p.r, "integrity.violation") != 0 {
		t.Fatalf("status after pr sync: %d %s", res.Code, res.Stderr)
	}

	// Another project: the pull request was merged at a head that was never reviewed.
	q := newPRProject(t)
	q.passReview(t)
	qhead := q.git(t, "rev-parse", q.branch)
	q.impl.Must(t, "pr", "create", q.feat)
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(clone), "clone", "-q", "-b", q.branch, q.remote, clone)
	testkit.WriteFile(t, clone, "internal/auth/late.go", "package auth\n")
	testkit.Git(t, clone, "add", "internal/auth/late.go")
	testkit.Git(t, clone, "-c", "user.name=Octo Cat", "-c", "user.email=octo@example.invalid", "commit", "-q", "-m", "late change on GitHub")
	late := strings.TrimSpace(testkit.Git(t, clone, "rev-parse", "HEAD"))
	testkit.Git(t, clone, "push", "-q", "origin", q.branch)
	qmc := q.humanMerge(t, late)
	q.view(t, "MERGED", late, qmc)
	res := q.impl.Run("pr", "sync", "--json")
	if res.Code == 0 || errCode(t, res) != "AR-E0857" {
		t.Fatalf("a merge at another head: %d %s\n%s", res.Code, errCode(t, res), res.Stderr)
	}
	if late == qhead || eventCount(t, q.r, "pr.merged") != 0 || eventCount(t, q.r, "integrity.violation") != 1 {
		t.Fatal("a merge at an unreviewed head was recorded, or no violation was recorded")
	}
	if res := q.impl.Run("pr", "create", q.feat, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0981" {
		t.Fatalf("work goes on after the violation: %d %s", res.Code, errCode(t, res))
	}
}

func TestAR_AC_09221_TheProtectionHelperAppliesSettingsOnlyAfterAnApprovedRequest(t *testing.T) {
	p := newProject(t, true)
	p.session(t)
	gh, ghDir := fakeGH(t)
	p.r.Env = map[string]string{"AGENTREADY_GH": gh}
	human := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_GH": gh}}
	// A remote that is not on GitHub is refused.
	testkit.Git(t, p.dir, "remote", "add", "origin", filepath.Join(t.TempDir(), "elsewhere.git"))
	if res := p.r.Run("remote", "protect", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0858" {
		t.Fatalf("a remote outside GitHub: %d %s", res.Code, errCode(t, res))
	}
	testkit.Git(t, p.dir, "remote", "set-url", "origin", "https://github.com/acme/app.git")
	// Without --apply it only prints the settings, why each is set, and the plan limits.
	res := p.r.Must(t, "remote", "protect")
	for _, want := range []string{`"allow_force_pushes": false`, `"allow_deletions": false`, `"required_linear_history": false`,
		"acme/app", "GitHub Pro", "Nothing changed"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("remote protect does not show %q:\n%s", want, res.Stdout)
		}
	}
	if readOr(t, filepath.Join(ghDir, "calls")) != "" {
		t.Fatal("gh ran without --apply")
	}
	// --apply files a request; nothing reaches GitHub before the human approves it.
	d := data(t, p.r.Must(t, "remote", "protect", "--apply", "--json"))
	id := d["request"].(map[string]any)["id"].(string)
	if card := d["request"].(map[string]any)["card"].(string); !strings.Contains(card, "repos/acme/app/branches/main/protection") {
		t.Fatalf("the card does not show the gh call:\n%s", card)
	}
	if res := p.r.Run("request", "remote-protect"); res.Code != 2 {
		t.Fatalf("a remote-protect request by hand: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.Run("request", "run", id); res.Code != 5 {
		t.Fatalf("a pending request ran: %d %s", res.Code, res.Stderr)
	}
	if readOr(t, filepath.Join(ghDir, "calls")) != "" {
		t.Fatal("gh ran before the approval")
	}
	if res := human.RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	// GitHub Free refuses protection on a private repository: the limit is explained.
	testkit.WriteFile(t, ghDir, "api-fail", "gh: Upgrade to GitHub Pro or make this repository public to enable this feature. (HTTP 403)\n")
	res = p.r.Run("request", "run", id, "--json")
	if res.Code == 0 || errCode(t, res) != "AR-E0859" || !strings.Contains(res.Stdout, "paid plan") {
		t.Fatalf("the plan limit: %d %s\n%s", res.Code, errCode(t, res), res.Stdout)
	}
	if err := os.Remove(filepath.Join(ghDir, "api-fail")); err != nil {
		t.Fatal(err)
	}
	run := data(t, p.r.Must(t, "request", "run", id, "--json"))
	if !strings.Contains(run["outcome"].(string), "applied branch protection") {
		t.Fatalf("request run: %v", run)
	}
	calls := readOr(t, filepath.Join(ghDir, "calls"))
	if !strings.Contains(calls, "api --method PUT repos/acme/app/branches/main/protection --input -") {
		t.Fatalf("gh calls:\n%s", calls)
	}
	payload := readOr(t, filepath.Join(ghDir, "payload"))
	for _, want := range []string{`"allow_force_pushes":false`, `"allow_deletions":false`, `"enforce_admins":true`, `"required_pull_request_reviews":null`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("the settings sent lack %s: %s", want, payload)
		}
	}
}

// pr sync trusts a merge only when the merge commit is on the remote's target: a merge commit that exists only in
// the local repository (made with plumbing, on no branch) is no human merge on GitHub, whatever gh reports.
func TestPRSyncRefusesAMergeCommitThatIsNotOnTheRemoteTarget(t *testing.T) {
	p := newPRProject(t)
	p.passReview(t)
	head := p.git(t, "rev-parse", p.branch)
	p.impl.Must(t, "pr", "create", p.feat)
	main := p.git(t, "rev-parse", "main")
	tree := p.git(t, "rev-parse", head+"^{tree}")
	local := strings.TrimSpace(testkit.Git(t, p.dir, "-c", "user.name=Octo Cat", "-c", "user.email=octo@example.invalid",
		"commit-tree", tree, "-p", main, "-p", head, "-m", "Merge pull request #7"))
	p.view(t, "MERGED", head, local)
	res := p.impl.Run("pr", "sync", "--json")
	if res.Code == 0 || errCode(t, res) != "AR-E0857" {
		t.Fatalf("a merge commit only in the local repository was accepted: %d %s\n%s", res.Code, errCode(t, res), res.Stdout)
	}
	if eventCount(t, p.r, "pr.merged") != 0 {
		t.Fatal("pr.merged was recorded for a merge commit that is not on the remote")
	}
}
