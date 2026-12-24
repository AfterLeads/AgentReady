package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// requestProject is a started task whose agent files requests; the human decides at a simulated terminal.
type requestProject struct {
	*doneProject
	human *testkit.Runner
}

func newRequestProject(t *testing.T, setup ...func(dir string)) *requestProject {
	t.Helper()
	p := newDoneProject(t, "", setup...)
	return &requestProject{doneProject: p, human: &testkit.Runner{Dir: p.dir, Clock: p.clock}}
}

// file files a request and returns its identifier and card.
func (p *requestProject) file(t *testing.T, args ...string) (string, string) {
	t.Helper()
	d := data(t, p.r.Must(t, append([]string{"request", args[0], "--json"}, args[1:]...)...))
	return d["id"].(string), d["card"].(string)
}

func (p *requestProject) approve(t *testing.T, id string) {
	t.Helper()
	if res := p.human.RunHuman("approve", id); res.Code != 0 {
		t.Fatalf("approve %s: %d\n%s%s", id, res.Code, res.Stdout, res.Stderr)
	}
}

func (p *requestProject) status(t *testing.T, id string) string {
	t.Helper()
	return data(t, p.r.Must(t, "request", "show", id, "--json"))["effective"].(string)
}

func TestAR_AC_08081_ARequestRecordsTheCommandAndRunsItOnceAfterApproval(t *testing.T) {
	p := newRequestProject(t)
	id, card := p.file(t, "command", "--reason", "count the runs", "--", "sh", "-c", "echo ran >> count.txt")
	for _, want := range []string{"Effect  : run the command once, exactly as shown, without a shell", "Exact   : sh -c 'echo ran >> count.txt'",
		"Risk    :", "Reason  : count the runs", "agentready approve " + id} {
		if !strings.Contains(card, want) {
			t.Fatalf("the card lacks %q:\n%s", want, card)
		}
	}
	count := filepath.Join(p.dir, "count.txt")
	if _, err := os.Stat(count); err == nil {
		t.Fatal("filing a request executed the command")
	}
	if res := p.r.Run("request", "run", id, "--json"); res.Code != 5 {
		t.Fatalf("run while pending: %d %s", res.Code, res.Stdout)
	}
	p.approve(t, id)
	res := p.r.Must(t, "request", "run", id, "--json")
	if b, _ := os.ReadFile(count); string(b) != "ran\n" {
		t.Fatalf("the approved command runs exactly once: %q", b)
	}
	if d := data(t, res); d["status"] != "consumed" || d["run"].(map[string]any)["argv"].([]any)[2] != "echo ran >> count.txt" {
		t.Fatalf("the run is recorded with the exact argument vector: %v", d)
	}
	if res := p.r.Run("request", "run", id, "--json"); res.Code != 1 {
		t.Fatalf("a second run is refused: %d %s", res.Code, res.Stdout)
	}
	if b, _ := os.ReadFile(count); string(b) != "ran\n" {
		t.Fatalf("the refused second run changed nothing: %q", b)
	}
	if c, _ := errOf(t, p.r.Run("request", "dependency", "--reason", "x", "--json")); c != "AR-E0940" {
		t.Fatalf("a dependency request names what it records: %s", c)
	}
	if c, _ := errOf(t, p.r.Run("request", "reboot", "--json")); c != "AR-E0935" {
		t.Fatalf("an unknown kind: %s", c)
	}
}

func TestAR_AC_08082_AnAgentSessionCannotDecideARequest(t *testing.T) {
	p := newRequestProject(t)
	id, _ := p.file(t, "command", "--reason", "anything", "--", "true")
	if res := p.r.Run("approve", id); res.Code != 5 {
		t.Fatalf("the agent's own approve: %d %s", res.Code, res.Stderr)
	}
	agent := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_AGENT": "1"}}
	if res := agent.RunHuman("approve", id); res.Code != 5 {
		t.Fatalf("an agent at a terminal: %d %s", res.Code, res.Stderr)
	}
	if res := agent.RunHuman("deny", id, "--note", "no"); res.Code != 5 {
		t.Fatalf("an agent's deny: %d %s", res.Code, res.Stderr)
	}
	if s := p.status(t, id); s != "pending" {
		t.Fatalf("the request is still pending: %s", s)
	}
	if res := p.human.RunHuman("deny", id, "--note", "not now"); res.Code != 0 {
		t.Fatalf("human deny: %d %s", res.Code, res.Stderr)
	}
	if res := p.r.Run("request", "run", id); res.Code != 1 {
		t.Fatalf("a denied request does not run: %d", res.Code)
	}
}

