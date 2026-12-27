package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/detect"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/vault"
)

func init() {
	Register(
		&Command{Path: "init", Summary: "Create the vault, the configuration, the hooks and the adapters",
			Help: "Sets up AgentReady in the current project. A folder without files becomes a new project with an empty root " +
				"commit; a project with commits is adopted as it is. AgentReady never commits your own files. Running init again " +
				"continues an interrupted setup and changes nothing that is already correct; when config.yaml was lost, it brings " +
				"the version back that AgentReady saved last. Your home folder, a folder such as Desktop or Documents in it and the " +
				"top of a drive are refused: a project needs a folder of its own.",
			Examples: []string{"agentready init", "agentready init --dry-run", "agentready init --mode existing --adapters claude-code"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "mode", "", "assert the expected mode: new or existing")
				c.ListFlag(fs, "adapters", "agent tools to set up (comma-separated)")
				c.BoolFlag(fs, "no-hooks", "do not install the git hooks")
				c.BoolFlag(fs, "dry-run", "show what would happen and write nothing")
			},
			Run: runInit},
		&Command{Path: "detect", Summary: "Show the project types, languages, tools and proposed gates",
			Help: "Reads file names and contents only; it never runs project code. The facts come from the signature catalog " +
				"(stacks, types and tools); the JSON lists the signatures that matched. --history adds the history analysis of an " +
				"existing project: the files changed most in the last --days days (hotspots), the last activity per top-level " +
				"directory, the commit-message style, the branch-name patterns and the merge style. It reads git and changes nothing.",
			Examples: []string{"agentready detect", "agentready detect --history --json", "agentready detect --history --days 30"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "history", "add the history analysis (hotspots, activity, conventions)")
				c.IntFlag(fs, "days", 90, "the window of the history analysis, in days")
			},
			Run: runDetect},
		&Command{Path: "status", Summary: "Show the current state, pending human items and the effective profile",
			Help: "A short orientation: what is active, what waits for a human, what is blocked and what to do next. " +
				"--line prints one short line for an agent tool's status bar (branch, active feature, items waiting for a " +
				"human, blocked work, a stop); outside a project it prints nothing and succeeds, so a status bar never shows an error.",
			Examples: []string{"agentready status", "agentready status --json", "agentready status --line"},
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "line", "print one line for a status bar") },
			Who:      WhoAny, Run: runStatus},
		&Command{Path: "doctor", Summary: "Check the environment, the vault's integrity, the hooks and the adapters",
			Help:     "Every check prints ok, warn or fail with what to do. --fix repairs what is safe to repair and deletes nothing: an interrupted last worklog line, missing vault directories, a missing or stale snapshot, the exclude entry and missing or changed hook shims. Each repaired check says (fixed), and the repairs are committed to the vault repository.",
			Examples: []string{"agentready doctor", "agentready doctor --fix"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.BoolFlag(fs, "fix", "repair what is safe to repair") },
			Run:      runDoctor},
		&Command{Path: "config get", Args: "<key>", Summary: "Print the effective value of a configuration key",
			Help:     "Keys are dotted paths such as git.push or limits.task_attempts; the value includes defaults and the profile.",
			Examples: []string{"agentready config get git.push", "agentready config get approval --json"},
			Who:      WhoAny, Run: runConfigGet},
		&Command{Path: "config validate", Summary: "Check config.yaml",
			Help:     "Reports the first problem with the key and what is allowed.",
			Examples: []string{"agentready config validate", "agentready config validate --json"},
			Who:      WhoAny, Run: runConfigValidate},
		&Command{Path: "config explain", Args: "[key]", Summary: "List every configuration key with its default and effective value",
			Help:     "Without a key every leaf key is listed; with a key prefix only the matching keys.",
			Examples: []string{"agentready config explain", "agentready config explain gates"},
			Who:      WhoAny, Run: runConfigExplain},
		&Command{Path: "session start", Summary: "Start a session and print the orientation",
			Help: "Every agent session names its tool, model and role (implementer, reviewer, explorer or tester). One live implementer " +
				"session per worktree, beside which sessions of the other roles name themselves with --session; an implementer whose lease " +
				"expired is taken over.",
			Examples: []string{"agentready session start --tool claude-code --model opus --role implementer", "agentready session start --tool opencode --model gpt --role reviewer --json"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "tool", "", "the agent tool, e.g. claude-code")
				c.StrFlag(fs, "model", "", "the model name")
				c.StrFlag(fs, "role", "", "implementer, reviewer, explorer or tester")
			},
			Run: runSessionStart},
		&Command{Path: "session end", Summary: "End the session in use",
			Help: "Takes a checkpoint of every task the session holds (with a work-in-progress snapshot of uncommitted files), " +
				"releases their leases, writes a handoff record (records/handoffs) with the feature, task, step, branch, last known " +
				"good, next step and what waits on a human, regenerates memory/ACTIVE.md, adds the session digest to " +
				"memory/history and commits the vault. The working tree is left exactly as it was.",
			Examples: []string{"agentready session end", "agentready session end --note \"tests for S2 still failing\""},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "note", "", "a note for the next session") },
			Run:   runSessionEnd},
		&Command{Path: "session usage", Summary: "Record the token usage the tool reported for the session in use",
			Help: "AgentReady cannot measure tokens itself. When a tool reports its usage, its adapter (or the agent) records " +
				"it here; the counts add up on the session and show in 'session show'. A count the tool does not report is " +
				"left out rather than estimated. It changes nothing else and works during a stop.",
			Examples: []string{"agentready session usage --input-tokens 18240 --output-tokens 2210", "agentready session usage --input-tokens 900 --source claude-code --json"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.IntFlag(fs, "input-tokens", 0, "input tokens the tool reported")
				c.IntFlag(fs, "output-tokens", 0, "output tokens the tool reported")
				c.StrFlag(fs, "source", "", "where the numbers come from, such as the tool's name")
			},
			Run: runSessionUsage},
		&Command{Path: "session list", Summary: "List sessions",
			Help:     "Live sessions first, then ended ones.",
			Examples: []string{"agentready session list", "agentready session list --json"},
			Who:      WhoAny, Run: runSessionList},
		&Command{Path: "session show", Args: "<session>", Summary: "Show one session",
			Help:     "Tool, model, role, worktree, start and end.",
			Examples: []string{"agentready session show AR-SES-0001", "agentready session show AR-SES-0001 --json"},
			Who:      WhoAny, Run: runSessionShow},
		&Command{Path: "stop", Summary: "Stop all work at once, or clear the stop (human only)",
			Help: "stop --reason sets the emergency stop: every changing command refuses until a human clears it with stop --clear " +
				"in their own terminal. Reading commands keep working.",
			Examples: []string{"agentready stop --reason \"tests delete data\"", "agentready stop --clear"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why work must stop")
				c.BoolFlag(fs, "clear", "clear the stop (human channel)")
			},
			Run: runStop},
		&Command{Path: "log show", Summary: "Show worklog events",
			Help:     "The newest events last. --type filters by event type prefix, --limit keeps the last N.",
			Examples: []string{"agentready log show --limit 20", "agentready log show --type session --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.IntFlag(fs, "limit", 50, "show at most this many events (0 = all)")
				c.StrFlag(fs, "type", "", "only events whose type starts with this")
			},
			Run: runLogShow},
		&Command{Path: "log verify", Summary: "Verify the worklog's hash chain",
			Help:     "Checks every line: valid JSON, consecutive sequence numbers, the chain of hashes. Exit 3 when anything is wrong.",
			Examples: []string{"agentready log verify", "agentready log verify --json"},
			Who:      WhoAny, Run: runLogVerify},
		&Command{Path: "migrate", Summary: "Upgrade a vault written by an older AgentReady to this engine's format",
			Help: "Commits the vault as it is and tags it backup/format-<n>-<time>, then applies each format step in order " +
				"and commits it. A vault already in this engine's format is left alone; a newer one is refused.",
			Examples: []string{"agentready migrate", "agentready migrate --json"},
			Who:      WhoAny, Mutates: true, Run: runMigrate},
		&Command{Path: "state rebuild", Summary: "Rebuild the snapshot from the worklog",
			Help: "The snapshot is a cache of the worklog, so rebuilding it loses nothing. A worklog whose hash chain is " +
				"broken is refused (exit 3) and the snapshot is kept: a human restores the worklog first.",
			Examples: []string{"agentready state rebuild", "agentready state rebuild --json"},
			Who:      WhoAny, Mutates: true, Run: runStateRebuild},
	)
}

