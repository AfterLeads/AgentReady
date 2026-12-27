// Package engine ties the vault, the configuration, the worklog and the snapshot together. Every state change goes
// through Mutate: take the vault lock, catch the snapshot up with the log, run the change, append its events, apply
// them, write the snapshot and release the lock.
package engine

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"os"
	"path/filepath"
	"time"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/vault"
)

// Env is what the process gives the engine.
type Env struct {
	Cwd     string
	Vault   string // --vault or AGENTREADY_VAULT
	Session string // --session or AGENTREADY_SESSION
	Getenv  func(string) string
	Clock   core.Clock
	Random  core.Random
}

// Engine is an opened project.
type Engine struct {
	Env   Env
	V     *vault.Vault
	Cfg   config.Config
	Log   eventlog.Log
	State *state.Snapshot
	Repo  gitx.Repo // the product repository (main working tree)
	Work  gitx.Repo // the working tree the command runs in
	// Human is set by the human channel once it has proved a human at the terminal: the decision is the human's,
	// not the session's that happens to be live in this worktree.
	Human bool
	// PolicyExempt skips the policy check for the commands that must work while config.yaml is weaker
	// than the approved policy: filing and deciding the policy request, stop, and repair.
	PolicyExempt bool
	// policyNext, when set, is the configuration the running change puts in place of config.yaml: the policy check
	// judges it rather than the current file, so undoing a weakening is not refused for the weakening it removes.
	policyNext *config.Config
	// cfgSHA is the SHA-256 of the config.yaml that Cfg was read from, so that a change that a person confirmed for that
	// file is not written over another one.
	cfgSHA string
	// lazySwitch is true while LazyOn or LazyOff files and decides the policy change of the switch itself.
	lazySwitch bool
	// lockSeconds, when set, is how long this engine waits for the vault lock instead of limits.lock_wait_seconds. A hook
	// sets it here and never in Cfg, which a settings change writes back to config.yaml.
	lockSeconds int
	// InHook marks an engine that a git hook opened. A hook decides nothing by the clock except its own tokens: it
	// leaves time-based expiry to the next command, whose clock is the project's (tests use a simulated one).
	InHook bool
	// DryRun makes an agent hook decide without recording anything (adapter status and doctor probe with it).
	DryRun bool
	// ConfigProblem is set by OpenSettings when config.yaml does not parse or validate: Cfg then holds the defaults
	// and the settings page offers to write a good file in its place.
	ConfigProblem error

	remotes remoteState // what this command learned about the trusted remotes (remotes.go)

	itemsMemo   *items.Set // the items read by this command, while itemsMemoFP is current (LoadItems)
	itemsMemoFP string
}

// Open opens the vault of the working directory, reads the configuration and loads the snapshot (read-only: a stale
// snapshot is caught up in memory, never written).
func Open(env Env) (*Engine, error) { return open(env, false) }

// OpenSettings opens the engine like Open, but a config.yaml that does not parse or validate is not an error: Cfg
// starts from the defaults and ConfigProblem says what is wrong, so that the settings page can repair the file.
func OpenSettings(env Env) (*Engine, error) { return open(env, true) }