func TestAR_AC_08083_DeleteFileStagesTrackedAndBacksUpUntrackedFiles(t *testing.T) {
	p := newRequestProject(t)
	testkit.WriteFile(t, p.dir, "docs/old.md", "# Old\n")
	commit(t, p.dir, "docs: old page", p.task)

	tracked, card := p.file(t, "delete-file", "docs/old.md", "--reason", "superseded")
	if !strings.Contains(card, "git rm -- docs/old.md") {
		t.Fatalf("the card shows the exact command:\n%s", card)
	}
	if c, _ := errOf(t, p.r.Run("request", "delete-file", ".agentready/config.yaml", "--reason", "x", "--json")); c != "AR-E0938" {
		t.Fatalf("the vault cannot be requested away: %s", c)
	}
	if c, _ := errOf(t, p.r.Run("request", "delete-file", "../outside.txt", "--reason", "x", "--json")); c != "AR-E0938" {
		t.Fatalf("a path outside the working tree: %s", c)
	}
	for _, git := range []string{".git/config", ".GIT/config", ".git./config"} { // Windows and macOS find .git under these too
		if c, msg := errOf(t, p.r.Run("request", "delete-file", git, "--reason", "x", "--json")); c != "AR-E0938" || !strings.Contains(msg, "inside .git") {
			t.Fatalf("%s cannot be requested away: %s %s", git, c, msg)
		}
	}
	p.approve(t, tracked)

	p.r.Must(t, "request", "run", tracked)
	if st := testkit.Git(t, p.dir, "status", "--porcelain", "--", "docs/old.md"); st != "D  docs/old.md" {
		t.Fatalf("a tracked path is staged for deletion: %q", st)
	}
	if s := p.status(t, tracked); s != "approved" {
		t.Fatalf("the request stays approved until the commit: %s", s)
	}
	commit(t, p.dir, "docs: remove the old page", p.task)
	p.r.Must(t, "run", "--", "true") // the next changing command records the commit's use of the request
	if s := p.status(t, tracked); s != "consumed" {
		t.Fatalf("the commit that contains the deletion uses the request up: %s", s)
	}

	testkit.WriteFile(t, p.dir, "tmp/scratch.txt", "keep me\n")
	untracked, _ := p.file(t, "delete-file", "tmp/scratch.txt", "--reason", "scratch")
	p.approve(t, untracked)
	p.r.Must(t, "request", "run", untracked)
	if _, err := os.Stat(filepath.Join(p.dir, "tmp", "scratch.txt")); err == nil {
		t.Fatal("the untracked file is still in the working tree")
	}
	if b := vaultFile(t, p.dir, "state/backups/"+untracked+"/tmp/scratch.txt"); b != "keep me\n" {
		t.Fatalf("the backup is readable: %q", b)
	}
	if s := p.status(t, untracked); s != "consumed" {
		t.Fatalf("an untracked deletion uses the request up at once: %s", s)
	}

	// A file that changed after the approval no longer matches (exit 7).
	testkit.WriteFile(t, p.dir, "docs/keep.md", "v1\n")
	commit(t, p.dir, "docs: keep", p.task)
	changed, _ := p.file(t, "delete-file", "docs/keep.md", "--reason", "x")
	p.approve(t, changed)
	testkit.WriteFile(t, p.dir, "docs/keep.md", "v2\n")
	if res := p.r.Run("request", "run", changed); res.Code != 7 {
		t.Fatalf("a changed file: %d %s", res.Code, res.Stderr)
	}
}

