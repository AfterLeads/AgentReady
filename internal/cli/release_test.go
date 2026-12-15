package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_09131_ReportReleaseNotesListsTheFeaturesMergedBetweenTwoTags(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "release", "tag", "v1.0.0")
	p.impl.Must(t, "merge", p.feat)
	mc := p.git(t, "rev-parse", "main")
	p.impl.Must(t, "release", "tag", "v1.1.0")
	out := p.r.Must(t, "report", "release-notes", "--from", "v1.0.0", "--to", "v1.1.0").Stdout
	golden(t, "release-notes.golden.md", strings.NewReplacer(mc[:7], "<merge>").Replace(
		strings.NewReplacer(p.git(t, "rev-parse", "--short", "v1.0.0^{commit}"), "<from>").Replace(out)))
	// Identifiers only: the feature's title stays private.
	if strings.Contains(out, "Sign in") {
		t.Fatalf("the notes show a title:\n%s", out)
	}
	d := data(t, p.r.Must(t, "report", "release-notes", "--from", "v1.0.0", "--to", "v1.1.0", "--json"))
	groups := d["groups"].([]any)
	if d["count"] != float64(1) || len(groups) != 1 || groups[0].(map[string]any)["kind"] != "feat" {
		t.Fatalf("release notes: %v", d)
	}
	if f := groups[0].(map[string]any)["features"].([]any)[0].(map[string]any); f["id"] != p.feat || f["commit"] != mc {
		t.Fatalf("the feature: %v", f)
	}
	// Nothing was merged after v1.1.0; with public titles the title appears.
	if out := p.r.Must(t, "report", "release-notes", "--from", "v1.1.0").Stdout; !strings.Contains(out, "No feature was merged") {
		t.Fatalf("an empty range:\n%s", out)
	}
	setConfigLine(t, p.dir, `^(\s+)public_titles: false$`, "${1}public_titles: true")
	testkit.AcceptPolicy(t, p.dir, nil)
	if out := p.r.Must(t, "report", "release-notes", "--from", "v1.0.0", "--to", "v1.1.0").Stdout; !strings.Contains(out, p.feat+" Sign in") {
		t.Fatalf("public titles:\n%s", out)
	}
	if res := p.r.Run("report", "release-notes", "--from", "v0.9.0", "--json"); res.Code != 9 {
		t.Fatalf("an unknown tag: %d %s", res.Code, res.Stdout)
	}
	if res := p.r.Run("report", "release-notes", "--json"); res.Code != 2 {
		t.Fatalf("no --from: %d %s", res.Code, res.Stdout)
	}
}

