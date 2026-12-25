package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/testkit"
)

// chatter types messages in the chat of Claude Code, as its prompt hook hands them to the engine.
type chatter struct {
	t     *testing.T
	r     *testkit.Runner
	extra map[string]any // more of the hook's payload, such as agent_id
}

func newChatter(t *testing.T, dir string, clock core.Clock) *chatter {
	return &chatter{t: t, r: &testkit.Runner{Dir: dir, Clock: clock, Env: map[string]string{"AGENTREADY_AGENT": "claude-code", "CLAUDECODE": "1",
		"CLAUDE_CODE_ENTRYPOINT": "cli"}}}
}

// say sends a message and returns what the person sees and the note the agent gets.
func (c *chatter) say(message string) (answer, note string) {
	c.t.Helper()
	m := map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "prompt": message}
	for k, v := range c.extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	c.r.Input = string(b)
	res := c.r.Must(c.t, "hook", "agent", "--tool", "claude-code", "--event", "user-prompt")
	if strings.TrimSpace(res.Stdout) == "" {
		return "", ""
	}
	var a struct {
		Decision, Reason, SystemMessage string
		HookSpecificOutput              struct{ AdditionalContext string }
	}
	if err := json.Unmarshal([]byte(res.Stdout), &a); err != nil {
		c.t.Fatalf("%v\n%s", err, res.Stdout)
	}
	if a.Decision == "block" {
		return a.Reason, ""
	}
	return a.SystemMessage, a.HookSpecificOutput.AdditionalContext
}

func (c *chatter) want(message string, parts ...string) string {
	c.t.Helper()
	got, _ := c.say(message)
	for _, p := range parts {
		if !strings.Contains(got, p) {
			c.t.Fatalf("%s: the answer lacks %q:\n%s", message, p, got)
		}
	}
	return got
}

// setConfig replaces text in config.yaml, which must be there.
func setConfig(t *testing.T, dir string, pairs ...string) {
	t.Helper()
	cfg := vaultFile(t, dir, "config.yaml")
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(cfg, pairs[i]) {
			t.Fatalf("config.yaml has no %q", pairs[i])
		}
		cfg = strings.Replace(cfg, pairs[i], pairs[i+1], 1)
	}
	writeVault(t, dir, "config.yaml", cfg)
}

// adopt makes config.yaml as it stands the project's policy: the first change of a new project does.
func adopt(t *testing.T, dir string, clock core.Clock) {
	t.Helper()
	(&testkit.Runner{Dir: dir, Clock: clock}).Must(t, "new", "adr", "--title", "The settings are ours")
}

func chatProject(t *testing.T) (string, *core.FixedClock) {
	t.Helper()
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	clock := &core.FixedClock{T: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	(&testkit.Runner{Dir: dir, Clock: clock}).Must(t, "init")
	return dir, clock
}

func lazyState(t *testing.T, dir string) map[string]any {
	t.Helper()
	return data(t, (&testkit.Runner{Dir: dir}).Must(t, "lazy", "status", "--json"))
}

// TestChatSwitchesLazyModeOnAndOff: /agentready-lazy on sets the profile with its whole preset, whatever config.yaml
// said before, without a terminal; off puts every setting back as it was.
func TestChatSwitchesLazyModeOnAndOff(t *testing.T) {
	for name, c := range map[string]struct {
		edit []string
		back []string // what differs from the text before once Lazy mode is off again
	}{
		"guarded":     {},
		"phase-gated": {edit: []string{"profile: guarded", "profile: phase-gated", "granularity: feature", "granularity: phase"}},
		"own choices": {edit: []string{"enforcement: warn", "enforcement: block", "min_completeness: 85", "min_completeness: 97", "push: auto", "push: manual"}},
		"sandbox": {edit: []string{"profile: guarded", "profile: sandbox"},
			back: []string{"profile: sandbox", "profile: guarded"}}, // never back below guarded
	} {
		t.Run(name, func(t *testing.T) {
			dir, clock := chatProject(t)
			if len(c.edit) > 0 {
				setConfig(t, dir, c.edit...)
				adopt(t, dir, clock)
			}
			before := vaultFile(t, dir, "config.yaml")
			chat := newChatter(t, dir, clock)
			chat.want("/agentready-lazy on", "Lazy mode is on", "→ lazy", "nothing is approved for you yet")
			if st := lazyState(t, dir); st["on"] != true {
				t.Fatalf("not fully on: %v\n%s", st, vaultFile(t, dir, "config.yaml"))
			}
			chat.want("/agentready-lazy on", "on already")
			chat.want("/agentready-lazy", "Lazy mode on.")
			chat.want("/agentready-lazy off", "Lazy mode is off")
			want := before
			for i := 0; i < len(c.back); i += 2 {
				want = strings.Replace(want, c.back[i], c.back[i+1], 1)
			}
			if got := vaultFile(t, dir, "config.yaml"); got != want {
				t.Fatalf("off did not put the settings back:\n%s", diffLines(want, got))
			}
			chat.want("/agentready-lazy off", "off already")
			(&testkit.Runner{Dir: dir, Clock: clock}).Must(t, "doctor")
		})
	}
}

func diffLines(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var out []string
	for i := 0; i < len(w) || i < len(g); i++ {
		a, b := "", ""
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			out = append(out, "- "+a, "+ "+b)
		}
	}
	return strings.Join(out, "\n")
}

