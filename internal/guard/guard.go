// Package guard decides whether an agent's tool call may run: the stop sentinel, the role matrix, the
// command analyzer with the data-driven rule table for shell calls and the path guard for file calls. It is
// pure: the engine gathers the context (configuration, stop, scope, approved items) and the hook adapters translate
// the decision into each tool's format. It fails closed: unparsable input, an internal error and a timeout deny.
package guard

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// Call kinds.
const (
	KindShell = "shell"
	KindRead  = "read"
	KindWrite = "write"
	KindPatch = "patch"
	KindFetch = "fetch"
	// KindSession is a call that starts, moves or prompts another agent session; Paths are the folders it would run
	// in, none when the tool does not say.
	KindSession = "session"
	// KindSchedule is a call that schedules work to run later, unattended (OpenCode 2.x automations).
	KindSchedule = "schedule"
	KindOther    = "other"
)

// Roles.
const (
	Implementer = "implementer"
	Reviewer    = "reviewer"
	Explorer    = "explorer"
	// Tester writes acceptance tests from the specification and seals them: it may write test files only, never
	// the product, and never commits.
	Tester = "tester"
)

// Call is one normalised tool call.
type Call struct {
	Tool     string   `json:"tool,omitempty"`
	Kind     string   `json:"kind"`
	Name     string   `json:"name,omitempty"`
	Command  string   `json:"command,omitempty"`
	Dialect  Dialect  `json:"dialect,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Deletes  []string `json:"deletes,omitempty"` // files a patch deletes
	Cwd      string   `json:"cwd,omitempty"`
	Agent    Agent    `json:"agent"`
	Attested bool     `json:"attested,omitempty"` // the tool states which agent makes the call
}

// Agent is the calling agent as the tool reports it.
type Agent struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type,omitempty"`
}

// ParseCall reads a normalised call; malformed input is an error the caller turns into a denial.
func ParseCall(b []byte) (Call, error) {
	var c Call
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	switch c.Kind {
	case KindShell, KindRead, KindWrite, KindPatch, KindFetch, KindSession, KindSchedule, KindOther:
	default:
		return c, fmt.Errorf("unknown call kind %q", c.Kind)
	}
	if c.Kind == KindShell && strings.TrimSpace(c.Command) == "" {
		return c, fmt.Errorf("a shell call without a command")
	}
	return c, nil
}

// Context is what the engine knows when a call arrives.
type Context struct {
	Root              string                  // the project's main working tree (absolute)
	VaultDir          string                  // the vault directory relative to Root (".agentready")
	KeyDir            string                  // the key directory (absolute); never read or written by agents
	Home              string                  // the user's home directory (absolute), for "~" and $HOME in commands; "": unknown
	Temp              []string                // absolute directories an agent may write outside the project
	Stopped           bool                    // the stop sentinel exists
	StopReason        string                  //
	Role              string                  // the session's role when the tool does not attest the agent
	TestGlobs         []string                // the test files the tester role may write (tests.globs or the built-in patterns)
	Branch            string                  // the current branch
	ProtectedBranches []string                // resolved protected and integration branches
	UnknownCommand    string                  // guard.unknown_command: allow | ask | deny
	AllowlistOnly     bool                    // guard.allowlist_only
	Packs             []string                // guard.packs: the opt-in rule groups that apply
	Network           string                  // guard.network: allow | ask
	ProtectedPaths    []string                // guard.protected_paths (globs, project-relative)
	ScopeEnforcement  string                  // scope.enforcement: warn | block
	Scope             []string                // the active task's or feature's scope globs; empty: no scope
	Preapproved       []string                // deps.preapproved
	LookalikeProtect  []string                // deps.lookalike_protect
	LookalikeIgnore   []string                // deps.lookalike_ignore
	Approved          map[string]ApprovedItem // project-relative paths of approved specification and plan items
	AdapterFiles      []string                // project-relative paths (globs) that adapters own
	Timeout           time.Duration           // the decision budget before failing closed; 0: two seconds
	// Resolve turns a clean absolute slash path into the file system's own spelling of it (symbolic links, Windows
	// short names), so that a path and the project's root compare alike however each was written; nil: as written.
	Resolve func(string) string
}

// ApprovedItem is an approved item's file and whether a change request is open for its plan.
type ApprovedItem struct {
	Plan       string
	ChangeOpen bool
}

