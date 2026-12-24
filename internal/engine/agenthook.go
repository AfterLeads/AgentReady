package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/agenthook"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/guard"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
)

var (
	guardOnce  sync.Once
	guardRules *guard.Rules
	guardErr   error
)

// Guard returns the guard with the embedded rule table, loaded once per process.
func Guard() (*guard.Guard, error) {
	guardOnce.Do(func() {
		b, err := assets.Kit.ReadFile("rules/guard.yaml")
		if err != nil {
			guardErr = core.Internal(err)
			return
		}
		guardRules, guardErr = guard.LoadRules(b)
	})
	if guardErr != nil {
		return nil, guardErr
	}
	return guard.New(guardRules), nil
}

// HookLockWait bounds how long a hook waits for the vault lock before it gives up recording (never deciding).
const HookLockWait = 2

// observedFile collects the shell commands post-tool hooks report between checkpoints (vault tmp/, not versioned).
const observedFile = "tmp/observed.jsonl"

// maxObserved caps the commands folded into one cmd.observed event; the rest are counted.
const maxObserved = 50

// GuardContext is what the guard knows about the project when a call arrives.
func (e *Engine) GuardContext() guard.Context {
	ctx := guard.Context{
		Root:              e.V.Root,
		VaultDir:          ".agentready",
		Temp:              []string{os.TempDir()},
		ProtectedBranches: e.protectedBranches(),
		UnknownCommand:    e.Cfg.Guard.UnknownCommand,
		AllowlistOnly:     e.Cfg.Guard.AllowlistOnly,
		Packs:             e.Cfg.Guard.Packs,
		Network:           e.Cfg.Guard.Network,
		ProtectedPaths:    e.Cfg.Guard.ProtectedPaths,
		ScopeEnforcement:  e.Cfg.Scope.Enforcement,
		Preapproved:       e.Cfg.Deps.Preapproved,
		LookalikeProtect:  e.Cfg.Deps.LookalikeProtect,
		LookalikeIgnore:   e.Cfg.Deps.LookalikeIgnore,
		Approved:          map[string]guard.ApprovedItem{},
		Resolve:           func(p string) string { return filepath.ToSlash(platform.Canonical(filepath.FromSlash(p))) },
	}
	if rel, err := filepath.Rel(e.V.Root, e.V.Dir); err == nil {
		ctx.VaultDir = filepath.ToSlash(rel)
	}
	if h, err := os.UserHomeDir(); err == nil {
		ctx.Home = filepath.ToSlash(h)
	}
	if p, _ := e.KeyStatus(); p != "" {
		ctx.KeyDir = filepath.Dir(p)
	}
	if err := e.Stopped(); err != nil {
		ctx.Stopped, ctx.StopReason = true, err.Error()
	}
	if s := e.State.Sessions[e.SessionID()]; s != nil {
		ctx.Role = s.Role
	}
	ctx.TestGlobs = lazy.Rules{TestGlobs: e.Cfg.Tests.Globs}.TestPatterns()
	ctx.Branch, _ = e.Work.Branch()
	set, err := e.LoadItems()
	if err == nil {
		ctx.Scope = e.activeScope(set, ctx.Branch)
		for _, id := range sortedKeys(e.State.Plans) {
			ps := e.State.Plans[id]
			p := set.Plans[id]
			if p == nil || ps.Baseline == 0 {
				continue
			}
			open := ps.Change != "" && e.State.Changes[ps.Change] != nil && e.State.Changes[ps.Change].Open()
			for f := range plan.ManifestItems(set, p) {
				ctx.Approved[ctx.VaultDir+"/"+f] = guard.ApprovedItem{Plan: id, ChangeOpen: open}
			}
		}
	}
	if m, err := e.adapterManifest(); err == nil {
		for _, tool := range sortedKeys(m.Tools) {
			for _, f := range m.Tools[tool].Files {
				if f.Mode != ModeBlock { // a marker block lives in the user's own file, which stays theirs to edit
					ctx.AdapterFiles = append(ctx.AdapterFiles, f.Path)
				}
			}
		}
	}
	return ctx
}

// activeScope is the scope of the task leased in this worktree, else the scope of the feature of the current branch.
func (e *Engine) activeScope(set *items.Set, branch string) []string {
	wt := e.WorktreeName()
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		t := e.State.Tasks[id]
		if t.Lease == nil || t.Lease.Worktree != wt || t.Work != "active" {
			continue
		}
		if it := set.Tasks[id]; it != nil && len(it.Scope.Paths) > 0 {
			return e.withExtensions(it.Scope.Paths, t.Feature)
		}
		if f := set.Features[t.Feature]; f != nil {
			return e.withExtensions(f.Scope, f.ID)
		}
	}
	if f := set.Features[e.featureOfBranch(branch)]; f != nil {
		return e.withExtensions(f.Scope, f.ID)
	}
	return nil
}