// TestLazyHalfOnIsNamedAndCompleted: naming the profile alone in config.yaml is not enough; every place says so, and
// the switch completes it and still knows what was there before.
func TestLazyHalfOnIsNamedAndCompleted(t *testing.T) {
	dir, clock := chatProject(t)
	before := vaultFile(t, dir, "config.yaml")
	setConfig(t, dir, "profile: guarded", "profile: lazy")
	adopt(t, dir, clock)
	r := &testkit.Runner{Dir: dir, Clock: clock}
	for _, cmd := range [][]string{{"status"}, {"config", "validate"}, {"doctor"}, {"lazy", "status"}} {
		if res := r.Run(cmd...); !strings.Contains(res.Stdout, "only half on") && !strings.Contains(res.Stderr, "only half on") {
			t.Fatalf("%v does not say Lazy mode is half on:\n%s%s", cmd, res.Stdout, res.Stderr)
		}
	}
	chat := newChatter(t, dir, clock)
	chat.want("/agentready-lazy on", "Lazy mode is on", "approval.granularity: feature → phase")
	if st := lazyState(t, dir); st["on"] != true {
		t.Fatalf("%v", st)
	}
	chat.want("/agentready-lazy off", "profile guarded")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("off after a half switch:\n%s", diffLines(before, got))
	}
}

// TestChatCommandsNeedAPerson: a message that may not come from the person at the tool switches nothing on and decides
// nothing; stopping, and switching Lazy mode off, only take autonomy away and work for anyone.
func TestChatCommandsNeedAPerson(t *testing.T) {
	dir, clock := chatProject(t)
	before := vaultFile(t, dir, "config.yaml")
	for name, c := range map[string]struct {
		env   map[string]string
		extra map[string]any
	}{
		"a subagent":                  {extra: map[string]any{"agent_id": "a1", "agent_type": "Explore"}},
		"an agent's shell":            {env: map[string]string{"AGENTREADY_SESSION": "AR-SES-0001"}},
		"started by OpenCode":         {env: map[string]string{"AGENTREADY_AGENT": "opencode"}},
		"started by Gemini":           {env: map[string]string{"GEMINI_CLI": "1"}},
		"started by Cursor's agent":   {env: map[string]string{"CURSOR_AGENT": "1"}},
		"headless, says Claude":       {env: map[string]string{"CLAUDE_CODE_SESSION_ATTENDED": "0"}},
		"headless, by the entrypoint": {env: map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-cli"}},
	} {
		chat := newChatter(t, dir, clock)
		for k, v := range c.env {
			chat.r.Env[k] = v
		}
		chat.extra = c.extra
		t.Log(name)
		for _, m := range []string{"/agentready-lazy on", "/agentready-approve AR-APR-0001", "/agentready-deny AR-APR-0001 no"} {
			if got := chat.want(m, "Nothing changed: AgentReady takes this only from a person"); !strings.Contains(got, "In your own terminal: agentready ") {
				t.Fatalf("%s: %s: no terminal command:\n%s", name, m, got)
			}
		}
		if got := vaultFile(t, dir, "config.yaml"); got != before {
			t.Fatalf("%s changed config.yaml:\n%s", name, diffLines(before, got))
		}
	}
	// An attended session of a tool that embeds Claude Code is a person's.
	chat := newChatter(t, dir, clock)
	chat.r.Env["CLAUDE_CODE_ENTRYPOINT"], chat.r.Env["CLAUDE_CODE_SESSION_ATTENDED"] = "sdk-ts", "1"
	chat.want("/agentready-lazy on", "Lazy mode is on")

	// Off works for a message no person stands behind, and keeps what Lazy mode holds stricter.
	chat.extra = map[string]any{"agent_id": "a1"}
	chat.want("/agentready-lazy off", "Lazy mode is off", "scope.enforcement stays block (it was warn)", "budgets.mode stays block")
	// The person puts the rest back.
	chat.extra = nil
	chat.want("/agentready-lazy off", "Lazy mode is off")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("the person's off:\n%s", diffLines(before, got))
	}
	chat.extra = map[string]any{"agent_id": "a1"}
	chat.want("/agentready-stop the tests delete data", "All work is stopped: the tests delete data", "agentready stop --clear")
	r := &testkit.Runner{Dir: dir, Clock: clock}
	if res := r.Run("new", "idea", "--title", "x"); res.Code == 0 {
		t.Fatal("a changing command ran during the stop")
	}
	chat.extra = nil
	chat.want("/agentready-status", "work is stopped (the tests delete data)", "agentready stop --clear")
	if got := chat.want("/agentready-lazy on"); !strings.HasPrefix(got, "Nothing changed") {
		t.Fatalf("during a stop: %s", got)
	}
}

