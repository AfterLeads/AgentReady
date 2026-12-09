package cli

import (
	"os"
	"path/filepath"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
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
	o := &opened{dir: dir, cfg: cfg, sessions: session.Vault{Dir: dir, ProjectDir: projectDirOf(dir)}}
	// The session that acts is the one --session or AGENTREADY_SESSION names, and otherwise the one
	// live in the worktree (AR-REQ-0406).
	if o.actor, err = session.Acting(o.sessions, session.MainWorktree, c.Session); err != nil {
		return nil, err
	}
	return o, nil
}

// projectDirOf returns the project working directory for vaultDir: normally the vault's parent
// directory (main worktree). When cwd belongs to the same project (for instance a linked worktree)
// and does not lie inside vaultDir itself, cwd is used so git position reflects that worktree.
func projectDirOf(vaultDir string) string {
	parent := filepath.Dir(vaultDir)
	cwd, err := os.Getwd()
	if err != nil || isWithin(cwd, vaultDir) {
		return parent
	}
	if discovered, err := vault.Discover(cwd); err == nil && sameDir(discovered, vaultDir) {
		return cwd
	}
	return parent
}

// sameDir reports whether a and b refer to the same existing directory (across symlinks and
// case-insensitive file systems), falling back to resolved path equality when either does not exist.
func sameDir(a, b string) bool {
	if fiA, errA := os.Stat(a); errA == nil {
		if fiB, errB := os.Stat(b); errB == nil {
			return os.SameFile(fiA, fiB)
		}
	}
	return canonicalPath(a) == canonicalPath(b)
}

// sameVaultTarget reports whether a and b target the same vault path, even before the vault
// directory itself exists (comparing resolved parent directories and the final path segment).
func sameVaultTarget(a, b string) bool {
	if sameDir(a, b) {
		return true
	}
	return sameDir(filepath.Dir(a), filepath.Dir(b)) && filepath.Base(a) == filepath.Base(b)
}

// isWithin reports whether child is dir or lies underneath dir.
func isWithin(child, dir string) bool {
	cur := filepath.Clean(child)
	for {
		if sameDir(cur, dir) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func canonicalPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(p)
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
		if _, err := os.Stat(path); platform.Missing(err) {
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
// lock, inside session.Change, using the store passed into the change callback so Clock and
// ProjectDir are preserved.
func (o *opened) record(store *eventlog.Store, e eventlog.Event) (eventlog.Event, error) {
	if e.Actor.Session == "" {
		e.Actor = o.actor
	}
	return store.Append(e)
}
