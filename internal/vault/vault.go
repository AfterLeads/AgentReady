// Package vault finds the vault, knows its layout, serialises writers with the vault lock, allocates identifiers and
// keeps the vault's own git repository.
package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// FormatVersion is the vault layout version this engine reads and writes (state/VERSION).
const FormatVersion = 1

// Directories created by init, relative to the vault.
var Dirs = []string{
	"memory/components", "memory/integrations", "memory/history",
	"specs/requirements", "specs/design", "specs/decisions", "specs/registers",
	"plans",
	"records/reviews", "records/approvals", "records/requests", "records/handoffs",
	"state/events", "state/sessions", "state/checkpoints", "state/leases", "state/runs", "state/tokens",
	"state/backups", "state/cache",
	"views",
	"kit/skills", "kit/agents", "kit/overrides",
}

// Ignored lists what the vault repository never commits.
// views/PROGRESS.html is a page generated for reading in a browser: like the caches, it is rebuilt, never history.
var Ignored = []string{"state/lock", "state/merge.lock", "state/cache/", "state/tokens/", "worktrees/", "tmp/", "views/PROGRESS.html"}

// Known top-level entries; doctor reports anything else.
var Known = []string{".git", ".gitignore", "AGENTREADY.md", "config.yaml", "memory", "specs", "plans", "analysis", "records", "state", "views", "kit", "worktrees", "tmp"}

// Vault is an opened vault.
type Vault struct {
	Root  string // the project's main working tree
	Dir   string // the vault directory
	Clock core.Clock

	// Guard, when set, sees the staged diff of every commit (-U0) and refuses it with an error; the changes are then
	// unstaged and stay in the working files.
	Guard func(staged []byte) error
}

// Path joins vault-relative parts.
func (v *Vault) Path(parts ...string) string {
	return filepath.Join(append([]string{v.Dir}, parts...)...)
}