// TestChatLazyOnTakesOneLine: a longer text that begins with the command switches nothing on.
func TestChatLazyOnTakesOneLine(t *testing.T) {
	dir, clock := chatProject(t)
	before := vaultFile(t, dir, "config.yaml")
	chat := newChatter(t, dir, clock)
	for _, m := range []string{"/agentready-lazy on\nand then build the login page", "/agentready-lazy\non"} {
		if got, _ := chat.say(m); !strings.HasPrefix(got, "Nothing changed") {
			t.Fatalf("%q: %s", m, got)
		}
	}
	for _, m := range []string{"/agentready-lazy on please", "/agentready-lazy yes"} {
		chat.want(m, "Nothing changed", "on, off, report, seen")
	}
	for _, m := range []string{"please type /agentready-lazy on", "lazy on", "/agentready-plan"} {
		if got, note := chat.say(m); got+note != "" {
			t.Fatalf("%q was answered: %s%s", m, got, note)
		}
	}
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("changed:\n%s", diffLines(before, got))
	}
}

// TestChatLazyOnRefusesToLoosenMore: the chat command makes the switch and nothing else; anything beyond it is shown
// and confirmed at a terminal.
func TestChatLazyOnRefusesToLoosenMore(t *testing.T) {
	for name, c := range map[string]struct {
		edit []string
		why  string
	}{
		"the project wants the terminal": {[]string{"lazy_at_terminal: false", "lazy_at_terminal: true"}, "approval.lazy_at_terminal is true"},
		"looser Lazy mode settings":      {[]string{"auto_tier: T1", "auto_tier: T2"}, "lazy.auto_tier"},
		"an unapproved looser file":      {[]string{"network: ask", "network: allow"}, "nobody approved that yet"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, clock := chatProject(t)
			setConfig(t, dir, c.edit...)
			before := vaultFile(t, dir, "config.yaml")
			chat := newChatter(t, dir, clock)
			chat.want("/agentready-lazy on", "Nothing changed", c.why, "agentready lazy on")
			if got := vaultFile(t, dir, "config.yaml"); got != before {
				t.Fatalf("changed:\n%s", diffLines(before, got))
			}
			if res := (&testkit.Runner{Dir: dir, Clock: clock}).RunHuman("lazy", "on"); res.Code != 0 || !strings.Contains(res.Stderr, "profile: guarded → lazy") {
				t.Fatalf("at the terminal: %d %s", res.Code, res.Stderr)
			}
			if st := lazyState(t, dir); st["on"] != true {
				t.Fatalf("%v", st)
			}
		})
	}
}

// TestLazyCommandsAtTheTerminal: on needs the person's code; off is open to everyone but restores only for a person.
func TestLazyCommandsAtTheTerminal(t *testing.T) {
	dir, clock := chatProject(t)
	before := vaultFile(t, dir, "config.yaml")
	agent := &testkit.Runner{Dir: dir, Clock: clock, TTY: true, Input: "yes\n", Env: map[string]string{"AGENTREADY_AGENT": "codex"}}
	if c, _ := errOf(t, agent.Run("lazy", "on", "--json")); c != "AR-E0401" {
		t.Fatalf("an agent switched Lazy mode on: %s", c)
	}
	switchLazyOn(t, dir, clock)
	if out := agent.Must(t, "lazy", "off").Stdout; !strings.Contains(out, "scope.enforcement stays block") {
		t.Fatalf("off by an agent:\n%s", out)
	}
	if cfg := vaultFile(t, dir, "config.yaml"); !strings.Contains(cfg, "profile: guarded") || strings.Contains(cfg, "- mandate") {
		t.Fatalf("still lazy:\n%s", cfg)
	}
	if res := (&testkit.Runner{Dir: dir, Clock: clock}).RunHuman("lazy", "off"); res.Code != 0 || vaultFile(t, dir, "config.yaml") != before {
		t.Fatalf("off by the person: %d %s\n%s", res.Code, res.Stderr, diffLines(before, vaultFile(t, dir, "config.yaml")))
	}
	log := (&testkit.Runner{Dir: dir, Clock: clock}).Must(t, "log", "show", "--type", "lazy.switched").Stdout
	if strings.Count(log, "lazy.switched") != 3 {
		t.Fatalf("the worklog records each switch:\n%s", log)
	}
}

