package engine

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
)

// AdapterManifestFile records every file an adapter wrote into the project (kit/adapters.json).
const AdapterManifestFile = "kit/adapters.json"

// AdapterManifest is kit/adapters.json.
type AdapterManifest struct {
	Tools map[string]AdapterRecord `json:"tools"`
}

// AdapterRecord is what one tool's adapter wrote.
type AdapterRecord struct {
	Version   string        `json:"version"`
	Engine    string        `json:"engine,omitempty"`    // the engine path the tool's hooks call
	Installed string        `json:"installed,omitempty"` // when it was last written
	Options   []string      `json:"options,omitempty"`   // the optional parts turned on (adapter install --with)
	Files     []AdapterFile `json:"files"`
}

// AdapterFile is one written file: its project-relative path, the hash of what was written and, when it replaced a
// file of the user's, the vault-relative backup of that file.
type AdapterFile struct {
	Path   string `json:"path"`
	Hash   string `json:"hash"`           // of the whole file, or of a block's inner text
	Mode   string `json:"mode,omitempty"` // whole (default) or block
	Backup string `json:"backup,omitempty"`
	// Created is true when the adapter created the file: removing a block deletes the file when nothing else is left.
	Created bool `json:"created,omitempty"`
	// Added is the separator written before an appended block, removed with it so the file comes back byte for byte.
	Added string `json:"added,omitempty"`
	// Fragment is what a JSON-mode adapter merged into a shared settings file, and Keys the keys it created there:
	// removal takes out exactly these.
	Fragment json.RawMessage `json:"fragment,omitempty"`
	Keys     []string        `json:"keys,omitempty"`
}

// UninstallResult is what uninstall changed.
type UninstallResult struct {
	HooksRemoved  []string `json:"hooks_removed"`
	HooksRestored []string `json:"hooks_restored"`
	HooksKept     []string `json:"hooks_kept,omitempty"` // copies of AgentReady's hooks that a person had added lines to
	// HooksAside are hooks of the person's own that nothing runs any more, and HooksElsewhere a folder outside this
	// repository whose AgentReady hooks git goes on running here.
	HooksAside     []string `json:"hooks_aside,omitempty"`
	HooksElsewhere string   `json:"hooks_elsewhere,omitempty"`
	Adapters       []string `json:"adapters_removed"`
	FilesRemoved   []string `json:"files_removed"`
	FilesRestored  []string `json:"files_restored"`
	FilesKept      []string `json:"files_backed_up"` // adapter files the user had changed: backed up before removal
	Excludes       []string `json:"exclude_entries_removed"`
	Vault          string   `json:"vault"`
	MovedTo        string   `json:"vault_moved_to,omitempty"`
	ManagerCalls   []string `json:"hook_manager_calls"`   // lines of the project's own files that still call AgentReady
	ToolFiles      []string `json:"tool_files,omitempty"` // agent tool files that still call it, when the record of them is damaged
}