// Rel returns a vault-relative slash path.
func (v *Vault) Rel(p string) string {
	r, err := filepath.Rel(v.Dir, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return filepath.ToSlash(r)
}

// Locate finds the project root and vault directory for a working directory. explicit (from --vault or
// AGENTREADY_VAULT) wins. Linked worktrees share the vault of the main working tree.
func Locate(cwd, explicit string) (root, dir string, err error) {
	if explicit != "" {
		dir, err = filepath.Abs(explicit)
		if err != nil {
			return "", "", core.Internal(err)
		}
		return filepath.Dir(dir), dir, nil
	}
	top, err := gitx.TopLevel(cwd)
	if err != nil {
		return "", "", err
	}
	if top == "" {
		return "", "", nil
	}
	common, err := gitx.Repo{Dir: top}.CommonDir()
	if err != nil {
		return "", "", err
	}
	root = top
	if filepath.Base(common) == ".git" {
		root = filepath.Dir(common)
	}
	return root, filepath.Join(root, brand.VaultDir), nil
}

// Open opens an existing vault and checks its version. A missing vault is AR-E0101.
func Open(cwd, explicit string, clock core.Clock) (*Vault, error) {
	root, dir, err := Locate(cwd, explicit)
	if err != nil {
		return nil, err
	}
	if dir == "" || !platform.IsDir(dir) {
		where := cwd
		if dir != "" {
			where = root
		}
		return nil, core.M("AR-E0101", "{vault}", brand.VaultDir, "{path}", where)
	}
	v := &Vault{Root: root, Dir: dir, Clock: clock}
	if err := v.CheckVersion(); err != nil {
		return nil, err
	}
	return v, nil
}

// Version reads state/VERSION; 0 when missing.
func (v *Vault) Version() (int, error) {
	b, err := os.ReadFile(v.Path("state", "VERSION"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, core.M("AR-E0102", "{missing}", "a valid state/VERSION")
	}
	return n, nil
}

// CheckVersion refuses a vault written by a newer engine and one that needs a migration.
func (v *Vault) CheckVersion() error {
	n, err := v.Version()
	if err != nil {
		return err
	}
	switch {
	case n == 0:
		return core.M("AR-E0102", "{missing}", "state/VERSION")
	case n > FormatVersion:
		return core.M("AR-E0103", "{found}", strconv.Itoa(n), "{supported}", strconv.Itoa(FormatVersion))
	case n < FormatVersion:
		return core.M("AR-E0104", "{found}", strconv.Itoa(n), "{supported}", strconv.Itoa(FormatVersion))
	}
	return nil
}

// Write writes a vault-relative file atomically, normalising text.
func (v *Vault) Write(rel string, data []byte) error {
	p := v.Path(filepath.FromSlash(rel))
	if err := platform.MkdirAll(filepath.Dir(p)); err != nil {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	if err := platform.WriteFile(p, data, 0o644); err != nil {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	platform.Fault("file.written") // every vault file a command writes is a write point of the crash suite
	return nil
}

// WriteJSON writes indented JSON with a final newline.
func (v *Vault) WriteJSON(rel string, x any) error {
	b, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		return core.Internal(err)
	}
	return v.Write(rel, append(b, '\n'))
}

// AppendJSONL appends one JSON object as a line to a vault-relative file, with an fsync.
func (v *Vault) AppendJSONL(rel string, x any) error {
	b, err := json.Marshal(x)
	if err != nil {
		return core.Internal(err)
	}
	p := v.Path(filepath.FromSlash(rel))
	if err := platform.MkdirAll(filepath.Dir(p)); err != nil {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	if err := platform.AppendSync(p, append(b, '\n')); err != nil {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	return nil
}

// ReadJSON reads a vault-relative JSON file; ok is false when it does not exist.
func (v *Vault) ReadJSON(rel string, x any) (ok bool, err error) {
	b, err := os.ReadFile(v.Path(filepath.FromSlash(rel)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, x); err != nil {
		return false, core.M("AR-E0102", "{missing}", "valid JSON in "+rel)
	}
	return true, nil
}

// ---- lock ----

// LockInfo is the content of state/lock.
type LockInfo struct {
	PID     int    `json:"pid"`
	Host    string `json:"host"`
	At      string `json:"at"`
	Command string `json:"command"`
}

// Lock is a held vault lock.
type Lock struct {
	path     string
	TakeOver *LockInfo // the stale holder that was replaced, if any
}

// Release removes the lock file.
func (l *Lock) Release() {
	if l != nil {
		_ = platform.Remove(l.path)
	}
}

// lockRetry is how often Acquire tries again while the lock is taken or busy, and pendingTries how many tries in a
// row it treats a denied access to the lock file as a deletion in progress (about two seconds) before it reports it.
const (
	lockRetry    = 100 * time.Millisecond
	pendingTries = 20
)

// What Acquire asks of the lock file. Only Windows refuses a file that another process is closing or deleting; the
// tests stand in for that here, so that every system checks what Acquire then does.
var (
	createLock    = platform.CreateExclusive
	readLock      = os.ReadFile
	lockBusy      = platform.Busy
	lockVanishing = platform.MaybePendingDelete
)

// Acquire takes state/lock (or another lock file such as merge.lock), waiting up to wait. A lock left by a process
// that no longer runs on this host is taken over.
func (v *Vault) Acquire(name, command string, wait time.Duration) (*Lock, error) {
	path := v.Path("state", name)
	me := LockInfo{PID: platform.PID(), Host: platform.Hostname(), At: core.FormatTime(v.Clock.Now()), Command: command}
	body, _ := json.Marshal(me)
	var holder LockInfo
	var lock *Lock
	// A denied access may be a file another process is deleting (Windows refuses every open of it until the last
	// handle closes, which takes moments): it is tried again pendingTries times in a row, then reported as the write
	// failure it then is, so a real permission problem still stops the command. Tries are counted, not timed, so the
	// engine reads no clock of its own here.
	var denied error
	deniedTries := 0
	retryDenied := func(err error) bool {
		if !lockVanishing(err) {
			return false
		}
		denied = err
		deniedTries++
		return deniedTries < pendingTries
	}
	readable := func() { denied, deniedTries = nil, 0 } // the file could be read or was gone: no denial in a row
	ok, err := platform.Retry(wait, lockRetry, func() (bool, error) {
		err := createLock(path, append(body, '\n'))
		if err == nil {
			lock = &Lock{path: path}
			return true, nil
		}
		// On Windows another process that is releasing the lock (its deletion holds the file open) or reading the
		// holder keeps this open out for a moment: that is contention, so wait like for a held lock.
		if lockBusy(err) || retryDenied(err) {
			return false, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return false, core.M("AR-E0106", "{path}", path, "{reason}", err.Error())
		}
		holder = LockInfo{}
		b, rerr := readLock(path)
		if errors.Is(rerr, os.ErrNotExist) {
			readable()
			return false, nil // released meanwhile: try again
		}
		if lockBusy(rerr) || retryDenied(rerr) {
			return false, nil // being released: try again
		}
		if rerr != nil {
			return false, core.M("AR-E0106", "{path}", path, "{reason}", rerr.Error())
		}
		readable()
		_ = json.Unmarshal(b, &holder)
		if holder.Host == me.Host && holder.PID > 0 && holder.PID != me.PID && !platform.ProcessAlive(holder.PID) {
			if v.takeOver(name, path, b, append(body, '\n'), me) {
				h := holder
				lock = &Lock{path: path, TakeOver: &h}
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		if denied != nil { // the wait ended while the file was still refused: say so, not that someone holds it
			return nil, core.M("AR-E0106", "{path}", path, "{reason}", denied.Error())
		}
		who := fmt.Sprintf("process %d on %s (%s) since %s", holder.PID, holder.Host, holder.Command, holder.At)
		return nil, core.M("AR-E0105", "{holder}", who, "{seconds}", strconv.Itoa(int(wait.Seconds())))
	}
	platform.Fault("lock.acquired")
	return lock, nil
}

// takeOver replaces the lock file of a dead holder, whose content was stale, with body. Writers that find the same
// stale lock at once would otherwise each remove it and create their own, the later removal deleting the lock the
// earlier writer had just taken, and two of them would hold it: so a takeover runs only while its writer holds a
// marker file (in state/cache, which the vault repository ignores), and only when the lock still holds the very stale
// content that was judged. A marker left by a writer that died mid-takeover is removed like a stale lock.
func (v *Vault) takeOver(name, path string, stale, body []byte, me LockInfo) bool {
	marker := v.Path("state", "cache", name+".takeover")
	mine, _ := json.Marshal(me)
	if err := platform.CreateExclusive(marker, append(mine, '\n')); err != nil {
		var m LockInfo
		if mb, rerr := os.ReadFile(marker); errors.Is(err, os.ErrExist) && rerr == nil && json.Unmarshal(mb, &m) == nil &&
			m.Host == me.Host && m.PID > 0 && m.PID != me.PID && !platform.ProcessAlive(m.PID) {
			_ = platform.Remove(marker)
		}
		return false
	}
	defer func() { _ = platform.Remove(marker) }()
	cur, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(cur, stale) {
		return false // released, or already taken over by another writer
	}
	if err := platform.Remove(path); err != nil {
		return false
	}
	return platform.CreateExclusive(path, body) == nil
}

// ReadLock returns the current holder of a lock file, if any.
func (v *Vault) ReadLock(name string) (LockInfo, bool) {
	var l LockInfo
	b, err := os.ReadFile(v.Path("state", name))
	if err != nil {
		return l, false
	}
	_ = json.Unmarshal(b, &l)
	return l, true
}

// RemoveStaleLock removes a lock file left by a holder that no longer runs, but only while it still names that holder:
// another process may have taken the lock over since it was read, and its lock stays.
func (v *Vault) RemoveStaleLock(name string, stale LockInfo) error {
	if now, held := v.ReadLock(name); !held || now != stale {
		return nil
	}
	if err := platform.Remove(v.Path("state", name)); err != nil {
		return core.M("AR-E0106", "{path}", v.Path("state", name), "{reason}", err.Error())
	}
	return nil
}

// ---- counters ----

// Counters holds the next number per kind.
type Counters map[string]int

// LoadCounters reads state/counters.json.
func (v *Vault) LoadCounters() (Counters, error) {
	c := Counters{}
	if _, err := v.ReadJSON("state/counters.json", &c); err != nil {
		return nil, err
	}
	return c, nil
}

// Allocate returns the next identifier of a kind and stores the counter. The caller holds the vault lock.
func (v *Vault) Allocate(kind core.Kind) (string, error) {
	c, err := v.LoadCounters()
	if err != nil {
		return "", err
	}
	n := c[string(kind)]
	if n < 1 {
		n = 1
	}
	c[string(kind)] = n + 1
	if err := v.WriteJSON("state/counters.json", c); err != nil {
		return "", err
	}
	return core.FormatID(kind, n), nil
}

// Reserve raises counters above identifiers that are in use (items written by hand). The caller holds the lock.
func (v *Vault) Reserve(ids []string) error {
	c, err := v.LoadCounters()
	if err != nil {
		return err
	}
	changed := false
	for _, s := range ids {
		id, ok := core.ParseID(s)
		if !ok {
			continue
		}
		if c[string(id.Kind)] <= id.N {
			c[string(id.Kind)] = id.N + 1
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return v.WriteJSON("state/counters.json", c)
}

// ---- vault repository ----

// Repo is the vault's own git repository.
//
// Git looks for a repository in the folders above when it finds none, and the one above is the person's project: without
// the ceiling, a vault whose .git was lost or damaged would record its changes there, on a protected branch, together
// with whatever the person had staged.
func (v *Vault) Repo() gitx.Repo {
	return gitx.Repo{Dir: v.Dir, Extra: []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(platform.Canonical(v.Dir))}}
}

// HasHistory reports whether the vault has its repository. The error is a problem of git's with one that is there.
func (v *Vault) HasHistory() (bool, error) {
	_, err := v.Repo().Run("rev-parse", "--git-dir")
	if gitx.NoRepository(err) {
		return false, nil
	}
	return err == nil, gitx.Wrap(err)
}

// EngineArgs prefixes a git command with the engine's fixed identity and settings, so that what the engine does in the
// vault repository never depends on the user's git configuration or hooks.
func (v *Vault) EngineArgs(args ...string) []string { return v.engineArgs(args...) }

func (v *Vault) engineArgs(args ...string) []string {
	return append([]string{"-c", "user.name=" + brand.EngineName, "-c", "user.email=" + brand.EngineEmail,
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + platform.NullDevice(), "-c", "core.autocrlf=false"}, args...)
}

// InitRepo creates the vault repository when it does not exist, and puts back what git needs to know a damaged one by. The
// commits in it stay.
func (v *Vault) InitRepo() error {
	if there, err := v.HasHistory(); there || err != nil {
		return err
	}
	// HEAD only names the branch, which is always main here. A computer that lost its power leaves such files empty.
	if head := v.Path(".git", "HEAD"); platform.Exists(head) {
		if err := os.Remove(head); err != nil {
			return core.M("AR-E0106", "{path}", head, "{reason}", err.Error())
		}
	}
	_, err := v.Repo().Run(v.engineArgs("init", "-q", "-b", "main")...)
	return gitx.Wrap(err)
}

// Commit records every change of the vault in its repository. It does nothing when nothing changed.
func (v *Vault) Commit(message string) (bool, error) {
	r := v.Repo()
	if _, err := r.Run(v.engineArgs("add", "-A")...); gitx.NoRepository(err) {
		return false, core.M("AR-E0102", "{missing}", "the history in "+v.Path(".git"))
	} else if err != nil {
		return false, gitx.Wrap(err)
	}
	// The guard's diff, when there is one, also shows most changes, so the separate check for an empty change runs only
	// when that diff is empty: a change that only deletes files shows nothing in it.
	var diff []byte
	if v.Guard != nil {
		var err error
		diff, err = r.RunBytes(nil, "diff", "--cached", "-U0", "--no-color", "--no-ext-diff", "--no-renames", "--diff-filter=ACMR",
			"--src-prefix=a/", "--dst-prefix=b/")
		if err != nil {
			return false, gitx.Wrap(err)
		}
	}
	if len(diff) == 0 {
		if clean, err := r.Ok("diff", "--cached", "--quiet"); err != nil {
			return false, err
		} else if clean {
			return false, nil
		}
	}
	if v.Guard != nil {
		if gerr := v.Guard(diff); gerr != nil {
			_, _ = r.Run(v.engineArgs("reset", "-q")...)
			return false, gerr
		}
	}
	_, err := r.Run(v.engineArgs("commit", "-q", "--no-verify", "-m", message)...)
	return err == nil, gitx.Wrap(err)
}

// Tag creates an annotated tag at the vault repository's head; an existing tag at that
// head is fine. message is the tag's annotation.
func (v *Vault) Tag(name, message string) error {
	r := v.Repo()
	head, err := r.Head()
	if err != nil || head == "" {
		return err
	}
	if cur, ok, err := r.RevParse("refs/tags/" + name + "^{commit}"); err != nil {
		return err
	} else if ok && cur == head {
		return nil
	}
	if message == "" {
		message = name
	}
	_, err = r.Run(v.engineArgs("tag", "-a", "-m", message, name, head)...)
	return gitx.Wrap(err)
}

// Show returns a file of the vault repository as it was at a revision (a tag or commit).
func (v *Vault) Show(rev, rel string) ([]byte, bool, error) {
	out, err := v.Repo().RunBytes(nil, "show", rev+":"+rel)
	if err != nil {
		var ge *gitx.Error
		if errors.As(err, &ge) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return out, true, nil
}

// Diff returns the unified diff of vault paths between a revision and another revision, or the working files when
// to is empty.
func (v *Vault) Diff(from, to string, paths ...string) (string, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", from}
	if to != "" {
		args = append(args, to)
	}
	args = append(append(args, "--"), paths...)
	out, err := v.Repo().Run(args...)
	return out, gitx.Wrap(err)
}

// UnknownEntries lists top-level entries of the vault that are not part of the layout.
func (v *Vault) UnknownEntries() []string {
	entries, err := platform.ListDir(v.Dir)
	if err != nil {
		return nil
	}
	known := map[string]bool{}
	for _, k := range Known {
		known[k] = true
	}
	var out []string
	for _, e := range entries {
		if !known[e.Name()] {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