// TestAR_AC_08031_ChatApprovesOnTheSecondMessage: the first message shows AgentReady's own card, the same one typed again within
// half an hour approves it; a card that changed or grew old is shown again; without the prompt-hook channel the card
// comes with the terminal command.
func TestAR_AC_08031_ChatApprovesOnTheSecondMessage(t *testing.T) {
	p := newReviewProject(t, "")
	p.passReview(t)
	id := data(t, p.impl.Must(t, "approval", "request", "--feature", p.feat, "--json"))["id"].(string)
	chat := newChatter(t, p.dir, p.clock)
	status := func() string {
		t.Helper()
		return data(t, p.r.Must(t, "approval", "show", id, "--json"))["effective"].(string)
	}
	approve := "/agentready-approve " + id
	for i := 0; i < 2; i++ {
		chat.want(approve, "AgentReady approval needed — "+id, "takes approvals in a terminal only", "agentready approve "+id)
	}
	if s := status(); s != "pending" {
		t.Fatalf("approved without the channel: %s", s)
	}
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	chat.want("/agentready-approve", id, "To decide")
	chat.want(approve, "type the same command again")
	p.clock.T = p.clock.T.Add(31 * time.Minute)
	chat.want(approve, "type the same command again")
	chat.want("/agentready-approve "+id+" now", "takes only the identifier")
	chat.want("/agentready-deny "+id, "say what is wrong")
	for _, text := range []string{"Please approve " + id + " when you can", "approve " + id + " and merge it", "approve " + id + "\nthanks"} {
		if a, n := chat.say(text); a+n != "" {
			t.Fatalf("%q was answered: %s%s", text, a, n)
		}
	}
	if s := status(); s != "pending" {
		t.Fatalf("decided too early: %s", s)
	}
	chat.extra = map[string]any{"agent_id": "a1"}
	chat.want(approve, "only from a person")
	chat.extra = nil
	answer, note := chat.say(approve)
	if !strings.HasPrefix(answer, id+" approved") || !strings.Contains(note, "the user approved "+id) || !strings.Contains(note, "agentready merge") {
		t.Fatalf("answer %q, note %q", answer, note)
	}
	v := data(t, p.r.Must(t, "approval", "show", id, "--json"))
	if d := v["decision"].(map[string]any); v["effective"] != "approved" || v["sealed"] != true || d["channel"] != "prompt-hook" || d["by"] != "human" {
		t.Fatalf("decision: %v", v)
	}
	chat.want(approve, "Nothing changed")
}

