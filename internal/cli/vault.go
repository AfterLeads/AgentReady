package cli

import (
	"os"
	"path/filepath"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// The codes of the catalog the vault of a command names.
const (
	codeNoVaultFolder = "AR-E3003"
	codeVaultCommit   = "AR-E4001"
	codeVaultMissing  = "AR-E9001"
)

// opened is a vault a command works on, with the session that acts in it.
type opened struct {
	dir      string
	cfg      config.Config
	sessions session.Vault
	actor    eventlog.Actor // the session that acts; none is live and none is named: zero
}

// open resolves the vault a command works on (02 §7) and reads its configuration and the session
// that acts. It takes no lock and writes nothing: a command that only reads calls it as it is.
func (c *Context) open() (*opened, error) {
	dir, err := c.vaultDir()
	if err != nil {
		return nil, err
	}
	return c.openAt(dir)
}

// openAt is open over a vault the command found by its own rule — init makes one where the
// project keeps it.
func (c *Context) openAt(dir string) (*opened, error) {
	c.call.vault = dir
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil {
		// A configuration that is missing or unreadable is one that cannot be used.
		return nil, core.Fail(core.ExitConfigInvalid, "", "read the configuration of the vault", err.Error(), nil)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	o := &opened{dir: dir, cfg: cfg, sessions: session.Vault{Dir: dir, ProjectDir: cwd}}
	// The session that acts is the one --session names, and otherwise the one live in the
	// worktree (AR-REQ-0406).
	if o.actor, err = session.Acting(o.sessions, session.MainWorktree, c.Session); err != nil {
		return nil, err
	}
	return o, nil
}

// change is the critical section for this vault (02 §5): the vault lock is taken, the function
// sees the state as it is and appends its events through the store, and the snapshot is written
// after them. No external command runs inside.
func (o *opened) change(record func(snap state.Snapshot, store *eventlog.Store) error) error {
	return session.Change(o.sessions, record)
}

// vaultDir resolves the vault a command works on (02 §7): the one named with --vault, then the one
// the environment names, then the one of the project the working directory belongs to.
func (c *Context) vaultDir() (string, error) {
	named := c.Vault
	if named == "" {
		named = os.Getenv(brand.EnvPrefix() + "VAULT")
	}
	if named != "" {
		path, err := filepath.Abs(named)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return "", core.Fail(core.ExitNotFound, codeVaultMissing, "find the vault",
				"the folder "+named+" does not exist", map[string]any{"path": named})
		}
		if !vault.IsVault(path) {
			return "", core.Fail(core.ExitConfigInvalid, codeNoVaultFolder, "find the vault",
				"the folder "+named+" is no vault of the engine", map[string]any{"path": named})
		}
		return path, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return vault.Discover(cwd)
}

// Changed records what a state-changing command did, for the commit of the vault: it is called
// once the change is in the worklog; the vault is committed before the command hands over its
// answer.
func (c *Context) Changed(subject string) { c.call.change = subject }

// commit records the change of a state-changing command in the vault's own repository (AR-REQ-
// 0114): exactly one commit with a generated message, in the identity of the engine — unsigned
// and without hooks. It runs after the command let go of the vault lock: the critical section
// never spans an external command (02 §5).
func (c *call) commit() error {
	if c.vault == "" || c.change == "" || c.committed {
		return nil // nothing was opened, nothing changed, or it is recorded already
	}
	c.committed = true
	if err := vault.CommitAll(c.vault, "chore(vault): "+c.command+" "+c.change, nil); err != nil {
		return core.Fail(core.ExitEnvironment, codeVaultCommit, "commit the vault", err.Error(), nil)
	}
	return nil
}

// record appends one event to the worklog in the name of the session that acts: every event a
// command writes while a session is live names it (AR-REQ-0406). It is called under the vault
// lock, inside session.Change.
func (o *opened) record(e eventlog.Event) (eventlog.Event, error) {
	if e.Actor.Session == "" {
		e.Actor = o.actor
	}
	store := eventlog.Store{Dir: o.dir, ProjectDir: o.sessions.ProjectDir}
	return store.Append(e)
}
