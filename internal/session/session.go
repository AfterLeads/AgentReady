package session

import (
	"encoding/json"
	"os/user"
	"path/filepath"
	"sort"

	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// The codes of the catalog this package names.
const (
	codeLiveSession  = "AR-E7001"
	codeNothingToEnd = "AR-E9004"
	codeNoSession    = "AR-E9003"
)

// MainWorktree is the worktree the engine knows until worktrees arrive: the main one (02 §7).
const MainWorktree = "main"

// Roles are the roles an agent can take (05 §6).
var Roles = []string{"implementer", "reviewer", "explorer"}

// ValidRole reports whether role is one an agent can take.
func ValidRole(role string) bool {
	for _, known := range Roles {
		if known == role {
			return true
		}
	}
	return false
}

// Vault is what the session operations work on.
type Vault struct {
	Dir        string     // the vault
	ProjectDir string     // where the transitions happen: the git position of the events
	Clock      core.Clock // none given: the system clock
}

func (v Vault) clock() core.Clock {
	if v.Clock != nil {
		return v.Clock
	}
	return core.SystemClock{}
}

func (v Vault) store() eventlog.Store {
	return eventlog.Store{Dir: v.Dir, ProjectDir: v.ProjectDir, Clock: v.clock()}
}

// projection is the state of the vault with every reducer defined so far.
func (v Vault) projection() *state.State {
	return state.New(v.Dir, state.DefaultReducers())
}

func (v Vault) load() (state.Snapshot, error) {
	store := v.store()
	return v.projection().Load(&store)
}

// read loads the snapshot strictly in memory without writing state/state.json (02 §5), so
// lock-free read-only commands never dirty the vault or race with lock-holding writers.
func (v Vault) read() (state.Snapshot, error) {
	store := v.store()
	return v.projection().Read(&store)
}

// lock takes the vault lock for as long as the configuration says a command waits (02 §5). A
// configuration that cannot be read is refused: nothing is done on a vault whose rules are not
// known.
func (v Vault) lock() (*vault.LockHandle, error) {
	cfg, err := config.Load(filepath.Join(v.Dir, "config.yaml"))
	if err != nil {
		return nil, err
	}
	return vault.Acquire(v.Dir, cfg.Limits.LockWaitSeconds)
}

// osUser is the account the engine runs under, for the actor of an event.
func osUser() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}

// Start opens a session in a worktree (04 §3.2): tool, model and role name the agent. The
// worktree has at most one live session — a start where one is live is refused with exit 7 and
// names the holder. The start is one event, and the record and the worktree's pointer follow it.
func Start(v Vault, worktree, tool, model, role string) (state.Session, error) {
	lock, err := v.lock()
	if err != nil {
		return state.Session{}, err
	}
	defer lock.Release()
	snap, err := v.load()
	if err != nil {
		return state.Session{}, err
	}
	if live := state.ActiveSession(snap, worktree); live != "" {
		return state.Session{}, core.Fail(core.ExitConflict, codeLiveSession, "start a session",
			"the worktree "+worktree+" has the live session "+live,
			map[string]any{"session": live, "worktree": worktree})
	}
	ids, err := config.Allocate(filepath.Join(v.Dir, "state", "counters.json"), "SES", 1)
	if err != nil {
		return state.Session{}, err
	}
	s := state.Session{ID: ids[0], Tool: tool, Model: model, Role: role, Host: vault.Hostname(), Worktree: worktree}
	event := eventlog.Event{
		Type: "session.started", Key: "session.started:" + s.ID,
		Actor:   eventlog.Actor{Role: role, Session: s.ID, Tool: tool, Model: model, OsUser: osUser()},
		Subject: map[string]any{"session": s.ID},
		Data:    map[string]any{"host": s.Host, "worktree": worktree},
	}
	store := v.store()
	appended, err := store.Append(event)
	if err != nil {
		return state.Session{}, err
	}
	s.Started = appended.Ts
	if err := writeRecord(v.Dir, s); err != nil {
		return state.Session{}, err
	}
	if err := writeActive(v.Dir, worktree, s.ID); err != nil {
		return state.Session{}, err
	}
	if _, err = v.projection().Load(&store); err != nil {
		return state.Session{}, err
	}
	return s, nil
}