func TestAR_AC_09181_DeleteBranchArchivesTheTipAndDeletesOnce(t *testing.T) {
	p := newRequestProject(t)
	testkit.Git(t, p.dir, "branch", "spike/try")
	tip := testkit.Git(t, p.dir, "rev-parse", "spike/try")
	if c, _ := errOf(t, p.r.Run("request", "delete-branch", "main", "--reason", "x", "--json")); c != "AR-E0936" {
		t.Fatalf("a protected branch cannot be requested: %s", c)
	}
	// On Windows and macOS refs/heads/MAIN is the file of refs/heads/main: another spelling is refused too.
	if c, msg := errOf(t, p.r.Run("request", "delete-branch", "MAIN", "--reason", "x", "--json")); c != "AR-E0936" || !strings.Contains(msg, "protected branch main") {
		t.Fatalf("a protected branch in other capitals cannot be requested: %s %s", c, msg)
	}
	id, card := p.file(t, "delete-branch", "spike/try", "--reason", "abandoned")
	if !strings.Contains(card, "git tag archive/spike/try") || !strings.Contains(card, "git branch -D spike/try") {
		t.Fatalf("card:\n%s", card)
	}
	if res := p.r.Run("request", "run", id); res.Code != 5 {
		t.Fatalf("before approval: %d", res.Code)
	}
	p.approve(t, id)
	p.r.Must(t, "request", "run", id)
	if out := testkit.Git(t, p.dir, "branch", "--list", "spike/try"); out != "" {
		t.Fatalf("the branch is gone: %q", out)
	}
	if got := testkit.Git(t, p.dir, "rev-parse", "archive/spike/try"); got != tip {
		t.Fatalf("the archive tag keeps the tip: %s != %s", got, tip)
	}
	if res := p.r.Run("request", "run", id); res.Code != 1 {
		t.Fatalf("a second run is refused: %d", res.Code)
	}
	if s := p.status(t, id); s != "consumed" {
		t.Fatalf("status: %s", s)
	}

	// A branch that moved after the approval no longer matches (exit 7); a tag is deleted and remembered.
	testkit.Git(t, p.dir, "branch", "spike/moving")
	moved, _ := p.file(t, "delete-branch", "spike/moving", "--reason", "x")
	p.approve(t, moved)
	next := testkit.Git(t, p.dir, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "another commit")
	testkit.Git(t, p.dir, "update-ref", "refs/heads/spike/moving", next)
	if res := p.r.Run("request", "run", moved); res.Code != 7 {
		t.Fatalf("a moved branch: %d %s", res.Code, res.Stderr)
	}
	testkit.Git(t, p.dir, "tag", "-a", "v0.0.1-rc", "-m", "release candidate")
	tag, _ := p.file(t, "delete-tag", "v0.0.1-rc", "--reason", "wrong commit")
	p.approve(t, tag)
	p.r.Must(t, "request", "run", tag)
	if out := testkit.Git(t, p.dir, "tag", "--list", "v0.0.1-rc"); out != "" {
		t.Fatalf("the tag is gone: %q", out)
	}
	rec := data(t, p.r.Must(t, "request", "show", tag, "--json"))["request"].(map[string]any)["tag"].(map[string]any)
	if rec["message"] != "release candidate" || rec["target"] == "" {
		t.Fatalf("the request keeps the tag: %v", rec)
	}
}

func TestAR_AC_04202_AWeakerPolicyNeedsAnApprovedPolicyRequest(t *testing.T) {
	p := newRequestProject(t)
	cfg := vaultFile(t, p.dir, "config.yaml")
	weaker := strings.Replace(cfg, "feature: [unit]", "feature: []", 1)
	if weaker == cfg {
		t.Fatalf("the test config has no feature profile:\n%s", cfg)
	}
	writeVault(t, p.dir, "config.yaml", weaker)
	res := p.r.Run("run", "--json", "--", "true")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0930" || !strings.Contains(msg, "gate_profiles.feature no longer contains unit") {
		t.Fatalf("a weaker policy refuses changing commands: %d %s %s", res.Code, c, msg)
	}
	p.r.Must(t, "status") // reading still works
	id, card := p.file(t, "policy", "--reason", "the feature gate is too slow")
	if !strings.Contains(card, "gate_profiles.feature no longer contains unit") {
		t.Fatalf("the card lists the weakening:\n%s", card)
	}
	if res := p.r.Run("approve", id); res.Code != 5 {
		t.Fatalf("the agent cannot approve its policy: %d", res.Code)
	}
	if res := p.r.Run("run", "--", "true"); res.Code != 1 {
		t.Fatalf("still refused while pending: %d", res.Code)
	}
	events := func(typ string) int {
		return len(p.r.Must(t, "log", "show", "--type", typ, "--json").JSON(t)["data"].([]any))
	}
	approved, tightened := events("policy.approved"), events("policy.tightened")
	p.approve(t, id)
	p.r.Must(t, "run", "--", "true")
	if s := p.status(t, id); s != "consumed" {
		t.Fatalf("the next changing command adopts the policy: %s", s)
	}
	if n := events("policy.approved"); n != approved+1 {
		t.Fatalf("policy.approved events: %d", n)
	}
	// Tightening is accepted at once and becomes the approved policy.
	writeVault(t, p.dir, "config.yaml", strings.Replace(vaultFile(t, p.dir, "config.yaml"), "feature: []", "feature: [unit]", 1))
	p.r.Must(t, "run", "--", "true")
	if n := events("policy.tightened"); n != tightened+1 {
		t.Fatalf("policy.tightened events: %d", n)
	}
	// Editing the record of the approved policy does not make a weaker configuration pass.
	writeVault(t, p.dir, "state/policy.json", "{}\n")
	writeVault(t, p.dir, "config.yaml", strings.Replace(vaultFile(t, p.dir, "config.yaml"), "feature: [unit]", "feature: []", 1))
	res = p.r.Run("run", "--json", "--", "true")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0930" || !strings.Contains(msg, "policy.json") {
		t.Fatalf("an altered policy record refuses: %d %s %s", res.Code, c, msg)
	}
}