// promptDecision matches a whole chat message that decides an approval: "approve <ID>" or "deny <ID> [note]".
var promptDecision = regexp.MustCompile(`^(approve|deny)[ \t]+(AR-APR-[0-9]+)(?:[ \t]+(\S.*))?$`)

// promptApproval records a decision the user typed as the whole of a chat message (user-prompt).
// The text inside a longer message is not a decision. It answers the context line for the agent, or "" when the
// prompt is not a decision. The channel counts only where approval.channels lists prompt-hook.
func (e *Engine) promptApproval(prompt string) (string, error) {
	m := promptDecision.FindStringSubmatch(strings.TrimSpace(prompt))
	if m == nil || strings.ContainsAny(strings.TrimSpace(prompt), "\r\n") {
		return "", nil
	}
	approve, id, note := m[1] == "approve", strings.ToUpper(m[2]), strings.TrimSpace(m[3])
	if approve && note != "" {
		return "", nil // "approve <ID>" takes nothing after the identifier
	}
	if e.DryRun {
		return "", nil
	}
	v, err := e.Decide(id, approve, note, "prompt-hook")
	if err != nil {
		return "", err
	}
	line := "AgentReady: " + id + " " + v.Effective + " by the user through the prompt hook"
	if v.Next != "" {
		line += "; next: " + v.Next
	}
	return line, nil
}

// AgentHook answers one normalised hook event. Pre-tool decides; config-change blocks a change that removes what an
// adapter installed; stop may send the stop gates' failures back as feedback; the other events record or inform and
// never block. orient renders the session-start orientation.
func (e *Engine) AgentHook(ev *agenthook.Event, orient func() string) (agenthook.Output, error) {
	if e.Cfg.Limits.LockWaitSeconds > HookLockWait {
		e.Cfg.Limits.LockWaitSeconds = HookLockWait // a hook never keeps the agent waiting on the lock
	}
	var out agenthook.Output
	switch ev.Event {
	case agenthook.PreTool:
		g, err := Guard()
		if err != nil {
			return out, err
		}
		call := *ev.Call
		if call.Kind == guard.KindShell && call.Dialect == "" {
			call.Dialect = defaultDialect()
		}
		if call.Cwd == "" {
			call.Cwd = e.Work.Dir
		}
		ctx := e.GuardContext()
		d := g.Decide(&ctx, call)
		if d.Decision != guard.Deny {
			if m := e.mcpCheck(call); m != nil {
				d = *m
			}
		}
		out.Decision = &d
		if d.Decision != guard.Allow && !e.DryRun {
			e.recordDecision(ev, &call, d)
		}
		if !e.DryRun {
			e.lazyTripwire(d.Decision == guard.Deny)
		}
	case agenthook.UserPrompt:
		e.resetStopRounds(ev)
		if ev.Prompt != nil {
			line, err := e.promptApproval(*ev.Prompt)
			if err != nil {
				out.Context = "AgentReady: " + err.Error()
			} else {
				out.Context = line
			}
		}
	case agenthook.SessionStart:
		out.Context = orient()
	case agenthook.PostTool:
		if e.DryRun {
			break
		}
		if ev.Call != nil && ev.Call.Kind == guard.KindShell && ev.Call.Command != "" {
			e.observe(ev)
		}
		e.hookCheckpoint("interval", true)
	case agenthook.Stop, agenthook.SessionEnd:
		if u := ev.Usage; u != nil && !e.DryRun && u.InputTokens >= 0 && u.OutputTokens >= 0 && u.InputTokens+u.OutputTokens > 0 {
			if id := e.SessionID(); id != "" {
				_ = e.RecordUsage(id, u.InputTokens, u.OutputTokens, ev.Tool) // best effort: a hook never fails on usage
			}
		}
		e.hookCheckpoint(ev.Event, false)
		if ev.Event == agenthook.Stop {
			out.Feedback = e.stopFeedback(ev)
		}
	case agenthook.ConfigChange:
		if d := e.configChange(ev); d != nil {
			out.Decision = d
			if !e.DryRun {
				e.recordDecision(ev, &guard.Call{Kind: "config", Paths: []string{ev.File}}, *d)
			}
		}
	case agenthook.InstructionsLoaded:
		out.Warning = e.instructionsWarning(ev)
	case agenthook.PreCompact:
		e.hookCheckpoint(ev.Event, false)
		out.Context = orient()
	}
	return out, nil
}

func defaultDialect() guard.Dialect {
	if runtime.GOOS == "windows" {
		return guard.PowerShell
	}
	return guard.POSIX
}