func open(env Env, tolerant bool) (*Engine, error) {
	if env.Clock == nil {
		env.Clock = core.SystemClock{}
	}
	if env.Random == nil {
		env.Random = core.SystemRandom{}
	}
	v, err := vault.Open(env.Cwd, env.Vault, env.Clock)
	if err != nil {
		return nil, err
	}
	e := &Engine{Env: env, V: v, Log: eventlog.Log{Dir: v.Path("state", "events"), Clock: env.Clock}, Repo: gitx.Repo{Dir: v.Root}}
	v.Guard = e.vaultGuard
	work, err := gitx.TopLevel(env.Cwd)
	if err != nil {
		return nil, err
	}
	if work == "" {
		work = v.Root
	}
	e.Work = gitx.Repo{Dir: work}
	if err := e.loadConfig(); err != nil {
		var ce *core.Error
		if !tolerant || !errors.As(err, &ce) || (ce.Code != "AR-E0201" && ce.Code != "AR-E0202") {
			return nil, err
		}
		e.Cfg, e.ConfigProblem = config.Defaults(), err
	}
	if err := e.loadState(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *Engine) loadConfig() error {
	b, err := os.ReadFile(e.V.Path("config.yaml"))
	if err != nil {
		return core.M("AR-E0102", "{missing}", "config.yaml")
	}
	e.cfgSHA = sha256Hex(b)
	cfg, err := config.Parse(b)
	if err != nil {
		return err
	}
	e.Cfg = cfg
	return nil
}

// loadState reads state.json and applies newer events; a snapshot that does not match the log is rebuilt.
func (e *Engine) loadState() error {
	s := state.New()
	ok, err := e.V.ReadJSON("state/state.json", s)
	if err != nil {
		ok = false
		s = state.New()
	}
	s.Normalise()
	if ok {
		fine, err := s.CatchUp(e.Log)
		if err != nil {
			return err
		}
		if fine {
			e.State = s
			return nil
		}
	}
	rebuilt, err := state.Rebuild(e.Log)
	if err != nil {
		return err
	}
	e.State = rebuilt
	return nil
}

// Tx is one state change in progress.
type Tx struct {
	e      *Engine
	events []eventlog.Event
	commit string

	refreshActive bool // a checkpoint or a handoff asks for memory/ACTIVE.md to be regenerated
}

// Engine returns the engine of the change.
func (t *Tx) Engine() *Engine { return t.e }

// Emit queues an event; it is applied to the snapshot immediately, so later steps of the change see it.
func (t *Tx) Emit(ev eventlog.Event) error {
	if ev.Actor == (eventlog.Actor{}) {
		ev.Actor = t.e.Actor()
	}
	if ev.Git == nil {
		ev.Git = t.e.GitInfo()
	}
	redactEvent(&ev)
	written, err := t.e.Log.Append(ev)
	if err != nil {
		return err
	}
	platform.Fault("event.appended")
	for _, w := range written {
		if err := t.e.State.Apply(w); err != nil {
			return core.Internal(err)
		}
		t.events = append(t.events, w)
	}
	return nil
}

// Commit asks for a vault-repository commit with the message when the change finishes.
func (t *Tx) Commit(message string) { t.commit = message }

// Events returns the events written so far.
func (t *Tx) Events() []eventlog.Event { return t.events }

// Mutate runs fn under the vault lock. The emergency stop refuses every mutation except the exempt ones.
func (e *Engine) Mutate(command string, fn func(t *Tx) error) error {
	return e.mutate(command, true, fn)
}

// MutateDuringStop is Mutate for the commands that remain allowed while work is stopped.
func (e *Engine) MutateDuringStop(command string, fn func(t *Tx) error) error {
	return e.mutate(command, false, fn)
}

// lockWait is how long a change waits for another one to finish.
func (e *Engine) lockWait() time.Duration {
	n := e.Cfg.Limits.LockWaitSeconds
	if e.lockSeconds > 0 {
		n = e.lockSeconds
	}
	return time.Duration(n) * time.Second
}

func (e *Engine) mutate(command string, honourStop bool, fn func(t *Tx) error) error {
	lock, err := e.V.Acquire("lock", command, e.lockWait())
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := e.loadState(); err != nil { // another process may have written since Open
		return err
	}
	if honourStop && e.State.Stop != nil {
		return e.StopError()
	}
	t := &Tx{e: e}
	if removed, err := e.Log.RepairTornTail(); err != nil {
		return err
	} else if removed != "" {
		if err := t.Emit(eventlog.Event{Type: "log.repaired", Data: map[string]any{"removed_bytes": len(removed)}}); err != nil {
			return err
		}
	}
	if lock.TakeOver != nil {
		if err := t.Emit(eventlog.Event{Type: "lock.takeover", Data: map[string]any{"pid": lock.TakeOver.PID, "host": lock.TakeOver.Host, "command": lock.TakeOver.Command, "since": lock.TakeOver.At}}); err != nil {
			return err
		}
	}
	ferr := e.sweepApprovals(t)
	if ferr == nil && !e.PolicyExempt {
		ferr = e.checkPolicy(t)
	}
	if ferr == nil && e.State.Mode != "" { // init records the remotes itself, once the vault exists
		ferr = e.trustOnFirstUse(t)
	}
	if ferr == nil {
		ferr = fn(t)
	}
	if ferr == nil && !e.InHook {
		e.noteProject()
	}
	if ferr == nil && t.refreshActive {
		ferr = e.writeActive() // after every event of the change, so it shows the state the change leaves
	}
	if len(t.events) > 0 {
		if err := e.SaveState(); err != nil && ferr == nil {
			ferr = err
		}
	}
	if t.commit == "" && len(t.events) > 0 {
		t.commit = command // every change is committed; the command names it when the change did not
	}
	if t.commit != "" && ferr == nil {
		if _, err := e.V.Commit(t.commit); err != nil {
			return err
		}
		platform.Fault("vault.committed")
	}
	return ferr
}

// SaveState writes the snapshot.
func (e *Engine) SaveState() error {
	if err := e.V.WriteJSON("state/state.json", e.State); err != nil {
		return err
	}
	platform.Fault("snapshot.written")
	return nil
}

// Stopped refuses while work is stopped: the worklog records a stop, or state/STOP exists without one (a stop file
// that a human or a tool wrote by hand counts too).
func (e *Engine) Stopped() error {
	if e.State.Stop != nil {
		return e.StopError()
	}
	b, rerr := os.ReadFile(e.V.Path("state", "STOP"))
	if errors.Is(rerr, fs.ErrNotExist) {
		return nil
	} else if rerr != nil {
		return core.Internal(rerr)
	}
	reason := strings.TrimSpace(string(b))
	if reason == "" {
		reason = "state/STOP exists"
	}
	at := ""
	if st, err := os.Stat(e.V.Path("state", "STOP")); err == nil {
		at = core.FormatTime(st.ModTime())
	}
	return core.M("AR-E0107", "{reason}", reason, "{by}", "a file written outside AgentReady", "{at}", at)
}

// StopError is the refusal while work is stopped.
func (e *Engine) StopError() error {
	s := e.State.Stop
	return core.M("AR-E0107", "{reason}", s.Reason, "{by}", s.By, "{at}", s.At)
}

// Actor describes who runs the command, from the session in use.
func (e *Engine) Actor() eventlog.Actor {
	a := eventlog.Actor{OSUser: platform.UserName()}
	if e.Human {
		a.Role = "human"
		return a
	}
	if id := e.SessionID(); id != "" {
		if s, ok := e.State.Sessions[id]; ok {
			a.Session, a.Role, a.Tool, a.Model = s.ID, s.Role, s.Tool, s.Model
		}
	}
	if a.Role == "" {
		if e.Env.Getenv != nil && e.Env.Getenv("AGENTREADY_AGENT") != "" {
			a.Role = "agent"
		} else {
			a.Role = "human"
		}
	}
	return a
}

// SessionID returns the session in use: --session, AGENTREADY_SESSION, or the only live session of this worktree.
func (e *Engine) SessionID() string {
	if e.Env.Session != "" {
		return e.Env.Session
	}
	// Without --session: the only live session of this worktree, or, beside read-only sessions, its one writing
	// session. A reviewer or explorer sharing the worktree always names itself.
	wt := e.WorktreeName()
	var all, writers []string
	for _, s := range e.State.LiveSessions() {
		if s.Worktree == wt {
			all = append(all, s.ID)
			if s.Role == "implementer" {
				writers = append(writers, s.ID)
			}
		}
	}
	switch {
	case len(all) == 1:
		return all[0]
	case len(writers) == 1:
		return writers[0]
	}
	return ""
}

// WorktreeName is "main" for the main working tree, otherwise the worktree folder name.
func (e *Engine) WorktreeName() string {
	if filepath.Clean(e.Work.Dir) == filepath.Clean(e.V.Root) {
		return "main"
	}
	return filepath.Base(e.Work.Dir)
}

// GitInfo returns the position of the working tree for event envelopes. Failures leave fields empty: an event is
// never refused because git could not be asked.
func (e *Engine) GitInfo() *eventlog.Git {
	g := &eventlog.Git{Worktree: e.WorktreeName()}
	if pos, err := e.Work.Position(e.ignoreVault); err == nil {
		g.Branch, g.Head, g.Dirty = pos.Branch, pos.Head, len(pos.Changes) > 0
		return g
	}
	g.Branch, _ = e.Work.Branch()
	g.Head, _ = e.Work.Head()
	if st, err := e.Work.Status(e.ignoreVault); err == nil {
		g.Dirty = len(st) > 0
	}
	return g
}

// ignoreVault skips the vault and engine-owned paths in status listings.
func (e *Engine) ignoreVault(p string) bool {
	return p == brand.VaultDir || strings.HasPrefix(p, brand.VaultDir+"/")
}

// Dirty lists the changed files of the working tree, outside the vault.
func (e *Engine) Dirty() ([]gitx.StatusEntry, error) { return e.Work.Status(e.ignoreVault) }

// Now returns the engine's clock time.
func (e *Engine) Now() time.Time { return e.Env.Clock.Now() }

// redactEvent replaces secret values in an event's subject and data before it is written (NFR-0010): the worklog is
// hash-chained and cannot be edited afterwards, so a token in a recorded command or a refusal never reaches it. Data
// with a secret is stored in its decoded JSON form, the same form a replay reads.
func redactEvent(ev *eventlog.Event) {
	for k, v := range ev.Subject {
		ev.Subject[k] = secrets.Redact(v)
	}
	if len(ev.Data) == 0 {
		return
	}
	b, err := json.Marshal(ev.Data)
	if err != nil {
		return
	}
	var decoded map[string]any
	if json.Unmarshal(b, &decoded) != nil {
		return
	}
	if r, changed := secrets.RedactValue(decoded); changed {
		ev.Data = r.(map[string]any)
	}
}
