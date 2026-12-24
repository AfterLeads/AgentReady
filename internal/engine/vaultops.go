package engine

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/vault"
)

// ExportResult is what vault export wrote.
type ExportResult struct {
	File   string   `json:"file"`
	Head   string   `json:"head"`
	Events int64    `json:"events"`
	Tags   []string `json:"tags"`
}

// ImportResult is what vault import did.
type ImportResult struct {
	File     string `json:"file"`
	Outcome  string `json:"outcome"` // restored, fast-forwarded, up-to-date, already-contained
	From     string `json:"from,omitempty"`
	Head     string `json:"head"`
	Events   int64  `json:"events"`
	Restored string `json:"vault,omitempty"`
	// Next lists what the human does after a restore (the hooks are not part of the vault).
	Next []string `json:"next,omitempty"`
}

// absPath resolves a path given on the command line against the working directory.
func absPath(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

// VaultExport writes the vault repository to a git bundle. It holds the vault lock, so the bundle is a
// committed state that no command was half-way through.
func (e *Engine) VaultExport(file string) (*ExportResult, error) {
	file = absPath(e.Env.Cwd, file)
	if platform.Exists(file) {
		return nil, core.M("AR-E0118", "{path}", file)
	}
	if platform.Within(e.V.Dir, file) {
		return nil, core.M("AR-E0005", "{value}", file, "{name}", "<file>", "{reason}", "the bundle would be written into the vault it saves", "{allowed}", "a path outside "+brand.VaultDir+"/")
	}
	lock, err := e.V.Acquire("lock", "vault export", time.Duration(e.Cfg.Limits.LockWaitSeconds)*time.Second)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	if err := e.commitViews(); err != nil {
		return nil, err
	}
	if err := platform.MkdirAll(filepath.Dir(file)); err != nil {
		return nil, core.M("AR-E0106", "{path}", file, "{reason}", err.Error())
	}
	if err := e.V.Bundle(file); err != nil {
		return nil, err
	}
	head, _ := e.V.Repo().Head()
	res := &ExportResult{File: file, Head: head, Events: e.State.LastSeq, Tags: []string{}}
	tags, err := e.V.Tags()
	if err != nil {
		return nil, err
	}
	for _, t := range tags {
		res.Tags = append(res.Tags, t.Name)
	}
	return res, nil
}

func short(list []string) string {
	if len(list) > 5 {
		return strings.Join(list[:5], ", ") + " and " + itoa(len(list)-5) + " more"
	}
	return strings.Join(list, ", ")
}

// VaultImport brings the history of a bundle into this vault. Only a bundle that
// continues this vault's history is taken, by fast-forward; a bundle that has diverged, or that uses this vault's
// identifiers for other work, is refused with nothing changed. The import records no event, so the vault ends up
// identical to the bundle.
func (e *Engine) VaultImport(file string) (*ImportResult, error) {
	file = absPath(e.Env.Cwd, file)
	if err := vault.VerifyBundle(file, e.V.Dir); err != nil {
		return nil, err
	}
	lock, err := e.V.Acquire("lock", "vault import", time.Duration(e.Cfg.Limits.LockWaitSeconds)*time.Second)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	if err := e.commitViews(); err != nil {
		return nil, err
	}
	r := e.V.Repo()
	const ref = "refs/agentready-import/main"
	defer func() { _, _ = r.Run("update-ref", "-d", ref) }()
	if _, err := r.Run(e.V.EngineArgs("fetch", "-q", "--no-tags", file, "+refs/heads/main:"+ref)...); err != nil {
		return nil, core.M("AR-E0114", "{file}", filepath.Base(file), "{reason}", strings.TrimSpace(gitx.Wrap(err).Error()))
	}
	local, _ := r.Head()
	theirs, _, err := r.RevParse(ref)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{File: file, From: local, Head: local}
	switch {
	case theirs == local:
		res.Outcome = "up-to-date"
	case local == "":
		res.Outcome = "fast-forwarded"
	default:
		if older, err := r.IsAncestor(theirs, local); err != nil {
			return nil, err
		} else if older {
			res.Outcome = "already-contained"
			break
		}
		if newer, err := r.IsAncestor(local, theirs); err != nil {
			return nil, err
		} else if !newer {
			return nil, e.divergence(local, theirs)
		}
		res.Outcome = "fast-forwarded"
	}
	if res.Outcome == "fast-forwarded" {
		if _, err := r.Run(e.V.EngineArgs("merge", "-q", "--ff-only", ref)...); err != nil {
			return nil, gitx.Wrap(err)
		}
		if _, err := r.Run(e.V.EngineArgs("fetch", "-q", file, "refs/tags/*:refs/tags/*")...); err != nil {
			return nil, gitx.Wrap(err)
		}
		res.Head = theirs
		if err := e.loadState(); err != nil {
			return nil, err
		}
	}
	res.Events = e.State.LastSeq
	return res, nil
}

// divergence names why two histories cannot be joined: identifiers that both sides allocated after they parted
// (each counter moved past the common state on both sides), or plain divergence.
func (e *Engine) divergence(local, theirs string) error {
	r := e.V.Repo()
	base, _ := r.MergeBase(local, theirs)
	at := counterAt(e.V, base)
	mine, other := counterAt(e.V, local), counterAt(e.V, theirs)
	var dup []string
	for _, kind := range keys(mine) {
		from := max(at[kind], 1)
		for n := from; n < min(mine[kind], other[kind]); n++ {
			dup = append(dup, core.FormatID(core.Kind(kind), n))
		}
	}
	if len(dup) > 0 {
		sort.Strings(dup)
		return core.M("AR-E0113", "{ids}", short(dup))
	}
	where := "the start"
	if base != "" {
		where = "vault commit " + base[:12]
	}
	return core.M("AR-E0112", "{base}", where)
}

// counterAt reads the identifier counters of a committed vault state (empty before the first one).
func counterAt(v *vault.Vault, rev string) vault.Counters {
	c := vault.Counters{}
	if rev == "" {
		return c
	}
	if b, ok, err := v.Show(rev, "state/counters.json"); err == nil && ok {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func keys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// RestoreVault recreates the vault of a project that has none from a bundle. The project must be a git
// repository; the vault directory must not exist.
func RestoreVault(env Env, file string) (*ImportResult, error) {
	file = absPath(env.Cwd, file)
	root, dir, err := vault.Locate(env.Cwd, env.Vault)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, core.M("AR-E0303")
	}
	if platform.Exists(dir) {
		return nil, core.M("AR-E0118", "{path}", dir)
	}
	if err := vault.VerifyBundle(file, root); err != nil {
		return nil, err
	}
	v := &vault.Vault{Root: root, Dir: dir, Clock: env.Clock}
	// The checkout takes the engine's settings, not the user's: with core.autocrlf on (Git for Windows' default) every
	// file would come back with CRLF line endings, unlike the vault that was exported, and the next command would
	// commit all of them again.
	if _, err := (gitx.Repo{Dir: root}).Run(v.EngineArgs("clone", "-q", "--no-hardlinks", "--branch", "main", file, dir)...); err != nil {
		_ = platform.RemoveAll(dir)
		return nil, gitx.Wrap(err)
	}
	_, _ = v.Repo().Run("remote", "remove", "origin") // the vault keeps no link to the file it came from
	for _, d := range vault.Dirs {                    // empty directories do not travel in a bundle
		if err := platform.MkdirAll(v.Path(filepath.FromSlash(d))); err != nil {
			return nil, core.M("AR-E0106", "{path}", v.Path(d), "{reason}", err.Error())
		}
	}
	e, err := Open(Env{Cwd: root, Vault: env.Vault, Getenv: env.Getenv, Clock: env.Clock, Random: env.Random})
	if err != nil {
		return nil, err
	}
	if err := e.addExclude(); err != nil {
		return nil, err
	}
	head, _ := v.Repo().Head()
	return &ImportResult{File: file, Outcome: "restored", Head: head, Events: e.State.LastSeq, Restored: dir,
		Next: []string{"agentready doctor", "agentready hooks install"}}, nil
}

// commitViews commits the generated views that commands rewrite after their own commit, and refuses any other
// uncommitted change: the views are regenerated from the state at any time, anything else is an interrupted command.
// The caller holds the lock.
func (e *Engine) commitViews() error {
	dirty, err := e.V.Uncommitted()
	if err != nil || len(dirty) == 0 {
		return err
	}
	for _, p := range dirty {
		if !strings.HasPrefix(p, "views/") {
			return core.M("AR-E0117", "{paths}", short(dirty))
		}
	}
	_, err = e.V.Commit("views regenerated")
	return err
}
