package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/platform"
)

// AgentReady works inside projects, and its hooks block when the program is gone. To take the program off a computer
// it has to know in which projects it is set up, so every changing command notes the project in the person's folder,
// beside the approval key. The note is a hint where to look, never proof: whoever reads it looks at the project itself.

const projectsDir = "projects" // in the user's folder: one note per vault

// projectNote is where one project is.
type projectNote struct {
	Root   string `json:"root"`
	Vault  string `json:"vault"`
	GitDir string `json:"git_dir"` // the common one, which holds the hooks
}

func (e *Engine) projectNote() (projectNote, error) {
	common, err := e.commonDir()
	return projectNote{Root: e.V.Root, Vault: e.V.Dir, GitDir: common}, err
}

// path is the file of the note. The vault is part of its name, because the working trees of a bare repository have a
// vault each.
func (n projectNote) path() (string, error) {
	dir, err := platform.UserDir()
	if err != nil {
		return "", err
	}
	s := sha256.Sum256([]byte(sameFolder(n.GitDir) + "\x00" + sameFolder(platform.Canonical(n.Vault))))
	return filepath.Join(dir, projectsDir, hex.EncodeToString(s[:16])+".json"), nil
}

// noteProject writes the note of this project when there is none or the project's folders changed. Failing to is no
// error: the note only helps 'uninstall --global' to find the project.
func (e *Engine) noteProject() {
	note, err := e.projectNote()
	if err != nil {
		return
	}
	path, err := note.path()
	if err != nil {
		return
	}
	want, err := json.Marshal(note)
	if err != nil {
		return
	}
	want = append(want, '\n')
	if have, err := platform.ReadFile(path, 1<<16); err != nil || string(have) != string(want) {
		_ = platform.WritePrivate(path, want)
	}
}

// forgetProject removes the note: AgentReady is no longer set up here.
func (e *Engine) forgetProject() {
	if note, err := e.projectNote(); err == nil {
		if path, err := note.path(); err == nil {
			_ = platform.Remove(path)
		}
	}
}

// notesOf lists the notes about one repository.
func notesOf(common string) []projectNote {
	dir, err := platform.UserDir()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(notes(dir), func(n projectNote) bool {
		return sameFolder(platform.Canonical(n.GitDir)) != sameFolder(platform.Canonical(common))
	})
}

// notes lists what the person's folder notes.
func notes(userDir string) []projectNote {
	return readNotes(filepath.Join(userDir, projectsDir), func(b []byte) (n projectNote) {
		_ = json.Unmarshal(b, &n)
		return n
	})
}

func readNotes(dir string, fn func([]byte) projectNote) []projectNote {
	var out []projectNote
	for _, name := range platform.ListedNames(dir) {
		b, err := platform.ReadFile(filepath.Join(dir, name), 1<<20)
		if err != nil || !strings.HasSuffix(name, ".json") {
			continue
		}
		if n := fn(b); filepath.IsAbs(n.GitDir) {
			out = append(out, n)
		}
	}
	return out
}

// knownProjects lists the projects the person's folder names: the notes, and the records of the trusted remotes, which
// version 1.1.0 already kept for every project. Those name the repository only.
func knownProjects(userDir string) []projectNote {
	out := notes(userDir)
	for _, n := range out {
		if filepath.Base(n.GitDir) != ".git" { // the other working trees of a bare repository
			out = append(out, projectsOf(n.GitDir)...)
		}
	}
	for _, n := range readNotes(filepath.Join(userDir, remotesDir), func(b []byte) projectNote {
		var r trustRecord
		_ = json.Unmarshal(b, &r)
		return projectNote{GitDir: r.Repo}
	}) {
		out = append(out, projectsOf(n.GitDir)...)
	}
	return out
}

// projectsOf lists the projects of a repository of which only the common git folder is known. There is always one, so
// that a repository that is gone is named, too.
func projectsOf(common string) []projectNote {
	project := func(root string) projectNote {
		return projectNote{Root: root, Vault: filepath.Join(root, brand.VaultDir), GitDir: common}
	}
	if filepath.Base(common) == ".git" {
		return []projectNote{project(filepath.Dir(common))}
	}
	var out []projectNote
	trees := workingTrees(common)
	for _, tree := range trees {
		dir, err := gitx.Repo{Dir: tree}.HooksPath()
		own := err != nil || !platform.SameFile(dir, filepath.Join(common, "hooks")) && len(shimsIn(dir)) > 0
		if n := project(tree); own || platform.IsDir(n.Vault) {
			out = append(out, n)
		}
	}
	switch {
	case len(out) > 0:
		return out
	case len(trees) > 0:
		return []projectNote{project(trees[0])}
	}
	return []projectNote{project(common)}
}