func runInit(c *Ctx) (any, error) {
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	rep, err := engine.Init(env, engine.InitOptions{Mode: c.String("mode"), Adapters: c.List("adapters"), NoHooks: c.Bool("no-hooks"), DryRun: c.Bool("dry-run")})
	if err != nil {
		return nil, err
	}
	if rep.DryRun {
		c.Printf("Preview (nothing was written)\n")
	} else if rep.NoChanges {
		c.Printf("No changes: AgentReady is already set up here\n")
	} else if rep.Resumed {
		c.Printf("AgentReady setup continued\n")
	} else {
		c.Printf("AgentReady is set up\n")
	}
	c.Printf("  project        %s\n  vault          %s\n  mode           %s\n  protected      %s\n", rep.Root, rep.Vault, rep.Mode, rep.DefaultBranch)
	if rep.Settings != "" {
		c.Printf("  settings       %s\n", rep.Settings)
	}
	remotes := make([]string, 0, len(rep.Remotes))
	for r := range rep.Remotes {
		remotes = append(remotes, r)
	}
	sort.Strings(remotes)
	for _, r := range remotes {
		c.Printf("  trusted remote %s %s (protected branches follow it)\n", approval.Printable(r), approval.Printable(rep.Remotes[r]))
	}
	if rep.CreateRepo {
		c.Printf("  repository     %s\n", map[bool]string{true: "will be created", false: "created"}[rep.DryRun])
	}
	if rep.RootCommit {
		c.Printf("  root commit    %s\n", map[bool]string{true: "will be created (empty)", false: "created (empty)"}[rep.DryRun])
	}
	if len(rep.Detected.Types)+len(rep.Detected.Languages) > 0 {
		c.Printf("  detected       %s\n", strings.Join(append(append([]string{}, rep.Detected.Languages...), rep.Detected.Types...), ", "))
	}
	for _, g := range rep.Detected.Gates {
		c.Printf("  gate proposed  %-10s %s\n", g.ID, g.Run)
	}
	if len(rep.Writes) > 0 {
		c.Printf("Would write:\n")
		for _, w := range rep.Writes {
			c.Printf("  %s\n", w)
		}
	}
	if len(rep.Done) > 0 {
		c.Printf("  steps done     %s\n", strings.Join(rep.Done, ", "))
	}
	if len(rep.Skipped) > 0 {
		c.Printf("  steps skipped  %s\n", strings.Join(rep.Skipped, ", "))
	}
	for _, n := range rep.Notes {
		c.Printf("  note: %s\n", n)
	}
	c.Printf("Next:\n")
	for _, n := range rep.Next {
		c.Printf("  %s\n", n)
	}
	return rep, nil
}