// TestChatDecidesRequestsAndAnswersQuestions: a request of the agent is decided the same way, a denial carries the
// person's words to the agent, and an open question is answered by its number.
func TestChatDecidesRequestsAndAnswersQuestions(t *testing.T) {
	p := newProject(t, false)
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	if err := os.WriteFile(filepath.Join(p.dir, "old.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	req := func() string {
		return data(t, impl.Must(t, "request", "delete-file", "old.txt", "--reason", "nobody reads it", "--json"))["id"].(string)
	}
	chat := newChatter(t, p.dir, p.clock)
	id := req()
	chat.want("/agentready-approve", id, "old.txt")
	answer, note := chat.say("/agentready-deny " + id + " I still read it")
	if !strings.Contains(answer, id+" denied") || !strings.Contains(note, "I still read it") {
		t.Fatalf("%q %q", answer, note)
	}
	id = req()
	chat.want("approve "+id, "type the same command again")
	if answer, _ = chat.say("approve " + id); !strings.Contains(answer, id+" approved") {
		t.Fatalf("%q", answer)
	}

	chat.want("/agentready-answer", "No question waits")
	impl.Must(t, "interview", "ask", "--topic", "money", "Are refunds allowed after 30 days?")
	chat.want("/agentready-status", "Are refunds allowed after 30 days?", "/agentready-answer 1")
	chat.want("/agentready-answer 1", "Nothing changed", "Are refunds allowed")
	chat.want("/agentready-answer 7 no", "Nothing changed")
	chat.extra = map[string]any{"agent_id": "a1"}
	chat.want("/agentready-answer 1 yes, always", "only from a person")
	chat.extra = nil
	answer, note = chat.say("/agentready-answer 1 no,\nonly store credit")
	if !strings.Contains(answer, "Answered question 1") || !strings.Contains(note, "no, only store credit") {
		t.Fatalf("%q %q", answer, note)
	}
	chat.want("/agentready-answer", "No question waits")
}

// TestChatNeverGrantsAMandate: a plan approval that lets the engine approve work, and one that loosens the policy, stay
// at the terminal even with the prompt-hook channel on.
func TestChatNeverGrantsAMandate(t *testing.T) {
	p, impl, apr := lazyPlanApproval(t)
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	chat := newChatter(t, p.dir, p.clock)
	for i := 0; i < 2; i++ {
		chat.want("/agentready-approve "+apr, "Mandate", "Nothing changed", "granted at a terminal")
	}
	if v := data(t, p.r.Must(t, "mandate", "show", "--json")); v["status"] != "none" {
		t.Fatalf("granted from the chat: %v", v)
	}
	// Turning the plan down grants nothing, so the chat may.
	chat.want("/agentready-deny "+apr+" the export is missing", apr+" denied")
	setConfig(t, p.dir, "network: ask", "network: allow")
	rq := data(t, impl.Must(t, "request", "policy", "--reason", "faster", "--json"))["id"].(string)
	for i := 0; i < 2; i++ {
		chat.want("/agentready-approve "+rq, "Nothing changed", "a person confirms at a terminal")
	}
	if s := data(t, p.r.Must(t, "approval", "show", rq, "--json"))["effective"]; s != "pending" {
		t.Fatalf("policy decided from the chat: %v", s)
	}
}

// TestMandateGrantForAnApprovedPlan: a plan approved before Lazy mode was on gets its mandate from the person at the
// terminal; an agent cannot grant it, and without Lazy mode or an approved plan there is nothing to grant.
func TestMandateGrantForAnApprovedPlan(t *testing.T) {
	p, _, apr := planApproval(t)
	h := &testkit.Runner{Dir: p.dir, Clock: p.clock}
	if res := h.RunHuman("mandate", "grant"); res.Code == 0 || !strings.Contains(res.Stderr, "Lazy mode is off") {
		t.Fatalf("without Lazy mode: %d %s", res.Code, res.Stderr)
	}
	switchLazyOn(t, p.dir, p.clock)
	if res := h.RunHuman("mandate", "grant"); res.Code == 0 || !strings.Contains(res.Stderr, "no revision of it is approved yet") {
		t.Fatalf("without an approved plan: %d %s", res.Code, res.Stderr)
	}
	if res := h.RunHuman("lazy", "off"); res.Code != 0 {
		t.Fatal(res.Stderr)
	}
	if res := h.RunHuman("approve", apr); res.Code != 0 {
		t.Fatalf("approve: %s", res.Stderr)
	}
	newChatter(t, p.dir, p.clock).want("/agentready-lazy on", "approved without a mandate", "agentready mandate grant --plan "+p.plan)
	agent := &testkit.Runner{Dir: p.dir, Clock: p.clock, TTY: true, Env: map[string]string{"AGENTREADY_AGENT": "claude-code"}}
	if c, _ := errOf(t, agent.Run("mandate", "grant", "--json")); c != "AR-E0401" {
		t.Fatalf("an agent granted a mandate: %s", c)
	}
	res := h.RunHuman("mandate", "grant")
	if res.Code != 0 || !strings.Contains(res.Stderr, "Grant the Lazy mode mandate for "+p.plan) || !strings.Contains(res.Stderr, "T0 to T1") {
		t.Fatalf("grant: %d %s", res.Code, res.Stderr)
	}
	v := data(t, p.r.Must(t, "mandate", "show", "--json"))
	if v["status"] != "active" || v["channel"] != "tty" {
		t.Fatalf("%v", v)
	}
	if res := h.RunHuman("mandate", "grant"); res.Code == 0 {
		t.Fatal("granted twice")
	}
	p.r.Must(t, "log", "verify")
}

// TestLazyOffApprovesNoLoosening: a setting somebody loosened in config.yaml without an approval is not approved along
// with the person's 'off' in the chat; at the terminal it is on the card they confirm.
func TestLazyOffApprovesNoLoosening(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	chat := newChatter(t, dir, clock)
	chat.want("/agentready-lazy on", "Lazy mode is on")
	setConfig(t, dir, "network: ask", "network: allow", "auto_tier: T1", "auto_tier: T2")
	before := vaultFile(t, dir, "config.yaml")
	chat.want("/agentready-lazy off", "Nothing changed", "in a way nobody approved yet", "guard.network", "agentready lazy off")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("changed:\n%s", diffLines(before, got))
	}
	r := &testkit.Runner{Dir: dir, Clock: clock}
	if c, _ := errOf(t, r.Run("new", "adr", "--title", "y", "--json")); c != "AR-E0930" {
		t.Fatalf("the loosening was approved: %s", c)
	}
	if res := r.RunHuman("lazy", "off"); res.Code != 0 || !strings.Contains(res.Stderr, "guard.network changes from ask to allow") {
		t.Fatalf("the terminal shows it: %d %s", res.Code, res.Stderr)
	}
}

// TestLazyOnAdoptsThePolicyOfANewProject: in a project with no approved policy yet the switch is the first change, so
// what comes after it is measured against it.
func TestLazyOnAdoptsThePolicyOfANewProject(t *testing.T) {
	dir, clock := chatProject(t)
	newChatter(t, dir, clock).want("/agentready-lazy on", "Lazy mode is on")
	setConfig(t, dir, "network: ask", "network: allow")
	if c, _ := errOf(t, (&testkit.Runner{Dir: dir, Clock: clock}).Run("new", "adr", "--title", "y", "--json")); c != "AR-E0930" {
		t.Fatalf("an agent's change was adopted as the policy: %q", c)
	}
}