// recordDecision logs a denial or a question (guard.decision, deny and ask only). Recording never changes
// the decision: a busy vault only loses the record.
func (e *Engine) recordDecision(ev *agenthook.Event, call *guard.Call, d guard.Decision) {
	_ = e.MutateDuringStop("hook agent", func(t *Tx) error {
		data := map[string]any{"tool": ev.Tool, "kind": call.Kind, "decision": d.Decision, "rule": d.Rule, "category": d.Category,
			"segment": capText(d.Segment, 200), "agent": call.Agent.Type}
		subj := map[string]string{}
		if s := e.SessionID(); s != "" {
			subj["session"] = s
		}
		return t.Emit(eventlog.Event{Type: "guard.decision", Subject: subj, Data: data})
	})
}

type observed struct {
	At      string `json:"at"`
	Tool    string `json:"tool"`
	Command string `json:"command"`
	Exit    *int   `json:"exit,omitempty"`
}

// observe appends a shell command to the observation journal; checkpoints fold it into the worklog as cmd.observed
// (one event per checkpoint instead of a vault commit per command).
func (e *Engine) observe(ev *agenthook.Event) {
	b, err := json.Marshal(observed{At: e.Stamp(), Tool: ev.Tool, Command: capText(secrets.Redact(ev.Call.Command), 500), Exit: ev.Exit})
	if err != nil {
		return
	}
	_ = platform.MkdirAll(e.V.Path("tmp"))
	_ = platform.AppendSync(e.V.Path(filepath.FromSlash(observedFile)), append(b, '\n'))
}

// hookCheckpoint takes a checkpoint of the task leased in this worktree and folds in the observed commands. With
// interval it does so only when limits.checkpoint_minutes have passed since the last hook checkpoint.
func (e *Engine) hookCheckpoint(trigger string, interval bool) {
	if e.DryRun {
		return
	}
	session := e.SessionID()
	task := e.leasedTask(session)
	if task == "" {
		task = e.worktreeTask()
	}
	if task == "" {
		return
	}
	marker := e.V.Path("tmp", "hook-checkpoint-"+task)
	if interval {
		// The marker holds the time of the last hook checkpoint on the engine's clock (not the file's time).
		if b, err := os.ReadFile(marker); err == nil {
			if last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil &&
				e.Now().Sub(last) < time.Duration(e.Cfg.Limits.CheckpointMinutes)*time.Minute {
				return
			}
		}
	}
	_ = e.MutateDuringStop("hook agent", func(t *Tx) error {
		if err := e.foldObserved(t, session, task); err != nil {
			return err
		}
		if _, err := e.checkpoint(t, session, task, "hook:"+trigger, ""); err != nil {
			return err
		}
		_ = platform.MkdirAll(e.V.Path("tmp"))
		return platform.WriteFile(marker, []byte(e.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
	})
}

// worktreeTask is the one active task leased in this worktree, when no session names it.
func (e *Engine) worktreeTask() string {
	wt, found := e.WorktreeName(), ""
	for _, id := range sortedTaskIDs(e.State.Tasks) {
		if l := e.State.Tasks[id].Lease; l != nil && l.Worktree == wt {
			if found != "" {
				return ""
			}
			found = id
		}
	}
	return found
}

// foldObserved turns the observation journal into one cmd.observed event and empties it.
func (e *Engine) foldObserved(t *Tx, session, task string) error {
	p := e.V.Path(filepath.FromSlash(observedFile))
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) || len(b) == 0 {
		return nil
	}
	if err != nil {
		return core.Internal(err)
	}
	var cmds []observed
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var o observed
		if json.Unmarshal([]byte(l), &o) == nil && o.Command != "" {
			cmds = append(cmds, o)
		}
	}
	dropped := 0
	if len(cmds) > maxObserved {
		dropped = len(cmds) - maxObserved
		cmds = cmds[dropped:]
	}
	if len(cmds) > 0 {
		subj := map[string]string{"task": task}
		if session != "" {
			subj["session"] = session
		}
		list := make([]map[string]any, 0, len(cmds))
		tools := map[string]bool{}
		for _, c := range cmds {
			m := map[string]any{"at": c.At, "command": c.Command}
			if c.Exit != nil {
				m["exit_code"] = *c.Exit
			}
			list = append(list, m)
			tools[c.Tool] = true
		}
		if err := t.Emit(eventlog.Event{Type: "cmd.observed", Subject: subj,
			Data: map[string]any{"tool": strings.Join(sortedKeys(tools), ","), "commands": list, "count": len(cmds) + dropped, "dropped": dropped}}); err != nil {
			return err
		}
	}
	return platform.Remove(p)
}

func capText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