// UninstallBlockers lists why uninstall cannot run now: a live session, a held lease or a linked worktree
// the engine created.
func (e *Engine) UninstallBlockers() []string {
	var out []string
	for _, s := range e.State.LiveSessions() {
		if SessionLeaseLive(e, s) {
			out = append(out, "session "+s.ID+" is live")
		}
	}
	now := e.Now()
	for _, id := range keys(e.State.Tasks) {
		t := e.State.Tasks[id]
		if t.Lease == nil {
			continue
		}
		if exp, err := core.ParseTime(t.Lease.Expires); err != nil || exp.After(now) {
			out = append(out, "task "+id+" is leased by "+t.Lease.Session)
		}
	}
	for _, id := range keys(e.State.Features) {
		if w := e.State.Features[id].Worktree; w != "" && platform.IsDir(w) {
			out = append(out, "the worktree "+w+" of "+id+" exists")
		}
	}
	if entries, err := platform.ListDir(e.V.Path("worktrees")); err == nil {
		for _, en := range entries {
			if en.IsDir() {
				w := e.V.Path("worktrees", en.Name())
				if !containsSuffix(out, w+" of ") {
					out = append(out, "the worktree "+w+" exists")
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func containsSuffix(list []string, part string) bool {
	for _, s := range list {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

func (e *Engine) refuseUninstall(cmd string) error {
	if b := e.UninstallBlockers(); len(b) > 0 {
		return core.M("AR-E0115", "{cmd}", cmd, "{cause}", strings.Join(b, "; "),
			"{why}", "removing AgentReady while work is under way would strand that work",
			"{do}", "end the sessions (agentready session end), let the leases lapse and finish or remove the worktrees, then run it again")
	}
	return nil
}

// PurgeTarget is where uninstall --purge moves the vault: beside the project, never deleted.
func (e *Engine) PurgeTarget() string {
	stamp := e.Now().UTC().Format("20060102T150405Z")
	return filepath.Join(filepath.Dir(e.V.Root), filepath.Base(e.V.Root)+"."+brand.Binary+"-"+stamp)
}

// Uninstall removes AgentReady from the project: the hook shims (a chained hook gets its
// name back, a replaced one comes back from its backup), the adapter files with what they replaced restored, and the
// exclude entries the engine wrote except the vault's own. The vault stays; with purge it is moved beside the
// project. The human channel is the caller's.
func (e *Engine) Uninstall(purge bool) (*UninstallResult, error) {
	cmd := "uninstall"
	if purge {
		cmd += " --purge"
	}
	res := &UninstallResult{Vault: e.V.Dir, HooksRemoved: []string{}, HooksRestored: []string{}, Adapters: []string{},
		FilesRemoved: []string{}, FilesRestored: []string{}, FilesKept: []string{}, Excludes: []string{}, ManagerCalls: []string{}}
	err := e.MutateDuringStop(cmd, func(t *Tx) error {
		if err := e.refuseUninstall(cmd); err != nil {
			return err
		}
		if err := e.removeHooks(res); err != nil {
			return err
		}
		if err := e.removeAdapters(t, res); err != nil {
			return err
		}
		removed, err := e.removeExcludes(!purge)
		if err != nil {
			return err
		}
		res.Excludes = removed
		if err := t.Emit(eventlog.Event{Type: "engine.uninstalled", Data: map[string]any{"hooks_removed": res.HooksRemoved,
			"hooks_restored": res.HooksRestored, "adapters": res.Adapters, "purge": purge}}); err != nil {
			return err
		}
		t.Commit(cmd)
		return nil
	})
	if err != nil {
		return nil, err
	}
	e.forgetProject()
	if purge {
		to := e.PurgeTarget()
		if platform.Exists(to) {
			return nil, core.M("AR-E0118", "{path}", to)
		}
		if err := platform.Move(e.V.Dir, to); err != nil {
			return nil, core.M("AR-E0106", "{path}", to, "{reason}", err.Error())
		}
		res.MovedTo = to
	}
	return res, nil
}

// hookFolders finds the folders of the project's hooks, and reads the vault's manifest of them. A damaged manifest keeps
// no hook in place: they are found without it.
func (e *Engine) hookFolders() (hookFolders, *HookManifest, error) {
	m, err := e.readHookManifest()
	if err != nil {
		m = &HookManifest{}
	}
	common, err := e.commonDir()
	if err != nil {
		return hookFolders{}, nil, err
	}
	f := hookFoldersOf(e.V.Root, common, append([]string{m.Dir}, m.Earlier...)...)
	return f, m, f.unsure
}

func (e *Engine) removeHooks(res *UninstallResult) error {
	f, m, err := e.hookFolders()
	if err != nil {
		return err
	}
	// A hook that 'hooks install --replace' retired stood where the hooks were put last.
	retiredIn := f.own[0]
	for _, d := range f.own {
		if d == m.Dir || len(shimsIn(d)) > 0 {
			retiredIn = d
		}
		if d == m.Dir {
			break
		}
	}
	var chained []string
	for name, h := range m.Hooks {
		if h.Chained {
			chained = append(chained, name)
		}
	}
	if err := f.takeOutShims(e.V.Path("state", "backups", "hooks"), retiredIn, chained, res); err != nil {
		return err
	}
	res.HooksAside = append(res.HooksAside, f.ownHooksAside()...)
	for _, d := range f.foreign {
		if len(shimsIn(d)) > 0 {
			res.HooksElsewhere = d
		}
	}
	res.ManagerCalls = managerCalls(e.V.Root, f)
	return RemoveFile(e.V.Path(filepath.FromSlash(hooksManifestFile)))
}

func (e *Engine) removeAdapters(t *Tx, res *UninstallResult) error {
	// Whatever the record says, and also when it is damaged or gone: the person is told which files still call AgentReady.
	defer func() { res.ToolFiles = toolCalls(e.V.Root) }()
	m, err := e.adapterManifest()
	if err != nil {
		m = &AdapterManifest{}
	}
	tools := sortedKeys(m.Tools)
	for i, tool := range tools {
		ch := newChange(tool, "removed")
		// A file two adapters share is taken out once, with the last of them.
		later := &AdapterManifest{Tools: map[string]AdapterRecord{}}
		for _, o := range tools[i+1:] {
			later.Tools[o] = m.Tools[o]
		}
		if err := e.removeAdapterFiles(m.Tools[tool].Files, ch, later.heldBy(tool)); err != nil {
			return err
		}
		res.FilesRemoved = append(res.FilesRemoved, ch.Removed...)
		res.FilesRestored = append(res.FilesRestored, ch.Restored...)
		res.FilesKept = append(res.FilesKept, ch.BackedUp...)
		if err := t.Emit(eventlog.Event{Type: "adapter.removed", Subject: map[string]string{"tool": tool}, Data: map[string]any{"files": ch.Removed}}); err != nil {
			return err
		}
		res.Adapters = append(res.Adapters, tool)
	}
	if len(m.Tools) == 0 {
		return nil
	}
	return e.V.WriteJSON(AdapterManifestFile, &AdapterManifest{Tools: map[string]AdapterRecord{}})
}

// removeExcludes takes out of .git/info/exclude the entries the engine wrote (each follows a "# AgentReady" comment),
// keeping the vault's own when keepVault.
func (e *Engine) removeExcludes(keepVault bool) ([]string, error) {
	common, err := e.Repo.CommonDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(e.Repo.Dir, common)
	}
	p := filepath.Join(common, "info", "exclude")
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil // no exclude file: nothing of the engine's to remove
	}
	if err != nil {
		return nil, core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	vaultLine := "/" + brand.VaultDir + "/"
	lines := strings.Split(string(b), "\n")
	var keep, removed []string
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(strings.TrimSpace(l), "# "+brand.EngineName) && i+1 < len(lines) {
			entry := strings.TrimSpace(lines[i+1])
			if keepVault && entry == vaultLine {
				keep = append(keep, l, lines[i+1])
			} else {
				removed = append(removed, entry)
			}
			i++
			continue
		}
		keep = append(keep, l)
	}
	if len(removed) == 0 {
		return []string{}, nil
	}
	return removed, platform.WriteFile(p, []byte(strings.Join(keep, "\n")), 0o644)
}