// TestLazySwitchesRestoreAcrossAnAgentsOffAndUndo: the settings of before the first switch come back, also when an agent
// switched Lazy mode off in between, and after an undo.
func TestLazySwitchesRestoreAcrossAnAgentsOffAndUndo(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	before := vaultFile(t, dir, "config.yaml")
	chat := newChatter(t, dir, clock)
	agent := newChatter(t, dir, clock)
	agent.extra = map[string]any{"agent_id": "a1"}
	chat.want("/agentready-lazy on", "Lazy mode is on")
	agent.want("/agentready-lazy off", "stays block")
	chat.want("/agentready-lazy on", "Lazy mode is on")
	chat.want("/agentready-lazy off", "Lazy mode is off")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("after an agent's off:\n%s", diffLines(before, got))
	}
	person := &testkit.Runner{Dir: dir, Clock: clock}
	if res := person.RunHuman("undo"); res.Code != 0 || !strings.Contains(res.Stdout+res.Stderr, "profile") || lazyState(t, dir)["on"] != true {
		t.Fatalf("undo of a switch off: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	person.Must(t, "new", "adr", "--title", "work goes on under what the person confirmed")
	chat.want("/agentready-lazy off", "Lazy mode is off")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("after an undo:\n%s", diffLines(before, got))
	}
}

// TestChatSwitchThatCannotBeRecordedChangesNothing: with an approval key that cannot be used, the settings stay as they
// are, and the same command works once the key is right.
func TestChatSwitchThatCannotBeRecordedChangesNothing(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("file modes")
	}
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	switchLazyOn(t, dir, clock) // makes the key
	if res := (&testkit.Runner{Dir: dir, Clock: clock}).RunHuman("lazy", "off"); res.Code != 0 {
		t.Fatal(res.Stderr)
	}
	var keys []string
	_ = filepath.WalkDir(os.Getenv("AGENTREADY_HOME"), func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() && strings.Contains(filepath.Base(p), "key") {
			keys = append(keys, p)
		}
		return nil
	})
	if len(keys) == 0 {
		t.Fatal("no approval key")
	}
	before := vaultFile(t, dir, "config.yaml")
	for _, k := range keys {
		_ = os.Chmod(k, 0o644)
	}
	chat := newChatter(t, dir, clock)
	chat.want("/agentready-lazy on", "Nothing changed", "key")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("half a switch:\n%s", diffLines(before, got))
	}
	for _, k := range keys {
		_ = os.Chmod(k, 0o600)
	}
	chat.want("/agentready-lazy on", "Lazy mode is on")
}

// TestChatKeepsSecretsOutOfItsRecords: a secret in the person's words is not kept, long words are cut, and the command
// goes through.
func TestChatKeepsSecretsOutOfItsRecords(t *testing.T) {
	p := newProject(t, false)
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	token := "ghp_" + strings.Repeat("aB3dE6gH9k", 4)[:36]
	testkit.WriteFile(t, p.dir, "a.txt", "a\n")
	testkit.WriteFile(t, p.dir, "b.txt", "b\n")
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	id := data(t, impl.Must(t, "request", "delete-file", "a.txt", "--reason", "x", "--json"))["id"].(string)
	chat := newChatter(t, p.dir, p.clock)
	answer, note := chat.say("/agentready-deny " + id + " it prints " + token)
	if !strings.Contains(answer, id+" denied") || !strings.Contains(note, "redacted") || strings.Contains(answer+note, token) {
		t.Fatalf("%q %q", answer, note)
	}
	if got := chat.want("/agentready-stop it prints "+token+" "+strings.Repeat("long ", 50_000), "All work is stopped: it prints"); len(got) > 1000 || strings.Contains(got, token) {
		t.Fatalf("%d bytes", len(got))
	}
	if stop := vaultFile(t, p.dir, "state/STOP"); strings.Contains(stop, token) {
		t.Fatal("the secret is in state/STOP")
	}
	if res := (&testkit.Runner{Dir: p.dir, Clock: p.clock}).RunHuman("stop", "--clear"); res.Code != 0 {
		t.Fatal(res.Stderr)
	}
	impl.Must(t, "new", "adr", "--title", "work goes on")
}

// TestChatAnswersWhenTheProjectDoesNotOpen: a broken config.yaml is said, not answered with silence.
func TestChatAnswersWhenTheProjectDoesNotOpen(t *testing.T) {
	dir, clock := chatProject(t)
	writeVault(t, dir, "config.yaml", "profile: [\n")
	chat := newChatter(t, dir, clock)
	chat.want("/agentready-lazy on", "could not open this project", "In your own terminal: agentready lazy on")
	if a, n := chat.say("hello"); a+n != "" {
		t.Fatalf("an ordinary message: %s%s", a, n)
	}
}