// End closes a session: the one id names, or the live session of the worktree. The end is one
// event with the time and the note; an end that comes again returns what was recorded with
// changed=false and writes nothing (AR-REQ-0413), preserving any newer live session in the
// worktree. Nothing live and no such session are not found.
func End(v Vault, worktree, id, note string) (state.Session, bool, error) {
	lock, err := v.lock()
	if err != nil {
		return state.Session{}, false, err
	}
	defer lock.Release()
	snap, err := v.load()
	if err != nil {
		return state.Session{}, false, err
	}
	if id == "" {
		if id = state.ActiveSession(snap, worktree); id == "" {
			return state.Session{}, false, core.Fail(core.ExitNotFound, codeNothingToEnd, "end a session",
				"the worktree "+worktree+" has no live session", map[string]any{"worktree": worktree})
		}
	}
	recorded, known := state.Sessions(snap)[id]
	if !known {
		return state.Session{}, false, core.Fail(core.ExitNotFound, codeNoSession, "end a session",
			"there is no session "+id, map[string]any{"session": id})
	}
	if recorded.Ended != "" {
		return recorded, false, nil
	}
	store := v.store()
	if _, err := store.Append(eventlog.Event{
		Type: "session.ended", Key: "session.ended:" + id,
		Actor:   eventlog.Actor{Role: recorded.Role, Session: id, Tool: recorded.Tool, Model: recorded.Model, OsUser: osUser()},
		Subject: map[string]any{"session": id},
		Data:    map[string]any{"note": note},
	}); err != nil {
		return state.Session{}, false, err
	}
	snap, err = v.projection().Load(&store)
	if err != nil {
		return state.Session{}, false, err
	}
	closed := state.Sessions(snap)[id]
	if err := writeRecord(v.Dir, closed); err != nil {
		return state.Session{}, false, err
	}
	if err := writeActive(v.Dir, closed.Worktree, state.ActiveSession(snap, closed.Worktree)); err != nil {
		return state.Session{}, false, err
	}
	return closed, true, nil
}

// Active returns the live session of a worktree, and whether it has one.
func Active(v Vault, worktree string) (state.Session, bool, error) {
	snap, err := v.read()
	if err != nil {
		return state.Session{}, false, err
	}
	id := state.ActiveSession(snap, worktree)
	if id == "" {
		return state.Session{}, false, nil
	}
	s, known := state.Sessions(snap)[id]
	return s, known, nil
}

// List returns every session of the vault, the latest started first.
func List(v Vault) ([]state.Session, error) {
	snap, err := v.read()
	if err != nil {
		return nil, err
	}
	all := []state.Session{}
	for _, s := range state.Sessions(snap) {
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Started != all[j].Started {
			return all[i].Started > all[j].Started
		}
		return all[i].ID > all[j].ID
	})
	return all, nil
}

// Show returns one session.
func Show(v Vault, id string) (state.Session, error) {
	snap, err := v.read()
	if err != nil {
		return state.Session{}, err
	}
	s, known := state.Sessions(snap)[id]
	if !known {
		return state.Session{}, core.Fail(core.ExitNotFound, codeNoSession, "show a session",
			"there is no session "+id, map[string]any{"session": id})
	}
	return s, nil
}

// Actor returns the actor of a session: what every event a command writes while the session is
// live carries (AR-REQ-0406). A session that is not in the log is not found.
func Actor(v Vault, id string) (eventlog.Actor, error) {
	snap, err := v.read()
	if err != nil {
		return eventlog.Actor{}, err
	}
	s, known := state.Sessions(snap)[id]
	if !known {
		return eventlog.Actor{}, core.Fail(core.ExitNotFound, codeNoSession, "act as a session",
			"there is no session "+id, map[string]any{"session": id})
	}
	return eventlog.Actor{Role: s.Role, Session: s.ID, Tool: s.Tool, Model: s.Model, OsUser: osUser()}, nil
}

// Acting is the session that acts for a command (AR-REQ-0406): the one the command names with
// --session, and otherwise the one live in the worktree. Nothing live and nothing named is the
// zero actor: nobody acts. A session named that is not in the log is not found.
func Acting(v Vault, worktree, id string) (eventlog.Actor, error) {
	if id == "" {
		snap, err := v.read()
		if err != nil {
			return eventlog.Actor{}, err
		}
		if id = state.ActiveSession(snap, worktree); id == "" {
			return eventlog.Actor{}, nil
		}
	}
	return Actor(v, id)
}

// Snapshot returns the state of the vault strictly in memory, for a command that reads it.
func Snapshot(v Vault) (state.Snapshot, error) { return v.read() }

// writeRecord writes the record of a session under state/sessions (03 §6).
func writeRecord(dir string, s state.Session) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWritePoint("session.record",
		filepath.Join(dir, "state", "sessions", s.ID+".json"), append(data, '\n'), 0o600)
}

// writeActive names the live session of a worktree in its pointer (02 §7), or none.
func writeActive(dir, worktree, id string) error {
	data, err := json.Marshal(map[string]string{"session": id})
	if err != nil {
		return err
	}
	folder := filepath.Join(dir, "state", "sessions", "active")
	if err := platform.MkdirAllUser(folder); err != nil {
		return err
	}
	return platform.AtomicWritePoint("session.active", filepath.Join(folder, worktree+".json"), append(data, '\n'), 0o600)
}

// Change is the critical section of a command that records something of its own (02 §5): the
// vault lock is taken, the state is loaded, the function appends its events to the store, and the
// snapshot is written after them. A failure of the function ends the change; what it appended
// before stands in the log, as every event does once it is written.
func Change(v Vault, change func(snap state.Snapshot, store *eventlog.Store) error) error {
	lock, err := v.lock()
	if err != nil {
		return err
	}
	defer lock.Release()
	store := v.store()
	snap, err := v.projection().Load(&store)
	if err != nil {
		return err
	}
	if err := change(snap, &store); err != nil {
		return err
	}
	_, err = v.projection().Load(&store)
	return err
}