// Decision is the guard's answer.
type Decision struct {
	Decision    string   `json:"decision"`
	Rule        string   `json:"rule,omitempty"`
	Category    string   `json:"category,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	Alternative string   `json:"alternative,omitempty"`
	Segment     string   `json:"segment,omitempty"`
	Role        string   `json:"role,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// Text renders a decision as the one line an agent reads.
func (d Decision) Text() string {
	s := d.Reason
	if d.Segment != "" {
		s += " (" + d.Segment + ")"
	}
	if d.Rule != "" {
		s = d.Rule + ": " + s
	}
	if d.Alternative != "" {
		s += ". Instead: " + d.Alternative
	}
	return s
}

// humanPath is offered whenever the guard fails closed.
const humanPath = "a human can run the step themselves, or fix the configuration and try again"

// testFault is set by tests to provoke an internal error or a timeout.
var testFault atomic.Pointer[func()]

// Guard decides tool calls with a rule table.
type Guard struct{ Rules *Rules }

// New returns a guard over a loaded rule table.
func New(r *Rules) *Guard { return &Guard{Rules: r} }

// Decide returns the decision for a call. It never fails: a panic or a timeout yields a denial with a readable reason.
func (g *Guard) Decide(ctx *Context, call Call) Decision {
	limit := ctx.Timeout
	if limit <= 0 {
		limit = 2 * time.Second
	}
	ch := make(chan Decision, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- Decision{Decision: Deny, Rule: "GR-FAIL-INTERNAL", Category: "fail-closed",
					Reason: fmt.Sprintf("the guard failed internally (%v), so the call is denied", r), Alternative: humanPath}
			}
		}()
		if f := testFault.Load(); f != nil && *f != nil {
			(*f)()
		}
		ch <- g.decide(ctx, call)
	}()
	select {
	case d := <-ch:
		return d
	case <-time.After(limit):
		return Decision{Decision: Deny, Rule: "GR-FAIL-TIMEOUT", Category: "fail-closed",
			Reason: "the guard did not decide within " + limit.String() + ", so the call is denied", Alternative: humanPath}
	}
}

// DecideJSON decides a normalised call given as JSON; input that cannot be read is denied.
func (g *Guard) DecideJSON(ctx *Context, b []byte) Decision {
	call, err := ParseCall(b)
	if err != nil {
		return Unparsable(err)
	}
	return g.Decide(ctx, call)
}

// Unparsable is the denial for hook input that cannot be read.
func Unparsable(err error) Decision {
	return Decision{Decision: Deny, Rule: "GR-FAIL-INPUT", Category: "fail-closed",
		Reason: "the tool call could not be read (" + err.Error() + "), so it is denied", Alternative: humanPath}
}

// RoleOf maps an agent type to a role: the AgentReady role agents by name; any other attested agent, including the
// main agent (no type), is the implementer.
func RoleOf(agentType string) string {
	t := strings.ToLower(agentType)
	switch {
	case strings.HasSuffix(t, "reviewer"):
		return Reviewer
	case strings.HasSuffix(t, "explorer") || t == "explore":
		return Explorer
	case strings.HasSuffix(t, "tester"):
		return Tester
	}
	return Implementer
}

func (g *Guard) role(ctx *Context, call Call) string {
	if call.Attested {
		return RoleOf(call.Agent.Type)
	}
	return ctx.Role
}

// verdict collects decisions; the first deny wins, then the first ask, else allow.
type verdict struct {
	deny, ask *Decision
	warnings  []string
}

func (v *verdict) add(d Decision) {
	switch d.Decision {
	case Deny:
		if v.deny == nil {
			v.deny = &d
		}
	case Ask:
		if v.ask == nil {
			v.ask = &d
		}
	}
	v.warnings = append(v.warnings, d.Warnings...)
}

func (v *verdict) result(role string) Decision {
	d := Decision{Decision: Allow}
	switch {
	case v.deny != nil:
		d = *v.deny
	case v.ask != nil:
		d = *v.ask
	}
	d.Role = role
	d.Warnings = dedupe(v.warnings)
	return d
}