// TestAForgedCardEntryShowsTheCard: only an entry AgentReady sealed itself spares the card.
func TestAForgedCardEntryShowsTheCard(t *testing.T) {
	p := newProject(t, false)
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	testkit.WriteFile(t, p.dir, "a.txt", "a\n")
	testkit.WriteFile(t, p.dir, "b.txt", "b\n")
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	id := data(t, impl.Must(t, "request", "delete-file", "a.txt", "--reason", "x", "--json"))["id"].(string)
	chat := newChatter(t, p.dir, p.clock)
	chat.want("/agentready-approve "+id, "type the same command again")
	cards := vaultFile(t, p.dir, "tmp/chat-cards.json")
	id2 := data(t, impl.Must(t, "request", "delete-file", "b.txt", "--reason", "x", "--json"))["id"].(string)
	writeVault(t, p.dir, "tmp/chat-cards.json", strings.Replace(cards, id, id2, 1))
	chat.want("/agentready-approve "+id2, "type the same command again")
}

// TestCopilotApprovesAtTheTerminal: Copilot's agent passes the answer on, so the card could be another one.
func TestCopilotApprovesAtTheTerminal(t *testing.T) {
	p := newProject(t, false)
	setConfig(t, p.dir, "- tty\n", "- tty\n        - prompt-hook\n")
	testkit.AcceptPolicy(t, p.dir, p.clock)
	testkit.WriteFile(t, p.dir, "a.txt", "a\n")
	testkit.WriteFile(t, p.dir, "b.txt", "b\n")
	impl := &testkit.Runner{Dir: p.dir, Clock: p.clock, Env: map[string]string{"AGENTREADY_SESSION": p.session(t)}}
	id := data(t, impl.Must(t, "request", "delete-file", "a.txt", "--reason", "x", "--json"))["id"].(string)
	r := &testkit.Runner{Dir: p.dir, Clock: p.clock, Input: `{"prompt":"/agentready-approve ` + id + `"}`}
	for i := 0; i < 2; i++ {
		if out := r.Must(t, "hook", "agent", "--tool", "copilot", "--event", "user-prompt").Stdout; !strings.Contains(out, "decided in your own terminal: agentready approve "+id) {
			t.Fatalf("%s", out)
		}
	}
	if s := data(t, p.r.Must(t, "approval", "show", id, "--json"))["effective"]; s != "pending" {
		t.Fatalf("%v", s)
	}
}