func TestAR_AC_09141_RollbackPlanFilesARequestThatStagesTheRevertWithoutRewritingHistory(t *testing.T) {
	p := newMergeProject(t)
	if res := p.impl.Run("rollback", "plan", p.feat, "--reason", "breaks sign-in", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0860" {
		t.Fatalf("a rollback before the merge: %d %s", res.Code, errCode(t, res))
	}
	p.impl.Must(t, "merge", p.feat)
	mc := p.git(t, "rev-parse", "main")
	if res := p.impl.Run("rollback", "plan", p.feat, "--json"); res.Code != 2 {
		t.Fatalf("without --reason: %d", res.Code)
	}
	if res := p.impl.Run("request", "rollback", "--reason", "x"); res.Code != 2 {
		t.Fatalf("a rollback request by hand: %d %s", res.Code, res.Stderr)
	}
	d := data(t, p.impl.Must(t, "rollback", "plan", p.feat, "--reason", "breaks sign-in", "--json"))
	if d["commit"] != mc || d["target"] != "main" || d["mainline"] != float64(1) {
		t.Fatalf("rollback plan: %v", d)
	}
	files := toStrings(d["files"])
	if strings.Join(files, ",") != "docs/auth.md,internal/auth/check.sh,internal/auth/session.go" {
		t.Fatalf("the files the revert changes: %v", files)
	}
	req := d["request"].(map[string]any)
	id, card := req["id"].(string), req["card"].(string)
	if !strings.Contains(card, "git revert -m 1 --no-commit "+mc) {
		t.Fatalf("the card does not show the revert:\n%s", card)
	}
	if proc := strings.Join(toStrings(d["procedure"]), "\n"); !strings.Contains(proc, "agentready request run "+id) || !strings.Contains(proc, "history is not rewritten") {
		t.Fatalf("procedure:\n%s", proc)
	}
	if res := p.impl.Run("request", "run", id); res.Code != 5 {
		t.Fatalf("before approval: %d %s", res.Code, res.Stderr)
	}
	if res := p.human().RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	// The feature branch does not contain the merge, and main is protected: nothing is staged there.
	if res := p.impl.Run("request", "run", id, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0861" {
		t.Fatalf("on a branch without the merge: %d %s", res.Code, errCode(t, res))
	}
	p.git(t, "switch", "-q", "main")
	if res := p.impl.Run("request", "run", id, "--json"); res.Code == 0 || errCode(t, res) != "AR-E0861" {
		t.Fatalf("on main: %d %s", res.Code, errCode(t, res))
	}
	p.git(t, "switch", "-q", "-c", "fix/p01-roll-back-sign-in")
	run := data(t, p.impl.Must(t, "request", "run", id, "--json"))
	if !strings.Contains(run["outcome"].(string), "staged the revert of "+mc[:7]) {
		t.Fatalf("request run: %v", run)
	}
	if staged := p.git(t, "diff", "--cached", "--name-only"); staged != "docs/auth.md\ninternal/auth/check.sh\ninternal/auth/session.go" {
		t.Fatalf("staged: %q", staged)
	}
	// History is not rewritten: main still ends at the merge, and nothing was committed on the rollback branch.
	if at := p.git(t, "rev-parse", "main"); at != mc {
		t.Fatalf("main moved: %s", at)
	}
	if at := p.git(t, "rev-parse", "HEAD"); at != mc {
		t.Fatalf("the rollback branch got a commit: %s", at)
	}
	if res := p.impl.Run("request", "run", id); res.Code != 1 {
		t.Fatalf("a second run: %d", res.Code)
	}
}

func TestAR_AC_09182_ArchivingAMergedBranchCreatesTheTagAndFilesADeleteRequest(t *testing.T) {
	p := newMergeProject(t)
	setConfigLine(t, p.dir, `^(\s+)after_merge: keep$`, "${1}after_merge: archive")
	testkit.AcceptPolicy(t, p.dir, nil)
	head := p.git(t, "rev-parse", p.branch)
	res := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	id, _ := res["delete_request"].(string)
	if res["archived"] != "archive/"+p.branch || id == "" {
		t.Fatalf("merge: archived %v delete_request %v", res["archived"], res["delete_request"])
	}
	if at := p.git(t, "rev-parse", "archive/"+p.branch); at != head {
		t.Fatalf("the archive tag is at %s, the branch tip %s", at, head)
	}
	// The branch stays until a human approves the request.
	if at := p.git(t, "rev-parse", "refs/heads/"+p.branch); at != head {
		t.Fatalf("the branch was deleted without a request: %s", at)
	}
	show := data(t, p.r.Must(t, "request", "show", id, "--json"))
	if show["kind"] != "request" || !strings.Contains(show["card"].(string), "git branch -D "+p.branch) {
		t.Fatalf("the delete request: %v", show)
	}
	if res := p.impl.Run("request", "run", id); res.Code != 5 {
		t.Fatalf("before approval: %d", res.Code)
	}
	if res := p.human().RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve: %d %s", res.Code, res.Stderr)
	}
	p.impl.Must(t, "request", "run", id)
	if out := p.git(t, "branch", "--list", p.branch); out != "" {
		t.Fatalf("the branch is still there: %q", out)
	}
	if at := p.git(t, "rev-parse", "archive/"+p.branch); at != head {
		t.Fatalf("the archive tag moved: %s", at)
	}
}