// searchProjects finds the projects with AgentReady below a folder. unsure are repositories that may have it, but that
// git does not look into.
func searchProjects(folder string) (found []projectNote, unsure []string, err error) {
	seen := map[string]bool{}
	err = platform.WalkRepos(folder, func(dir string) {
		for _, n := range projectsAt(dir) {
			if k := n.key(); !seen[k] {
				seen[k] = true
				f := n.folders()
				switch {
				case platform.Exists(filepath.Join(n.Vault, "state", "VERSION")) || len(f.left()) > 0:
					found = append(found, n)
				case f.unsure != nil:
					unsure = append(unsure, dir+" ("+core.As(f.unsure).Why+")")
				}
			}
		}
	})
	return found, unsure, err
}

// key tells projects apart.
func (n projectNote) key() string {
	return sameFolder(platform.Canonical(n.GitDir)) + "\x00" + sameFolder(platform.Canonical(n.Root))
}

// projectsAt lists the projects that the repository in dir may be. A linked worktree belongs to the project of its
// repository, which can be elsewhere.
func projectsAt(dir string) []projectNote {
	git := filepath.Join(dir, ".git")
	if platform.IsDir(git) {
		return []projectNote{{Root: dir, Vault: filepath.Join(dir, brand.VaultDir), GitDir: platform.Canonical(git)}}
	}
	b, err := platform.ReadFile(git, 1<<16) // a file that names the folder, as submodules and linked worktrees have
	target, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if err != nil || !ok {
		return nil
	}
	if git = filepath.FromSlash(target); !filepath.IsAbs(git) {
		git = filepath.Join(dir, git)
	}
	if !platform.IsDir(git) {
		return nil
	}
	if b, err := platform.ReadFile(filepath.Join(git, "commondir"), 1<<16); err == nil {
		common := filepath.FromSlash(strings.TrimSpace(string(b)))
		if !filepath.IsAbs(common) {
			common = filepath.Join(git, common)
		}
		return projectsOf(platform.Canonical(common))
	}
	return []projectNote{{Root: dir, Vault: filepath.Join(dir, brand.VaultDir), GitDir: platform.Canonical(git)}}
}