// TestAnAgentsLazyOffKeepsThePhaseChecks: an agent that switches Lazy mode off does not get rid of the production bar,
// the phase card still names the merges nobody looked at, and the phase finishes on its integration branch.
func TestAnAgentsLazyOffKeepsThePhaseChecks(t *testing.T) {
	q := lazyReviewProject(t, map[string]string{"reviewers_t2": "1", "mutation_min": "0"}, true)
	q.passReview(t)
	q.impl.Must(t, "merge", q.feat)
	if out := q.impl.Must(t, "lazy", "off").Stdout; !strings.Contains(out, "Lazy mode is off") {
		t.Fatalf("%s", out)
	}
	setTop(t, q.dir, "gate_profiles", "gate_profiles:\n    task: [unit]\n    feature: [unit]\n    phase: [unit]")
	ib := "integration/" + strings.ToLower(q.plan) + "-phase-01"
	testkit.Git(t, q.dir, "switch", "-q", ib)
	q.impl.Must(t, "verify", "--profile", "phase")
	phase := "AR-PHASE-0001"
	for i := 1; i <= 4; i++ {
		q.impl.Must(t, "evidence", "add", "--exit", phase+"#"+strconv.Itoa(i), "--note", "checked")
	}
	if res := q.impl.Run("phase", "close", phase); res.Code == 0 || !strings.Contains(res.Stdout+res.Stderr, "production bar") {
		t.Fatalf("the production bar is gone: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	q.impl.Must(t, "production", "answers", "--accounts", "no", "--personal-data", "no", "--payments", "no", "--public", "no",
		"--multi-tenant", "no", "--uploads", "no")
	for _, it := range []string{"PB-CI", "PB-CLI", "PB-DEPS", "PB-DOCS", "PB-SECRETS"} {
		q.impl.Must(t, "production", "evidence", it, "--note", "trial evidence")
	}
	res := q.impl.Run("phase", "close", phase)
	apr := regexp.MustCompile(`AR-APR-\d+`).FindString(res.Stdout + res.Stderr)
	if apr == "" {
		t.Fatalf("no phase gate: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	card := q.human().RunHuman("approve", apr)
	if card.Code != 0 || !strings.Contains(card.Stdout+card.Stderr, "approved under the mandate, not looked at yet: "+q.feat) {
		t.Fatalf("the phase card: %d %s%s", card.Code, card.Stdout, card.Stderr)
	}
	q.impl.Must(t, "phase", "close", phase)
	if code, out := gitTry(t, q.dir, "merge-base", "--is-ancestor", ib, "main"); code != 0 {
		t.Fatalf("the phase did not reach main: %s", out)
	}
	if out := q.r.Must(t, "lazy", "report").Stdout; !strings.Contains(out, "Nothing was merged for you since your last look") {
		t.Fatalf("the card was the look:\n%s", out)
	}
}

// TestStatusNamesASwitchThatWasNotThePersons: after somebody else switched Lazy mode off, status says what still counts,
// and a later switch on ends that.
func TestStatusNamesASwitchThatWasNotThePersons(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	chat := newChatter(t, dir, clock)
	agent := newChatter(t, dir, clock)
	agent.extra = map[string]any{"agent_id": "a1"}
	chat.want("/agentready-lazy on", "Lazy mode is on")
	agent.want("/agentready-lazy off", "Lazy mode is off")
	chat.want("/agentready-lazy", "Somebody else than you switched it off", "scope.enforcement", "Approvals follow your profile")
	st := lazyState(t, dir)
	if kept := st["kept"].([]any); st["held"] != true || len(kept) != 3 {
		t.Fatalf("status: %v", st)
	}
	// Named by hand and completed: nothing is held back any more.
	setConfig(t, dir, "profile: guarded", "profile: lazy")
	switchLazyOn(t, dir, clock)
	if st := lazyState(t, dir); st["on"] != true || st["held"] != false || len(st["kept"].([]any)) != 0 {
		t.Fatalf("on again: %v", st)
	}
	chat.want("/agentready-lazy off", "Lazy mode is off")
	if got := chat.want("/agentready-lazy", "Lazy mode off"); strings.Contains(got, "Somebody else") {
		t.Fatalf("the person's own off:\n%s", got)
	}
}

// TestLazyModeAfterAnApprovedPolicy: what a person approved at the terminal counts at once, not from the next change on.
func TestLazyModeAfterAnApprovedPolicy(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	setConfig(t, dir, "network: ask", "network: allow")
	chat := newChatter(t, dir, clock)
	chat.want("/agentready-lazy on", "Nothing changed", "nobody approved")
	testkit.AcceptPolicy(t, dir, clock)
	chat.want("/agentready-lazy on", "Lazy mode is on")
	if text := vaultFile(t, dir, "config.yaml"); !strings.Contains(text, "network: allow") {
		t.Fatalf("the approved setting is gone:\n%s", text)
	}
}

// TestASaveThatIsNotRecordedIsTakenBack: when the vault cannot record a switch, config.yaml is as it was, and everything
// goes on once the cause is gone.
func TestASaveThatIsNotRecordedIsTakenBack(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	before := vaultFile(t, dir, "config.yaml")
	chat := newChatter(t, dir, clock)
	lock := filepath.Join(dir, ".agentready", ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := chat.say("/agentready-lazy on"); strings.Contains(got, "Lazy mode is on") {
		t.Fatalf("a switch that was not recorded: %s", got)
	}
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("half a switch:\n%s", diffLines(before, got))
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	(&testkit.Runner{Dir: dir, Clock: clock}).Must(t, "new", "adr", "--title", "x")
	chat.want("/agentready-lazy on", "Lazy mode is on")
	chat.want("/agentready-lazy off", "Lazy mode is off")
	if got := vaultFile(t, dir, "config.yaml"); got != before {
		t.Fatalf("after the switch:\n%s", diffLines(before, got))
	}
}

// TestASaveNeverWritesOverAnEditMadeMeanwhile: config.yaml changed while the person typed the code, so the switch is
// refused and the edit stays.
func TestASaveNeverWritesOverAnEditMadeMeanwhile(t *testing.T) {
	dir, clock := chatProject(t)
	adopt(t, dir, clock)
	person := &testkit.Runner{Dir: dir, Clock: clock, OnCode: func() { setConfig(t, dir, "task_attempts: 3", "task_attempts: 2") }}
	res := person.RunHuman("lazy", "on")
	if res.Code == 0 || !strings.Contains(res.Stderr, "AR-E1206") {
		t.Fatalf("lazy on: %d %s%s", res.Code, res.Stdout, res.Stderr)
	}
	if text := vaultFile(t, dir, "config.yaml"); !strings.Contains(text, "task_attempts: 2") || !strings.Contains(text, "profile: guarded") {
		t.Fatalf("the edit is gone:\n%s", text)
	}
	person.OnCode = nil
	if res := person.RunHuman("lazy", "on"); res.Code != 0 || lazyState(t, dir)["on"] != true {
		t.Fatalf("once more: %d %s", res.Code, res.Stderr)
	}
}