func dedupe(xs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func stopDenial(ctx *Context) Decision {
	reason := "work is stopped"
	if ctx.StopReason != "" {
		reason += " (" + ctx.StopReason + ")"
	}
	return Decision{Decision: Deny, Rule: "GR-STOP", Category: "stop", Reason: reason + "; only reads are allowed",
		Alternative: "relay the stop to the human and wait; only the human clears it"}
}

func (g *Guard) decide(ctx *Context, call Call) Decision {
	role := g.role(ctx, call)
	v := &verdict{}
	readOnlyRole := role == Reviewer || role == Explorer
	switch call.Kind {
	case KindRead:
		for _, p := range call.Paths {
			v.add(g.checkPath(ctx, call, role, p, opRead))
		}
	case KindWrite, KindPatch:
		if ctx.Stopped {
			return stopDenial(ctx)
		}
		if len(call.Paths)+len(call.Deletes) == 0 {
			// A file call whose file the tool's payload does not name cannot be checked.
			d := Unparsable(fmt.Errorf("the %s call names no file", call.Kind))
			d.Role = role
			return d
		}
		for _, p := range call.Deletes {
			v.add(g.checkPath(ctx, call, role, p, opDelete))
		}
		for _, p := range call.Paths {
			v.add(g.checkPath(ctx, call, role, p, opWrite))
		}
	case KindFetch:
		if ctx.Stopped {
			return stopDenial(ctx)
		}
		if ctx.Network != Allow {
			v.add(Decision{Decision: Ask, Rule: "GR-NET-FETCH", Category: "network", Reason: "the call reaches the network"})
		}
	case KindSession:
		if ctx.Stopped {
			return stopDenial(ctx)
		}
		v.add(sessionDecision(ctx, call))
	case KindSchedule:
		if ctx.Stopped {
			return stopDenial(ctx)
		}
		v.add(Decision{Decision: Ask, Rule: "GR-SCHEDULE-01", Category: "agent-bypass", Segment: call.Command,
			Reason:      "the work is scheduled to run later, unattended, and what it runs then is not checked by AgentReady's guard",
			Alternative: "do the step now in this session, or ask the human to schedule it"})
	case KindShell:
		segs, err := Analyze(call.Command, dialectOf(call))
		if err != nil {
			return Decision{Decision: Deny, Rule: "GR-FAIL-PARSE", Category: "fail-closed", Role: role,
				Reason:      "the command could not be read with confidence (unbalanced quotes, an unfinished substitution or here-document, or nesting too deep), so it is denied",
				Alternative: "write the command plainly, one step at a time; " + humanPath}
		}
		if namesKeyDir(ctx, call.Command) {
			v.add(keyDenial(call.Command))
		}
		readOnly := true
		w := walker{ctx: ctx, dir: call.Cwd, branch: ctx.Branch}
		if w.dir == "" {
			w.dir = ctx.Root
		}
		for _, s := range segs {
			c := call
			c.Cwd = w.dir
			sctx := ctx
			if w.branch != ctx.Branch {
				copied := *ctx
				copied.Branch = w.branch
				sctx = &copied
			}
			ro := g.segment(sctx, c, role, s, v)
			readOnly = readOnly && ro
			w.step(s)
		}
		if ctx.Stopped && !readOnly {
			return stopDenial(ctx)
		}
	default:
		if ctx.Stopped {
			return stopDenial(ctx)
		}
		if readOnlyRole && call.Kind == KindOther && strings.Contains(strings.ToLower(call.Name), "edit") {
			v.add(roleDenial(role, "edit files"))
		}
	}
	return v.result(role)
}

// sessionDecision judges a call that starts, moves or prompts another agent session. A session in a folder outside
// the project does not load the project's adapter, so nothing it does would pass the guard: it is denied. A session
// in the project is allowed; one the tool does not place (a prompt to an existing session) is asked about.
func sessionDecision(ctx *Context, call Call) Decision {
	if len(call.Paths) == 0 {
		return Decision{Decision: Ask, Rule: "GR-SESSION-02", Category: "agent-bypass", Segment: call.Name,
			Reason:      "the call hands work to another agent session, which may run outside this project and its guard",
			Alternative: "do the step in this session, or use a subagent"}
	}
	base := call.Cwd
	if base == "" {
		base = ctx.Root
	}
	root := ctx.abs(ctx.Root, "/")
	for _, p := range call.Paths {
		if !within(ctx.abs(p, base), root) {
			return Decision{Decision: Deny, Rule: "GR-SESSION-01", Category: "agent-bypass", Segment: p,
				Reason:      "a session in a folder outside the project runs without AgentReady's guard",
				Alternative: "work in this project; for work elsewhere, the human opens a session in that folder"}
		}
	}
	return Decision{Decision: Allow}
}

func dialectOf(c Call) Dialect {
	switch strings.ToLower(string(c.Dialect)) {
	case "powershell", "pwsh":
		return PowerShell
	case "cmd":
		return Cmd
	}
	return POSIX
}

// segment judges one segment and reports whether it is read-only.
func (g *Guard) segment(ctx *Context, call Call, role string, s Segment, v *verdict) bool {
	checks := func(name string, s Segment) bool { return g.when(ctx, name, s) }
	matched, allowed, read := false, false, false
	for _, r := range g.Rules.List {
		if r.Pack != "" && !contains(ctx.Packs, r.Pack) {
			continue
		}
		if !r.matches(s, checks) {
			continue
		}
		matched = true
		d := Decision{Decision: r.Decision, Rule: r.ID, Category: r.Category, Reason: r.Reason,
			Alternative: r.Alternative, Segment: s.Text}
		switch r.Decision {
		case Network:
			if ctx.Network == Allow {
				allowed = true
				continue
			}
			d.Decision = Ask
		case Allow:
			allowed = true
			read = read || r.hasTag("read")
			continue
		}
		if r.ID == "GR-DEP-02" {
			var texts, targets []string
			for _, l := range g.lookalikes(ctx, s) {
				texts, targets = append(texts, l.Text()), append(targets, l.Target)
			}
			d.Reason = strings.Join(texts, "; ")
			d.Alternative = strings.Replace(d.Alternative, "<target>", strings.Join(targets, ","), 1)
		}
		if r.ID == "GR-DEP-01" {
			d.Alternative = strings.Replace(d.Alternative, "<name>", strings.Join(g.newPackages(ctx, s), ","), 1)
		}
		v.add(d)
	}
	if !matched && !s.Wrapper {
		switch ctx.UnknownCommand {
		case Deny, Ask:
			v.add(Decision{Decision: ctx.UnknownCommand, Rule: "GR-UNKNOWN", Category: "unknown",
				Reason:  "the command is not in the rule table (guard.unknown_command: " + ctx.UnknownCommand + ")",
				Segment: s.Text, Alternative: "ask the human, or use a known command"})
		}
	}
	if ctx.AllowlistOnly && !allowed && !s.Wrapper {
		v.add(Decision{Decision: Deny, Rule: "GR-ALLOWLIST", Category: "allowlist",
			Reason: "guard.allowlist_only is on and no allow rule matches the command", Segment: s.Text,
			Alternative: "ask the human to run it or to add an allow rule"})
	}
	if s.Program == "agentready" {
		if d, ok := engineRole(role, s); !ok {
			v.add(d)
		}
	}
	if (role == Reviewer || role == Explorer || role == Tester) && s.Program == "git" && !read {
		v.add(roleDenial(role, "run git commands that change the repository"))
	}
	if s.Program == "git" && !read {
		if d, ok := ctx.vaultRepo(call.Cwd, s); ok {
			v.add(d)
		}
	}
	for _, p := range s.Writes {
		d := g.checkPath(ctx, call, role, p, opWrite)
		if d.Segment == "" {
			d.Segment = s.Text
		}
		v.add(d)
	}
	for _, p := range s.into {
		// Only a denial or question about the file itself counts: the scope is judged on the target as written.
		if d := g.checkPath(ctx, call, role, p, opWrite); d.Decision != Allow && d.Rule != "GR-SCOPE" {
			if d.Segment == "" {
				d.Segment = s.Text
			}
			v.add(d)
		}
	}
	for _, p := range s.Reads {
		v.add(g.checkPath(ctx, call, role, p, opRead))
	}
	if w := ctx.keyWord(call.Cwd, s); w != "" {
		d := keyDenial(w)
		d.Segment = s.Text
		v.add(d)
	}
	return read && len(s.Writes) == 0
}

func roleDenial(role, what string) Decision {
	return Decision{Decision: Deny, Rule: "GR-ROLE", Category: "role", Role: role,
		Reason:      "the " + role + " role may not " + what,
		Alternative: "hand the step to the implementer, or file it with agentready request … --reason \"<why>\""}
}

// when computes the rule table's named checks.
func (g *Guard) when(ctx *Context, name string, s Segment) bool {
	switch name {
	case "push-protected":
		pos := s.Positional()
		for _, a := range s.Args {
			if a == "--all" || a == "--branches" {
				return len(ctx.ProtectedBranches) > 0
			}
		}
		if len(pos) <= 2 {
			return ctx.Branch != "" && contains(ctx.ProtectedBranches, ctx.Branch)
		}
		for _, ref := range pos[2:] {
			dst := ref
			if i := strings.LastIndexByte(ref, ':'); i >= 0 {
				dst = ref[i+1:]
			}
			dst = strings.TrimPrefix(strings.TrimPrefix(dst, "+"), "refs/heads/")
			if dst == "HEAD" || dst == "@" {
				dst = ctx.Branch
			}
			if contains(ctx.ProtectedBranches, dst) {
				return true
			}
		}
	case "merge-protected":
		return ctx.Branch != "" && contains(ctx.ProtectedBranches, ctx.Branch)
	case "packages":
		return len(g.newPackages(ctx, s)) > 0
	case "lookalike-packages":
		return len(g.lookalikes(ctx, s)) > 0
	}
	return false
}
