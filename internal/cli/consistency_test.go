package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// newReq adds a requirement with one criterion and returns its identifier, file and criterion.
func newReq(t *testing.T, p *project, title, statement string, extra ...string) (string, string, string) {
	t.Helper()
	args := append([]string{"new", "req", "--title", title, "--priority", "should", "--statement", statement,
		"--ac", "Given a user, when " + strings.ToLower(title) + " runs, then a record exists.", "--json"}, extra...)
	id, file := created(t, p.r.Must(t, args...))
	ac := regexp.MustCompile(`AR-AC-\d+`).FindString(vaultFile(t, p.dir, file))
	return id, file, ac
}

// On one fixture the consistency checker reports the duplicate, the near-duplicate, the requirement without task,
// the task without requirement, the foreign criterion and the cited superseded decision, each with identifiers.
func TestAR_AC_03211_TheConsistencyCheckerReportsEachGraphAndTextDefect(t *testing.T) {
	p := newProject(t, false)
	dup, _, _ := newReq(t, p, "Sign in again", "The system shall let a user sign in.")
	near, _, _ := newReq(t, p, "Sign in on the web", "The system shall let a user sign in now.")
	other, _, otherAC := newReq(t, p, "Export", "The system shall export the audit log as CSV.")
	fill(t, p.dir, p.featFile, "acceptance", "["+p.ac+", "+otherAC+"]")
	lone, _ := created(t, p.r.Must(t, "new", "task", "--feature", p.feat, "--title", "Tidy the docs", "--json"))
	adr, adrFile := created(t, p.r.Must(t, "new", "adr", "--title", "Sessions in memory", "--json"))
	fill(t, p.dir, adrFile, "status", "superseded")
	fill(t, p.dir, p.reqFile, "links", "{specs: [], decisions: ["+adr+"]}")

	res := p.r.Run("spec", "check", "--json")
	v := data(t, res)
	got := map[string][]string{}
	for _, x := range v["problems"].([]any) {
		d := x.(map[string]any)
		got[d["rule"].(string)] = append(got[d["rule"].(string)], d["item"].(string)+" "+d["severity"].(string)+": "+d["message"].(string))
	}
	has := func(rule, item, text string) {
		t.Helper()
		for _, m := range got[rule] {
			if strings.HasPrefix(m, item+" ") && strings.Contains(m, text) {
				return
			}
		}
		t.Errorf("%s on %s with %q not reported: %v", rule, item, text, got[rule])
	}
	has("CNS-01", dup, "duplicate of "+p.req)
	has("CNS-02", near, "near-duplicate of "+p.req)
	has("CNS-04", other, "no feature, no task")
	has("CNS-05", lone, "no criterion of the task belongs to a requirement")
	has("CNS-06", p.feat, otherAC+" belongs to "+other)
	has("CNS-07", p.req, "cites "+adr+", which is superseded")
	if res.Code != 1 || v["errors"].(float64) < 3 {
		t.Fatalf("duplicates, foreign criteria and superseded decisions are errors: exit %d, %v errors", res.Code, v["errors"])
	}
}

func TestAProposalIsRefusedOnAConsistencyError(t *testing.T) {
	p := newProject(t, false)
	dup, _, dupAC := newReq(t, p, "Sign in again", "The system shall let a user sign in.")
	fill(t, p.dir, p.featFile, "requirements", "["+p.req+", "+dup+"]")
	fill(t, p.dir, p.featFile, "acceptance", "["+p.ac+", "+dupAC+"]")
	fill(t, p.dir, p.taskFile, "acceptance", "["+p.ac+", "+dupAC+"]")
	res := p.r.Run("plan", "propose", "--reason", "first complete plan")
	if code, _ := errOf(t, p.r.Run("plan", "propose", "--reason", "first complete plan", "--json")); code != "AR-E0711" || !strings.Contains(res.Stdout, "CNS-01") {
		t.Fatalf("refused on the duplicate: %s\n%s", code, res.Stdout)
	}
}

// Requirement pairs that share an area and a subject tag are listed; the reviewer's judgement of each pair is
// recorded; an unjudged pair prevents a PASS plan review.
func TestAR_AC_03271_ContradictionCandidatesAreJudgedBeforeAPlanReviewPasses(t *testing.T) {
	p := newProject(t, false)
	limit, limitFile, limitAC := newReq(t, p, "Session limit", "The system shall end the oldest session when a user signs in again.", "--area", "auth")
	fill(t, p.dir, limitFile, "status", "approved") // a draft requirement of the plan stops a PASS too (PLC-08)
	fill(t, p.dir, p.featFile, "requirements", "["+p.req+", "+limit+"]")
	fill(t, p.dir, p.featFile, "acceptance", "["+p.ac+", "+limitAC+"]")
	fill(t, p.dir, p.taskFile, "acceptance", "["+p.ac+", "+limitAC+"]")
	fill(t, p.dir, p.reqFile, "area", "auth")
	fill(t, p.dir, p.reqFile, "subject", "[session]")
	fill(t, p.dir, limitFile, "subject", "[session, limit]")
	if out := p.r.Run("spec", "check").Stdout; !strings.Contains(out, "CNS-09") || !strings.Contains(out, "contradiction candidate: "+p.req+" and "+limit) {
		t.Fatalf("the pair is listed:\n%s", out)
	}
	implID := p.session(t)
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": implID}}
	impl.Must(t, "plan", "propose", "--reason", "first complete plan")
	v := data(t, impl.Must(t, "review", "request", "--plan", p.plan, "--json"))
	id := v["id"].(string)
	if pairs := strs(v["pairs"]); len(pairs) != 1 || pairs[0] != p.req+"|"+limit {
		t.Fatalf("the review lists the pair: %v", v)
	}
	rp := &reviewProject{doneProject: &doneProject{project: p}}
	rev := rp.runner(rp.reviewer(t))
	token, lenses := start(t, rev, id)
	answer(t, rev, id, lenses, false)
	if code, ecode, msg, _ := submit(t, rev, "pass", token); code == 0 || ecode != "AR-E0905" || !strings.Contains(msg, "contradiction candidates not judged: "+p.req+" and "+limit) {
		t.Fatalf("an unjudged pair stops a PASS: %d %s %s", code, ecode, msg)
	}
	if res := rev.Run("review", "pair", "judge", "--pair", p.req+",AR-REQ-9999", "--judgement", "consistent", "--note", "x", "--json"); res.Code == 0 {
		t.Fatal("only a listed pair is judged")
	} else if c, _ := errOf(t, res); c != "AR-E0916" {
		t.Fatalf("code %s", c)
	}
	rev.Must(t, "review", "pair", "judge", "--pair", limit+","+p.req, "--judgement", "conflicting", "--note", "signing in again cannot both keep and end a session")
	if code, _, msg, _ := submit(t, rev, "pass", token); code == 0 || !strings.Contains(msg, "judged conflicting without a finding") {
		t.Fatalf("a conflicting pair needs a finding: %d %s", code, msg)
	}
	rev.Must(t, "review", "pair", "judge", "--pair", p.req+","+limit, "--judgement", "consistent", "--note", "the limit narrows sign-in, both hold")
	if code, _, msg, d := submit(t, rev, "pass", token); code != 0 || d["verdict"] != "pass" {
		t.Fatalf("judged pairs let the review pass: %d %s", code, msg)
	}
	show := p.r.Must(t, "review", "show", id).Stdout
	if !strings.Contains(show, "## Contradiction candidates") || !strings.Contains(show, "**consistent**: the limit narrows sign-in, both hold") {
		t.Fatalf("the record keeps the judgement:\n%s", show)
	}
}
