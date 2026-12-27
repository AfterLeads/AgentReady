package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/platform"
)

// hookFolders are the folders that can hold AgentReady's hooks of one project. Taking them out has to look in all of
// them: a hook that stays behind blocks git for good once the program is gone.
type hookFolders struct {
	own     []string // folders of this repository: its .git/hooks and, inside it, what core.hooksPath and the manifest name
	foreign []string // folders of somebody else's that core.hooksPath names instead
	unsure  error    // git could not tell which folder it runs hooks from
}

// hookFoldersOf finds them without opening the vault. common is the repository's common git folder, root the project's
// working tree and recorded the folders the vault's manifest names.
func hookFoldersOf(root, common string, recorded ...string) hookFolders {
	f := hookFolders{own: []string{filepath.Join(common, "hooks")}}
	trees := treesOf(root, common)
	add := func(dir string) bool {
		if !slices.ContainsFunc(append([]string{common}, trees...), func(tree string) bool { return belongsTo(tree, common, dir) }) {
			return false
		}
		if c := platform.Canonical(dir); !slices.ContainsFunc(f.own, func(o string) bool { return platform.Canonical(o) == c }) {
			f.own = append(f.own, dir)
		}
		return true
	}
	if len(trees) == 0 { // a bare repository, or one whose working tree nobody knows
		repo := gitx.Repo{Dir: common}
		dir, err := repo.HooksPath()
		set, _ := repo.Config("core.hooksPath")
		bare, _ := repo.Config("core.bare")
		switch {
		case err != nil:
			f.unsure = err
		case set == "" || filepath.IsAbs(set) || strings.HasPrefix(set, "~/"):
			if !add(dir) {
				f.foreign = append(f.foreign, dir)
			}
		case bare != "true":
			f.unsure = errNoTree
		}
	}
	for _, tree := range trees { // a relative core.hooksPath is another folder in each working tree
		dir, err := gitx.Repo{Dir: tree}.HooksPath()
		if err != nil {
			f.unsure = err
			continue
		}
		if !add(dir) && !slices.Contains(f.foreign, dir) {
			f.foreign = append(f.foreign, dir)
		}
	}
	for _, dir := range recorded { // in a project that was moved or copied they name the old place, which is not this project's
		if dir != "" {
			add(dir)
		}
	}
	return f
}

// treesOf lists the working trees whose hooks belong to the project in root. A repository with its git folder in .git is
// one project with all its linked worktrees; without that (a bare repository, a submodule) each worktree has a vault of
// its own.
func treesOf(root, common string) []string {
	if filepath.Base(common) == ".git" {
		return workingTrees(common)
	}
	if platform.SameFile(root, common) {
		return nil
	}
	if top, err := gitx.TopLevel(root); err == nil && top != "" {
		root = filepath.FromSlash(top)
	}
	return []string{root}
}

// workingTrees lists the folders in which a repository is checked out, the main one first, by what git keeps in its
// common git folder.
func workingTrees(common string) []string {
	var out []string
	add := func(dir string) {
		if platform.IsDir(dir) && !slices.ContainsFunc(out, func(o string) bool { return platform.SameFile(o, dir) }) {
			out = append(out, dir)
		}
	}
	if filepath.Base(common) == ".git" {
		add(filepath.Dir(common))
	} else if w, err := (gitx.Repo{Dir: common}).Run("config", "--file", filepath.Join(common, "config"), "--get", "core.worktree"); err == nil && w != "" {
		if w = filepath.FromSlash(w); !filepath.IsAbs(w) { // as in a submodule
			w = filepath.Join(common, w)
		}
		add(filepath.Clean(w))
	}
	for _, name := range platform.ListedNames(filepath.Join(common, "worktrees")) {
		b, err := platform.ReadFile(filepath.Join(common, "worktrees", name, "gitdir"), 1<<16)
		if err != nil {
			continue
		}
		p := filepath.FromSlash(strings.TrimSpace(string(b)))
		if !filepath.IsAbs(p) {
			p = filepath.Join(common, "worktrees", name, p)
		}
		if filepath.Base(p) == ".git" && platform.Exists(p) {
			add(filepath.Dir(p))
		}
	}
	return out
}

// belongsTo reports whether a folder is part of the repository: in its git folder, or in its working tree and not in
// another repository there.
func belongsTo(root, common, dir string) bool {
	if platform.Within(common, dir) {
		return true
	}
	top := platform.Canonical(root)
	if !platform.Within(top, dir) {
		return false
	}
	for d := platform.Canonical(dir); d != top && filepath.Dir(d) != d; d = filepath.Dir(d) {
		if platform.Exists(filepath.Join(d, ".git")) || platform.Exists(filepath.Join(d, "HEAD")) && platform.IsDir(filepath.Join(d, "objects")) {
			return false
		}
	}
	return true
}

// shims lists every hook of AgentReady's in the repository's own folders, as full paths.
func (f hookFolders) shims() []string {
	var out []string
	for _, d := range f.own {
		for _, name := range shimsIn(d) {
			out = append(out, filepath.Join(d, name))
		}
	}
	return out
}

// left lists the hooks of AgentReady's that git can still run here, for the check before the program goes.
func (f hookFolders) left() []string {
	return append(f.shims(), f.foreignShims()...)
}