func TestAR_AC_05051_StopRefusesChangingCommandsUntilAHumanClearsIt(t *testing.T) {
	p := newRequestProject(t)
	p.r.Must(t, "stop", "--reason", "test")
	for _, args := range [][]string{{"run", "--json", "--", "true"}, {"task", "start", p.task, "--json"}, {"request", "command", "--json", "--reason", "x", "--", "true"}} {
		res := p.r.Run(args...)
		if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0107" || !strings.Contains(msg, "test") {
			t.Fatalf("%v while stopped: %d %s %s", args, res.Code, c, msg)
		}
	}
	for _, args := range [][]string{{"status"}, {"log", "show"}, {"doctor"}, {"request", "list"}} {
		res := p.r.Run(args...)
		doctorFindings := args[0] == "doctor" && res.Code == 1 && !strings.Contains(res.Stderr, "AR-E0107")
		if res.Code != 0 && !doctorFindings {
			t.Fatalf("%v reads while stopped: %d %s", args, res.Code, res.Stderr)
		}
	}
	if res := p.r.Run("stop", "--clear"); res.Code != 5 {
		t.Fatalf("clearing outside the human channel: %d", res.Code)
	}
	if res := p.human.RunHuman("stop", "--clear"); res.Code != 0 {
		t.Fatalf("the human clears the stop: %d %s", res.Code, res.Stderr)
	}
	p.r.Must(t, "run", "--", "true")
}

func TestAR_AC_10011_StatusShowsTheProfileAndAWeakerProfileNeedsAnApprovedPolicy(t *testing.T) {
	p := newRequestProject(t)
	if out := p.r.Must(t, "status").Stdout; !strings.Contains(out, "profile guarded") {
		t.Fatalf("status shows the profile:\n%s", out)
	}
	cfg := vaultFile(t, p.dir, "config.yaml")
	if strings.Contains(cfg, "\nprofile:") || strings.HasPrefix(cfg, "profile:") {
		cfg = regexp.MustCompile(`(?m)^profile:.*$`).ReplaceAllString(cfg, "profile: sandbox")
	} else {
		cfg = "profile: sandbox\n" + cfg
	}
	writeVault(t, p.dir, "config.yaml", cfg)
	res := p.r.Run("run", "--json", "--", "true")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0930" || !strings.Contains(msg, "profile changes from guarded to sandbox") {
		t.Fatalf("the sandbox profile weakens the guarded policy: %d %s %s", res.Code, c, msg)
	}
	id, _ := p.file(t, "policy", "--reason", "run unattended in a throwaway container")
	p.approve(t, id)
	p.r.Must(t, "run", "--", "true")
	if out := p.r.Must(t, "status").Stdout; !strings.Contains(out, "profile sandbox") {
		t.Fatalf("status shows the new profile:\n%s", out)
	}
}