// managerCalls lists the places ("file:line") where a hook of the person's own calls AgentReady, as 'hooks status' told
// them to write it: in their hook manager's files, or in a folder of hooks, which can be outside the project. AgentReady
// never edits those files, and git stops there once the program is gone.
func managerCalls(root string, f hookFolders) []string {
	var files []string
	folder := func(dir string) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsLocal(rel) {
			rel = dir
		}
		for _, name := range platform.ListedNames(dir) {
			if file := filepath.ToSlash(filepath.Join(rel, name)); !strings.Contains(name, editedSuffix) && !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	folder(filepath.Join(root, ".husky"))
	for _, dir := range append(append([]string{}, f.own...), f.foreign...) {
		folder(dir)
	}
	files = append(files, "lefthook.yml", "lefthook.yaml", ".lefthook.yml", ".lefthook.yaml", "lefthook.json", "lefthook.toml",
		"lefthook-local.yml", "lefthook-local.yaml", ".config/lefthook.yml", ".config/lefthook.yaml", ".pre-commit-config.yaml", ".pre-commit-config.yml")
	out := []string{}
	for _, name := range files {
		p := filepath.FromSlash(name)
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		b, err := platform.ReadFile(p, 1<<20)
		if err != nil || hooks.IsShim(b) {
			continue
		}
		for i, line := range strings.Split(string(b), "\n") {
			if hooks.CallsEngine(line) {
				out = append(out, name+":"+itoa(i+1))
			}
		}
	}
	sort.Strings(out)
	return out
}

// toolCalls lists the agent tools' files in a project that run AgentReady's hook. When its vault is gone, no manifest says
// which files the adapters wrote, so the files are named for a person to look at. A tool whose hook cannot start
// refuses every step.
func toolCalls(root string) []string {
	files := []string{".claude/settings.local.json", ".codex/hooks.json", ".cursor/hooks.json", ".gemini/settings.json",
		".github/hooks/agentready.json", ".opencode/plugins/agentready.ts"}
	for _, name := range platform.ListedNames(filepath.Join(root, ".clinerules", "hooks")) {
		files = append(files, ".clinerules/hooks/"+name)
	}
	out := []string{}
	for _, f := range files {
		b, err := platform.ReadFile(filepath.Join(root, filepath.FromSlash(f)), 1<<20)
		if err == nil && strings.Contains(string(b), brand.Binary) && strings.Contains(string(b), "agent") && strings.Contains(string(b), "hook") {
			out = append(out, f)
		}
	}
	return out
}

// brokenVault are the reasons for which a project cannot be opened although AgentReady is set up in it: then its hooks
// refuse every commit, and nothing but their removal is left to do.
var brokenVault = map[string]bool{"AR-E0101": true, "AR-E0102": true, "AR-E0103": true, "AR-E0106": true, "AR-E0201": true}

// StrayProject finds the hooks of a project that AgentReady cannot open for the given reason, for example because
// somebody deleted its vault: git refuses every commit there, and nothing else can take them out. It is nil when there
// are none, or when the vault is somewhere else and only was not named to this command.
func StrayProject(env Env, reason error) *RemovalProject {
	why := core.As(reason)
	if !brokenVault[why.Code] {
		return nil
	}
	n, ok := projectHere(env)
	if !ok {
		return nil
	}
	f := n.folders()
	list := f.shims()
	if len(list) == 0 {
		return nil
	}
	if why.Code == "AR-E0101" {
		var vaults []string
		for _, o := range notesOf(n.GitDir) {
			vaults = append(vaults, o.Vault)
		}
		for _, p := range list {
			if b, err := os.ReadFile(p); err == nil {
				vaults = append(vaults, filepath.FromSlash(hooks.ShimPins(b).Vault))
			}
		}
		if slices.ContainsFunc(vaults, func(v string) bool { return v != "" && platform.IsDir(v) }) {
			return nil
		}
	}
	p := &RemovalProject{Root: n.Root, HooksOnly: why.What, ToolFiles: toolCalls(n.Root), note: n}
	if !platform.Exists(n.Vault) {
		p.HooksOnly = "its " + brand.VaultDir + " folder is gone"
	}
	return p
}

// projectHere is the project of the working folder, without its vault. In a bare repository or a git folder there is no
// working tree, and its root is that folder.
func projectHere(env Env) (projectNote, bool) {
	common, err := gitx.Repo{Dir: env.Cwd}.CommonDir()
	if err != nil {
		return projectNote{}, false
	}
	n := projectNote{GitDir: platform.Canonical(filepath.FromSlash(common))}
	top, err := gitx.TopLevel(env.Cwd)
	switch {
	case filepath.Base(n.GitDir) == ".git":
		n.Root = filepath.Dir(n.GitDir)
	case err == nil && top != "":
		n.Root = filepath.FromSlash(top)
	default:
		n.Root = n.GitDir
	}
	n.Vault = filepath.Join(n.Root, brand.VaultDir)
	return n, true
}

// HasHooks reports whether the repository of the working folder has hooks of AgentReady's.
func HasHooks(env Env) bool {
	n, ok := projectHere(env)
	return ok && len(n.folders().shims()) > 0
}

// folders finds the project's hooks without opening its vault.
func (n projectNote) folders() hookFolders { return hookFoldersOf(n.Root, n.GitDir) }

// TakeOut removes the hooks of a project that cannot be opened.
func (p *RemovalProject) TakeOut() (*UninstallResult, error) {
	f := p.note.folders()
	res := &UninstallResult{HooksRemoved: []string{}, HooksRestored: []string{}, ManagerCalls: managerCalls(p.Root, f), ToolFiles: toolCalls(p.Root)}
	if f.unsure != nil {
		return res, f.unsure
	}
	retiredIn := f.own[0]
	for _, d := range f.own {
		if len(shimsIn(d)) > 0 {
			retiredIn = d
		}
	}
	err := f.takeOutShims(filepath.Join(p.note.Vault, "state", "backups", "hooks"), retiredIn, nil, res)
	res.HooksAside = f.ownHooksAside()
	if path, perr := p.note.path(); err == nil && perr == nil {
		_ = platform.Remove(path)
	}
	return res, err
}