func runDetect(c *Ctx) (any, error) {
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	root, err := gitx.TopLevel(env.Cwd)
	if err != nil {
		return nil, err
	}
	if root == "" {
		root = env.Cwd
	}
	r := detect.Detect(root)
	c.Printf("languages  %s\ntypes      %s\n", orNone(r.Languages), orNone(r.Types))
	if r.PackageManager != "" {
		c.Printf("packages   %s\n", r.PackageManager)
	}
	if r.HookManager != "" {
		c.Printf("hooks      %s\n", r.HookManager)
	}
	c.Printf("CI         %v\n", yesNo(r.CI))
	if len(r.AgentConfig) > 0 {
		c.Printf("agents     %s\n", strings.Join(r.AgentConfig, ", "))
	}
	for _, g := range r.Gates {
		c.Printf("gate       %-10s %s\n", g.ID, g.Run)
	}
	if c.Bool("history") {
		days := c.Int("days")
		if days < 1 {
			return nil, core.M("AR-E0709", "{what}", "detect --history", "{need}", "--days of 1 or more", "{why}", "the window counts whole days", "{do}", "run 'agentready detect --history --days 90'")
		}
		h, err := detect.AnalyseHistory(root, env.Clock.Now(), days)
		if err != nil {
			return nil, err
		}
		r.History = h
		c.Printf("\n%s", detect.FormatHistory(h))
	}
	return r, nil
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// StatusData is the JSON of status.
type StatusData struct {
	Project       string           `json:"project"`
	Profile       string           `json:"profile"`
	Mode          string           `json:"mode"`
	DefaultBranch string           `json:"default_branch"`
	Branch        string           `json:"branch"`
	Head          string           `json:"head"`
	LastKnownGood string           `json:"last_known_good"`
	Dirty         int              `json:"dirty"`
	Stop          *state.Stop      `json:"stop"`
	Hooks         string           `json:"hooks"`
	Sessions      []*state.Session `json:"sessions"`
	Session       string           `json:"session"`
	Pending       []string         `json:"pending"`
	Blocked       []string         `json:"blocked"`
	Active        []string         `json:"active"`
	Tasks         map[string]int   `json:"tasks"`
	Phases        []string         `json:"phases"`
	Next          string           `json:"next"`
	Warnings      []string         `json:"notes"`
}

// StatusHook lets later features add lines (active work, pending items, next step) to status.
var StatusHook []func(e *engine.Engine, d *StatusData)

func runStatus(c *Ctx) (any, error) {
	if c.Bool("line") {
		return statusBar(c), nil
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	d := buildStatus(e)
	for _, l := range statusLines(d) {
		c.Printf("%s\n", l)
	}
	return d, nil
}

// buildStatus gathers what status and the session-start orientation show.
func buildStatus(e *engine.Engine) *StatusData {
	s := e.State
	d := &StatusData{Project: e.Cfg.Project.Name, Profile: e.Cfg.Profile, Mode: s.Mode, DefaultBranch: s.DefaultBranch,
		Stop: s.Stop, Hooks: s.Hooks, Sessions: s.LiveSessions(), Session: e.SessionID(), Pending: []string{}, Blocked: []string{}, Active: []string{}, Phases: []string{}, Warnings: []string{}}
	if d.Sessions == nil {
		d.Sessions = []*state.Session{}
	}
	d.Branch, _ = e.Work.Branch()
	head, _ := e.Work.Head()
	d.Head = gitx.ShortOid(head)
	if st, err := e.Dirty(); err == nil {
		d.Dirty = len(st)
	}
	if d.Hooks == "" {
		d.Warnings = append(d.Warnings, "git hooks are not installed: agentready hooks install")
	}
	for _, ch := range e.Cfg.Approval.Channels {
		if ch == "auto" {
			d.Warnings = append(d.Warnings, "profile sandbox: approvals are granted automatically, without a human")
		}
	}
	d.Warnings = append(d.Warnings, e.MandateNotes()...)
	for _, g := range e.Cfg.Gates {
		if g.Confirm {
			d.Warnings = append(d.Warnings, "gate "+g.ID+" was proposed by detection and is not confirmed (config.yaml)")
		}
	}
	for _, h := range StatusHook {
		h(e, d)
	}
	if d.Next == "" {
		switch {
		case s.Stop != nil:
			d.Next = "wait: work is stopped; a human clears it with agentready stop --clear"
		case d.Session == "":
			d.Next = "agentready session start --tool <tool> --model <model> --role implementer"
		default:
			d.Next = "agentready next"
		}
	}
	return d
}

// StatusLine is what status --line prints.
type StatusLine struct {
	Line string `json:"line"`
}

// statusBar prints the status line; outside a project, or when the vault cannot be read, a status bar shows nothing
// and never an error.
func statusBar(c *Ctx) StatusLine {
	e, err := c.Engine()
	if err != nil {
		return StatusLine{}
	}
	l := StatusLine{Line: statusLine(buildStatus(e))}
	c.Printf("%s\n", l.Line)
	return l
}

// statusLine renders the status as one short line: product, branch, active work, then what needs attention.
func statusLine(d *StatusData) string {
	parts := []string{brand.Product}
	if d.Branch != "" {
		b := d.Branch
		if d.Dirty > 0 {
			b += fmt.Sprintf(" +%d", d.Dirty)
		}
		parts = append(parts, b)
	}
	if len(d.Active) > 0 { // the task id only; the title belongs in the full status
		parts = append(parts, strings.Fields(d.Active[0])[0])
	}
	if d.Stop != nil {
		parts = append(parts, "stopped")
	}
	if n := len(d.Pending); n > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for a human", n))
	}
	if n := len(d.Blocked); n > 0 {
		parts = append(parts, fmt.Sprintf("%d blocked", n))
	}
	return strings.Join(parts, " · ")
}

// statusLines renders the status as lines.
func statusLines(d *StatusData) []string {
	var out []string
	p := func(format string, a ...any) { out = append(out, strings.TrimSuffix(fmt.Sprintf(format, a...), "\n")) }
	plan := ""
	p("%s · profile %s · %s project%s\n", brand.Product, d.Profile, d.Mode, plan)
	branch := d.Branch
	if branch == "" {
		branch = "(detached)"
	}
	p("Branch   : %s @ %s · protected %s · dirty: %d files\n", branch, orDash(d.Head), d.DefaultBranch, d.Dirty)
	if d.LastKnownGood != "" {
		p("Verified : last known good %s\n", d.LastKnownGood)
	}
	if d.Stop != nil {
		p("STOPPED  : %s (by %s at %s)\n", d.Stop.Reason, d.Stop.By, d.Stop.At)
	}
	if len(d.Sessions) == 0 {
		p("Sessions : none\n")
	}
	for _, x := range d.Sessions {
		mark := ""
		if x.ID == d.Session {
			mark = " (in use)"
		}
		p("Session  : %s %s/%s %s in %s since %s%s\n", x.ID, x.Tool, x.Model, x.Role, x.Worktree, x.Started, mark)
	}
	if line := taskCounts(d.Tasks); line != "" {
		p("Tasks    : %s\n", line)
	}
	for _, ph := range d.Phases {
		p("Phase    : %s\n", ph)
	}
	for _, a := range d.Active {
		p("Active   : %s\n", a)
	}
	for _, x := range d.Pending {
		p("Pending  : %s\n", x)
	}
	for _, b := range d.Blocked {
		p("Blocked  : %s\n", b)
	}
	for _, w := range d.Warnings {
		p("Note     : %s\n", w)
	}
	p("Next     : %s\n", d.Next)
	p("Read     : %s/AGENTREADY.md\n", brand.VaultDir)
	return out
}

// taskCounts prints the task counts by summary status, in the order of the progress views.
func taskCounts(m map[string]int) string {
	total := 0
	var parts []string
	for _, st := range engine.TaskStatuses {
		if n := m[st]; n > 0 {
			total += n
			parts = append(parts, strconv.Itoa(n)+" "+strings.ReplaceAll(st, "_", " "))
		}
	}
	if total == 0 {
		return ""
	}
	return strconv.Itoa(total) + " (" + strings.Join(parts, ", ") + ")"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func runConfigGet(c *Ctx) (any, error) {
	key, err := c.Arg(0, "<key>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, ok := e.Cfg.Get(key)
	if !ok {
		return nil, core.M("AR-E0202", "{key}", key, "{at}", "")
	}
	b, _ := yaml.Marshal(v)
	c.Printf("%s", b)
	return map[string]any{"key": key, "value": v}, nil
}

func runConfigValidate(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	c.Printf("config.yaml is valid (profile %s, %s)\n", e.Cfg.Profile, core.Count(len(e.Cfg.Gates), "gate"))
	warning := e.LazyWarning()
	if warning != "" {
		c.Printf("Note: %s\n", warning)
	}
	return map[string]any{"valid": true, "profile": e.Cfg.Profile, "gates": len(e.Cfg.Gates), "note": warning}, nil
}

type keyInfo struct {
	Key         string `json:"key"`
	Default     any    `json:"default"`
	Effective   any    `json:"effective"`
	Description string `json:"description"`
}

func runConfigExplain(c *Ctx) (any, error) {
	prefix := ""
	if len(c.Args) > 0 {
		prefix = c.Args[0]
	}
	eff := config.Defaults()
	if e, err := c.Engine(); err == nil {
		eff = e.Cfg
	} else if ce := core.As(err); ce.Code == "AR-E0201" || ce.Code == "AR-E0202" {
		// The keys are still listed, since the refusal points here, but no value of the broken file is shown as set.
		c.Warn("AR-W0201", "config.yaml does not validate, so every value shown is the default, not the file's: "+ce.What)
	}
	def := config.Defaults()
	var out []keyInfo
	for _, k := range config.Keys() {
		if prefix != "" && k != prefix && !strings.HasPrefix(k, prefix+".") {
			continue
		}
		d, _ := def.Get(k)
		v, _ := eff.Get(k)
		desc, _ := config.Describe(k)
		out = append(out, keyInfo{Key: k, Default: d, Effective: v, Description: desc})
		mark := ""
		if fmt.Sprint(d) != fmt.Sprint(v) {
			mark = "   (set: " + compact(v) + ")"
		}
		c.Printf("%-36s %s%s\n", k, compact(d), mark)
		if desc != "" {
			c.Printf("    %s\n", desc)
		}
	}
	if len(out) == 0 {
		return nil, core.M("AR-E0202", "{key}", prefix, "{at}", "")
	}
	return out, nil
}

func compact(v any) string {
	switch v.(type) {
	case []any, map[string]any:
		j, _ := json.Marshal(v)
		return string(j)
	}
	b, _ := yaml.Marshal(v)
	s := strings.TrimSpace(string(b))
	if strings.Contains(s, "\n") {
		j, _ := json.Marshal(v)
		s = string(j)
	}
	if s == "" || s == "\"\"" {
		return `""`
	}
	return s
}

var roles = []string{"implementer", "reviewer", "explorer", "tester"}

func runSessionStart(c *Ctx) (any, error) {
	tool, err := c.Need("tool")
	if err != nil {
		return nil, err
	}
	model, err := c.Need("model")
	if err != nil {
		return nil, err
	}
	role, err := c.Need("role")
	if err != nil {
		return nil, err
	}
	if !contains(roles, role) {
		return nil, core.M("AR-E0005", "{value}", role, "{name}", "--role", "{reason}", "the role decides what the session may do", "{allowed}", strings.Join(roles, ", "))
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	var id string
	var integrity []string
	unconfirmed := e.AskAboutProtected()
	err = e.Mutate("session start", func(t *engine.Tx) error {
		wt := e.WorktreeName()
		for _, s := range e.State.LiveSessions() {
			// A worktree has one writing session. Read-only roles (reviewer, explorer) work beside it, as a subagent
			// or a separate session does, and name themselves with --session.
			if s.Worktree != wt || role != "implementer" || s.Role != "implementer" {
				continue
			}
			if engine.SessionLeaseLive(e, s) {
				return core.M("AR-E0501", "{holder}", s.ID, "{tool}", s.Tool, "{started}", s.Started)
			}
			if err := t.Emit(eventlog.Event{Type: "session.takeover", Subject: map[string]string{"session": s.ID}, Data: map[string]any{"note": "taken over: lease expired"}}); err != nil {
				return err
			}
		}
		id, err = e.V.Allocate(core.KindSES)
		if err != nil {
			return err
		}
		ev := eventlog.Event{Type: "session.started", Subject: map[string]string{"session": id},
			Actor: eventlog.Actor{Role: role, Session: id, Tool: tool, Model: model},
			Data:  map[string]any{"tool": tool, "model": model, "role": role, "worktree": wt, "host": platform.Hostname()}}
		if err := t.Emit(ev); err != nil {
			return err
		}
		// C13 over every protected branch: a violation opens an integrity escalation the orientation shows.
		escs, err := e.ScanProtected(t)
		if err != nil {
			return err
		}
		integrity = escs
		return e.V.WriteJSON("state/sessions/"+id+".json", e.State.Sessions[id])
	})
	if err != nil {
		return nil, err
	}
	e.Env.Session = id
	c.Printf("Session %s started (%s, %s, %s)\n", id, tool, model, role)
	c.Printf("Use it with --session %s or AGENTREADY_SESSION=%s\n", id, id)
	// Without --session a command picks the only live session of the worktree, or its one implementer: a reviewer
	// or explorer beside another session must name itself on every command, or it acts as the implementer.
	e.Env.Session = ""
	if e.SessionID() != id {
		c.Printf("Important: another session is live in this worktree, so pass --session %s on every agentready command of this session\n", id)
	}
	e.Env.Session = id
	c.Printf("\n")
	for _, x := range integrity {
		c.Printf("Integrity escalation %s is open: nothing starts or merges until a human decides ('agentready resume --check').\n\n", x)
	}
	for _, x := range unconfirmed {
		c.Printf("Not confirmed: %s.\nNothing starts from it or merges into it until 'agentready resume --check' passes.\n\n", approval.Printable(x))
	}
	st, err := runStatus(c)
	if err != nil {
		return nil, err
	}
	return map[string]any{"session": id, "status": st, "integrity": append([]string{}, integrity...)}, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func runSessionEnd(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	id := e.SessionID()
	if id == "" {
		return nil, core.M("AR-E0504", "{cmd}", "session end")
	}
	var handoff *engine.Handoff
	err = e.MutateDuringStop("session end", func(t *engine.Tx) error {
		s, ok := e.State.Sessions[id]
		if !ok {
			return core.M("AR-E0502", "{id}", id)
		}
		if s.Ended != "" {
			return core.M("AR-E0505", "{id}", id)
		}
		released, err := e.EndSessionWork(t, id)
		if err != nil {
			return err
		}
		for _, task := range released {
			c.Printf("Released %s (checkpoint recorded)\n", task)
		}
		h, err := e.RecordHandoff(t, id, released, c.String("note"), func(h *engine.Handoff) error {
			return t.Emit(eventlog.Event{Type: "session.ended", Subject: map[string]string{"session": id}, Data: map[string]any{"note": c.String("note"), "handoff": h.ID}})
		})
		if err != nil {
			return err
		}
		handoff = h
		c.Printf("Handoff %s written (%s)\n", h.ID, h.Path)
		t.Commit("session " + id + " ended")
		return e.V.WriteJSON("state/sessions/"+id+".json", e.State.Sessions[id])
	})
	if err != nil {
		return nil, err
	}
	c.Printf("Session %s ended\n", id)
	untriaged := e.UntriagedNotes()
	if len(untriaged) > 0 {
		var ids []string
		for _, n := range untriaged {
			ids = append(ids, n.ID)
		}
		c.Printf("The memory inbox has %d untriaged notes (%s): promote or discard them ('agentready memory candidates')\n", len(ids), joinList(ids))
		c.Warn("AR-W0610", strconv.Itoa(len(ids))+" untriaged notes in the memory inbox: "+joinList(ids))
	}
	return map[string]any{"session": e.State.Sessions[id], "handoff": handoff, "untriaged_notes": untriaged}, nil
}

func runSessionList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	list := make([]*state.Session, 0, len(e.State.Sessions))
	for _, s := range e.State.Sessions {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if (list[i].Ended == "") != (list[j].Ended == "") {
			return list[i].Ended == ""
		}
		return list[i].ID > list[j].ID
	})
	if len(list) == 0 {
		c.Printf("No sessions\n")
	}
	for _, s := range list {
		end := "live"
		if s.Ended != "" {
			end = "ended " + s.Ended
		}
		c.Printf("%s  %-12s %-10s %-12s %-10s %s\n", s.ID, s.Tool, s.Model, s.Role, s.Worktree, end)
	}
	return list, nil
}

func runSessionUsage(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	id := e.SessionID()
	if id == "" {
		return nil, core.M("AR-E0504", "{cmd}", "session usage")
	}
	in, out := c.Int("input-tokens"), c.Int("output-tokens")
	if in < 0 || out < 0 || in+out == 0 {
		return nil, core.M("AR-E0005", "{value}", fmt.Sprintf("%d and %d", in, out), "{name}", "--input-tokens and --output-tokens",
			"{reason}", "at least one count is needed and neither may be negative", "{allowed}", "whole numbers of tokens, such as --input-tokens 1200")
	}
	if err := e.RecordUsage(id, in, out, c.String("source")); err != nil {
		return nil, err
	}
	s := e.State.Sessions[id]
	c.Printf("Recorded for %s: %d input and %d output tokens (session total %d in, %d out)\n", id, in, out, s.TokensIn, s.TokensOut)
	return s, nil
}

func runSessionShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<session>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, ok := e.State.Sessions[id]
	if !ok {
		return nil, core.M("AR-E0502", "{id}", id)
	}
	c.Printf("Session  %s\nTool     %s\nModel    %s\nRole     %s\nWorktree %s\n", s.ID, s.Tool, s.Model, s.Role, s.Worktree)
	if s.Host != "" {
		c.Printf("Host     %s\n", s.Host)
	}
	c.Printf("Started  %s\n", s.Started)
	if s.Ended != "" {
		c.Printf("Ended    %s\n", s.Ended)
	}
	if s.Note != "" {
		c.Printf("Note     %s\n", s.Note)
	}
	if s.Usage > 0 {
		c.Printf("Tokens   %d in, %d out (%d reports)\n", s.TokensIn, s.TokensOut, s.Usage)
	}
	return s, nil
}

func runStop(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if c.Bool("clear") {
		if e.State.Stop == nil {
			return nil, core.M("AR-E0510")
		}
		if err := c.HumanChannel(fmt.Sprintf("Clear the emergency stop: %s (set by %s at %s)", e.State.Stop.Reason, e.State.Stop.By, e.State.Stop.At)); err != nil {
			return nil, err
		}
		err = e.MutateDuringStop("stop --clear", func(t *engine.Tx) error {
			if err := t.Emit(eventlog.Event{Type: "stop.cleared", Data: map[string]any{"channel": "tty"}}); err != nil {
				return err
			}
			t.Commit("stop cleared")
			return removeStopFile(e)
		})
		if err != nil {
			return nil, err
		}
		c.Printf("The stop is cleared; work may continue.\n")
		return map[string]any{"stopped": false}, nil
	}
	reason, err := c.Need("reason")
	if err != nil {
		return nil, err
	}
	if err = e.StopWork(reason); err != nil {
		return nil, err
	}
	c.Printf("Work is stopped: %s\nEvery changing command now refuses. A human clears the stop with: agentready stop --clear\n", reason)
	return map[string]any{"stopped": true, "reason": reason}, nil
}

func removeStopFile(e *engine.Engine) error {
	return engine.RemoveFile(e.V.Path("state", "STOP"))
}

func runLogShow(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	typ := c.String("type")
	var list []eventlog.Event
	err = e.Log.Each(func(ev eventlog.Event) error {
		if typ == "" || strings.HasPrefix(ev.Type, typ) {
			list = append(list, ev)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if n := c.Int("limit"); n > 0 && len(list) > n {
		list = list[len(list)-n:]
	}
	for _, ev := range list {
		subj := make([]string, 0, len(ev.Subject))
		for k, v := range ev.Subject {
			subj = append(subj, k+"="+v)
		}
		sort.Strings(subj)
		who := ev.Actor.Session
		if who == "" {
			who = ev.Actor.Role
		}
		c.Printf("%6d %s %-24s %-14s %s\n", ev.Seq, ev.TS, ev.Type, who, strings.Join(subj, " "))
	}
	if list == nil {
		list = []eventlog.Event{}
	}
	return list, nil
}

func runLogVerify(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.Log.Verify()
	if err != nil {
		return nil, err
	}
	if len(v.Problems) > 0 {
		for _, p := range v.Problems {
			c.Printf("event %d (%s): %s\n", p.Seq, p.File, p.Reason)
		}
		return v, core.M("AR-E1001", "{seq}", fmt.Sprint(v.Problems[0].Seq), "{reason}", v.Problems[0].Reason)
	}
	c.Printf("Worklog intact: %s in %s\n", core.Count(int(v.Events), "event"), core.Count(v.Files, "file"))
	return v, nil
}

func runMigrate(c *Ctx) (any, error) {
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	if env.Clock == nil {
		env.Clock = core.SystemClock{}
	}
	root, dir, err := vault.Locate(env.Cwd, env.Vault)
	if err != nil {
		return nil, err
	}
	if dir == "" || !platform.IsDir(dir) {
		return nil, core.M("AR-E0101", "{vault}", brand.VaultDir, "{path}", env.Cwd)
	}
	v := &vault.Vault{Root: root, Dir: dir, Clock: env.Clock}
	lock, err := v.Acquire("lock", "migrate", 10*time.Second)
	if err != nil {
		return nil, err
	}
	backup, steps, err := v.MigrateTo(vault.FormatVersion, vault.Migrations, env.Clock.Now())
	lock.Release()
	if err != nil {
		return nil, err
	}
	out := map[string]any{"format": vault.FormatVersion, "backup": backup, "steps": steps}
	if len(steps) == 0 {
		c.Printf("The vault is already in format %d; nothing to migrate\n", vault.FormatVersion)
		return out, nil
	}
	e, err := engine.Open(env)
	if err != nil {
		return nil, err
	}
	if err := e.Mutate("migrate", func(t *engine.Tx) error {
		for _, s := range steps {
			if err := t.Emit(eventlog.Event{Type: "migration.applied", Data: map[string]any{"from": s.From, "to": s.To, "name": s.Name, "backup": backup}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, s := range steps {
		c.Printf("Migrated format %d to %d: %s\n", s.From, s.To, s.Name)
	}
	c.Printf("The vault before the migration is tagged %s\n", backup)
	return out, nil
}

func runStateRebuild(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	s, err := e.RebuildState()
	if err != nil {
		return nil, err
	}
	c.Printf("Snapshot rebuilt from %s\n", core.Count(int(s.LastSeq), "event"))
	return map[string]any{"events": s.LastSeq, "hash": s.LastHash}, nil
}

func runDoctor(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	checks := e.Doctor(c.Bool("fix"))
	fails := 0
	for _, ch := range checks {
		mark := map[string]string{"ok": "ok  ", "warn": "warn", "fail": "FAIL"}[ch.Result]
		fixed := ""
		if ch.Fixed {
			fixed = " (fixed)"
		}
		c.Printf("%s  %-14s %s%s\n", mark, ch.Name, ch.Detail, fixed)
		if ch.Do != "" && ch.Result != "ok" {
			c.Printf("      %-14s do: %s\n", "", ch.Do)
		}
		if ch.Result == "fail" {
			fails++
		}
	}
	if fails > 0 {
		return checks, core.M("AR-E0601", "{n}", core.Count(fails, "failing check"))
	}
	return checks, nil
}