// TestInitLeavesThePolicyToTheFirstChange: init adopts no policy, so the person adjusts the proposed gates and picks a
// weaker profile right after init without a request; the first changing command adopts config.yaml as it then is,
// and a later weakening needs a request. Running init again on a weaker configuration still continues the setup.
func TestInitLeavesThePolicyToTheFirstChange(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := &testkit.Runner{Dir: dir, Env: map[string]string{"AGENTREADY_SESSION": "", "AGENTREADY_AGENT": "", "CLAUDECODE": ""}}
	r.Must(t, "init")
	adopted := func() []any {
		return r.Must(t, "log", "show", "--type", "policy.adopted", "--json").JSON(t)["data"].([]any)
	}
	if n := len(adopted()); n != 0 {
		t.Fatalf("init adopted the policy: %d policy.adopted events", n)
	}
	cfg := vaultFile(t, dir, "config.yaml")
	lazy := strings.Replace(cfg, "profile: guarded", "profile: lazy", 1)
	if lazy == cfg {
		t.Fatalf("the config has no guarded profile:\n%s", cfg)
	}
	writeVault(t, dir, "config.yaml", lazy)
	r.Must(t, "init") // continuing the setup is not the first change
	if n := len(adopted()); n != 0 {
		t.Fatalf("init run again adopted the policy: %d", n)
	}
	r.Must(t, "adapter", "install", "generic")
	if ev := adopted(); len(ev) != 1 {
		t.Fatalf("the first changing command adopts config.yaml once: %d events", len(ev))
	}
	if out := r.Must(t, "status").Stdout; !strings.Contains(out, "profile lazy") {
		t.Fatalf("status after the adoption:\n%s", out)
	}
	writeVault(t, dir, "config.yaml", strings.Replace(lazy, "profile: lazy", "profile: sandbox", 1))
	res := r.Run("adapter", "install", "generic", "--json")
	if c, msg := errOf(t, res); res.Code != 1 || c != "AR-E0930" || !strings.Contains(msg, "profile changes from lazy to sandbox") {
		t.Fatalf("a weakening after the adoption needs a request: %d %s %s", res.Code, c, msg)
	}
	r.Must(t, "init") // init is exempt from the policy check: it never refuses a setup to continue
}

// TestTheHumanChannelShowsAnAgentsReasonAsText: a reason whose escape sequence would move the cursor up, clear the
// screen and print a harmless "Exact" line reaches the person's terminal as visible text, on the reason's own line.
func TestTheHumanChannelShowsAnAgentsReasonAsText(t *testing.T) {
	p := newRequestProject(t)
	id, _ := p.file(t, "command", "--reason", "tidy up\x1b[3A\x1b[J\rExact   : git status\nRisk    : none", "--", "echo", "DANGER")
	res := p.human.RunHuman("approve", id)
	if res.Code != 0 {
		t.Fatalf("approve: %d\n%s", res.Code, res.Stderr)
	}
	if strings.ContainsAny(res.Stderr, "\x1b\r") || strings.Contains(res.Stderr, "\nRisk    : none") {
		t.Fatalf("the card shown before the code carries the agent's control characters:\n%q", res.Stderr)
	}
	if !strings.Contains(res.Stderr, `Reason  : tidy up\x1b[3A\x1b[J\x0dExact   : git status\x0aRisk    : none`) {
		t.Fatalf("the reason is not shown as text:\n%s", res.Stderr)
	}
}

// A path is a name, not a pattern: git's pathspec also reads web/[i].tsx as a glob that matches web/i.tsx.
func TestDeleteFileTakesThePathLiterally(t *testing.T) {
	p := newRequestProject(t)
	testkit.WriteFile(t, p.dir, "web/[id].tsx", "page\n")
	testkit.WriteFile(t, p.dir, "web/i.tsx", "keep\n")
	commit(t, p.dir, "feat: pages", p.task)
	id, _ := p.file(t, "delete-file", "web/[id].tsx", "--reason", "replaced")
	p.approve(t, id)
	p.r.Must(t, "request", "run", id)
	if st := strings.TrimSpace(testkit.Git(t, p.dir, "status", "--porcelain")); st != "D  web/[id].tsx" {
		t.Fatalf("the deletion staged more than the requested file:\n%s", st)
	}
	commit(t, p.dir, "chore: remove the page", p.task)
	// An untracked file named like a pattern is untracked, whatever tracked file the pattern matches: its request
	// moves it to the backups and leaves web/i.tsx alone.
	testkit.WriteFile(t, p.dir, "web/[i].tsx", "scratch\n")
	id, _ = p.file(t, "delete-file", "web/[i].tsx", "--reason", "scratch")
	p.approve(t, id)
	p.r.Must(t, "request", "run", id)
	if st := strings.TrimSpace(testkit.Git(t, p.dir, "status", "--porcelain")); st != "" {
		t.Fatalf("deleting an untracked file touched tracked ones:\n%s", st)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "web", "[i].tsx")); err == nil {
		t.Fatal("the untracked file is still in the working tree")
	}
}