func (f hookFolders) foreignShims() []string {
	var out []string
	for _, d := range f.foreign {
		for _, name := range shimsIn(d) {
			out = append(out, filepath.Join(d, name))
		}
	}
	return out
}

// editedSuffix ends the name under which a removal keeps a hook of AgentReady's that a person had added lines to.
const editedSuffix = ".agentready-edited"

// shimsIn lists the names in a folder that are AgentReady's hooks. Other names than git's count too: a hook manager
// that takes the folder over renames what it finds there (pre-commit.legacy) and goes on running it.
func shimsIn(dir string) []string {
	var out []string
	for _, name := range platform.ListedNames(dir) {
		if strings.Contains(name, editedSuffix) { // lines of the person's, kept by an earlier removal
			continue
		}
		b, err := platform.ReadFile(filepath.Join(dir, name), 1<<20)
		if err == nil && hooks.IsShim(b) && (slices.Contains(hooks.Names, name) || hooks.IsWholeShim(b)) {
			out = append(out, name)
		}
	}
	return out
}

// takeOutShims removes AgentReady's hooks from the repository's folders. A chained hook gets its name back, and one that
// 'hooks install --replace' retired comes back from the vault's backups; either takes the place of AgentReady's in one
// step, so that a removal that is cut off never leaves the person without their hook. Lines a person added to
// AgentReady's hook are kept beside it. retiredIn is the only folder a backup is written to, and chained are the hooks
// that the manifest calls chained: when such a one is not there any more, the person deleted it.
func (f hookFolders) takeOutShims(backupDir, retiredIn string, chained []string, res *UninstallResult) error {
	failed := func(p string, err error) error { return core.M("AR-E0106", "{path}", p, "{reason}", err.Error()) }
	chainedSomewhere := func(name string) bool {
		return slices.ContainsFunc(f.own, func(d string) bool { return platform.Exists(filepath.Join(d, name+hooks.ChainedSuffix)) })
	}
	backups, _ := platform.ListDir(backupDir)
	for _, dir := range f.own {
		found := shimsIn(dir)
		for _, name := range hooks.Names { // a removal that was cut off, or a hook that a person deleted, left only the chained one
			if !slices.Contains(found, name) && !platform.Exists(filepath.Join(dir, name)) && platform.Exists(filepath.Join(dir, name+hooks.ChainedSuffix)) {
				found = append(found, name)
			}
		}
		for _, name := range found {
			p := filepath.Join(dir, name)
			hook := name
			if i := strings.IndexByte(name, '.'); i > 0 && slices.Contains(hooks.Names, name[:i]) {
				hook = name[:i]
			}
			cur, rerr := os.ReadFile(p)
			if rerr == nil {
				if hooks.Edited(cur) {
					kept := freeName(p + editedSuffix)
					if err := platform.WriteFile(kept, cur, 0o644); err != nil {
						return failed(kept, err)
					}
					res.HooksKept = append(res.HooksKept, kept)
				}
				res.HooksRemoved = append(res.HooksRemoved, name)
			}
			if theirs := filepath.Join(dir, hook+hooks.ChainedSuffix); platform.Exists(theirs) {
				if err := platform.Move(theirs, p); err != nil {
					return failed(p, err)
				}
				res.HooksRestored = append(res.HooksRestored, name)
				continue
			}
			if newest := newestBackup(backups, hook); newest != "" && name == hook && !slices.Contains(chained, hook) && !chainedSomewhere(hook) && platform.SameFile(dir, retiredIn) {
				b, err := os.ReadFile(filepath.Join(backupDir, newest))
				if err == nil {
					err = platform.WriteFile(p, b, 0o755)
				}
				if err != nil {
					return failed(p, err)
				}
				res.HooksRestored = append(res.HooksRestored, name)
			} else if err := platform.Remove(p); err != nil {
				return failed(p, err)
			}
		}
	}
	// The backups stay, under a name that says that they are done with: the person may delete a hook they got back, and
	// setting AgentReady up and removing it again must not bring it back.
	for _, b := range backups {
		if n := b.Name(); !strings.HasSuffix(n, returnedSuffix) {
			p := filepath.Join(backupDir, n)
			_ = platform.Move(p, p+returnedSuffix)
		}
	}
	return nil
}

// returnedSuffix ends the name of a hook's backup from before a removal.
const returnedSuffix = ".returned"

// newestBackup is the newest backup of a hook that was retired, or "".
func newestBackup(backups []os.DirEntry, name string) string {
	newest := ""
	for _, b := range backups {
		if n := b.Name(); strings.HasPrefix(n, name+".") && !strings.Contains(n, hooks.ChainedSuffix) && !strings.HasSuffix(n, returnedSuffix) && n > newest {
			newest = n
		}
	}
	return newest
}

// ownHooksAside lists hooks of the person's own that AgentReady once chained and that nothing runs any more, because
// another program put its own hook in the place of AgentReady's.
func (f hookFolders) ownHooksAside() []string {
	var out []string
	for _, d := range f.own {
		for _, name := range hooks.Names {
			if p := filepath.Join(d, name+hooks.ChainedSuffix); platform.Exists(p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func freeName(p string) string {
	free := p
	for n := 2; platform.Exists(free); n++ {
		free = p + "-" + strconv.Itoa(n)
	}
	return free
}

var (
	errNotDir = errors.New("it is not a folder")
	errNoTree = errors.New("nobody noted where its working folder is, and its git hooks are there")
)
