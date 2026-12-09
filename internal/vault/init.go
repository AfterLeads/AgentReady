package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// The modes of a project (04 §3.1): an empty project is new, any other is existing.
const (
	ModeNew      = "new"
	ModeExisting = "existing"
)

// What a step of the maker does with a path.
const (
	ActionCreate  = "create"  // it is not there and is made
	ActionReplace = "replace" // a generated file with other content: copied to its backup, then written
	ActionAppend  = "append"  // a line is added to a file that is there
)

// The steps of making the vault of a project, in the order of 04 §3.1. Each path belongs to one
// step: a preview says of each path once what happens to it.
const (
	StepDirectory  = "directory"  // the folder of the vault and every folder of the layout
	StepRepository = "repository" // the vault's own repository and the files it starts with, its configuration among them
	StepExclude    = "exclude"    // the entry in the project's .git/info/exclude
	StepRootFile   = "root-file"  // AGENTREADY.md
	StepMemory     = "memory"     // the memory templates, when missing
)

// Repository is what the engine needs to know of the folder of a project (04 §3.1).
type Repository struct {
	Exists    bool   // the folder lies in a work tree
	Root      string // the main worktree's folder; the folder itself when there is no work tree
	Branch    string // the branch checked out, with or without a commit; empty on a detached head
	HasCommit bool   // the branch checked out has a commit
	EmptyTree bool   // that commit has an empty tree; true without a commit
	Empty     bool   // the project is empty: nothing in the working tree outside .git and the vault, and no commit with a tree
}

// Inspect says what the folder dir is. It asks git for the common directory — from a linked
// worktree it leads to the main worktree —, for the branch checked out and for the tree of its
// commit, and looks at the folder for what lies there.
func Inspect(dir string, env []string) (Repository, error) {
	r := Repository{Root: dir, EmptyTree: true, Empty: true}
	if out, err := platform.Run(dir, env, "git", "rev-parse", "--git-common-dir"); err == nil {
		if common := strings.TrimSpace(out); common != "" {
			if !filepath.IsAbs(common) {
				common = filepath.Join(dir, common)
			}
			r.Exists, r.Root = true, filepath.Dir(common)
		}
	}
	if r.Exists {
		if out, err := platform.Run(r.Root, env, "git", "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
			r.Branch = strings.TrimSpace(out)
		}
		if _, err := platform.Run(r.Root, env, "git", "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			r.HasCommit = true
			out, err := platform.Run(r.Root, env, "git", "ls-tree", "HEAD")
			if err != nil {
				return r, fmt.Errorf("read the tree of the commit checked out: %s", strings.TrimSpace(out))
			}
			r.EmptyTree = strings.TrimSpace(out) == ""
		}
	}
	entries, err := os.ReadDir(r.Root)
	if err != nil {
		return r, err
	}
	for _, entry := range entries {
		if entry.Name() != ".git" && entry.Name() != VaultDirName {
			r.Empty = false
		}
	}
	r.Empty = r.Empty && r.EmptyTree
	return r, nil
}

// Mode is the mode of the project: new when it is empty, existing otherwise.
func (r Repository) Mode() string {
	if r.Empty {
		return ModeNew
	}
	return ModeExisting
}

// Uncommitted reports whether the folder holds files that no commit holds — a folder that is no
// repository, or a repository whose branch has no commit yet. The engine never commits the files
// of the owner, so init stops before anything is written.
func (r Repository) Uncommitted() bool {
	return (!r.Exists || !r.HasCommit) && !r.Empty
}

// DefaultBranch names the branch that `auto` protects (04 §3.1). Without a repository it is what
// git names for new repositories (init.defaultBranch), else main; in a repository without commits
// it is the branch checked out; with commits it is the first that exists of the branch the HEAD of
// the remote points at, the one git names for new repositories, main and master — and when none of
// them is there, the branch checked out. A detached head and no candidate is a usage error.
func (r Repository) DefaultBranch(remote string, env []string) (string, error) {
	if !r.Exists {
		return r.setting(env, "main")
	}
	if !r.HasCommit {
		return r.Branch, nil
	}
	if out, err := platform.Run(r.Root, env, "git", "symbolic-ref", "-q", "refs/remotes/"+remote+"/HEAD"); err == nil {
		if name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/"+remote+"/"); ok && r.hasBranch(name, env) {
			return name, nil
		}
	}
	if setting, err := r.setting(env, ""); err != nil {
		return "", err
	} else if r.hasBranch(setting, env) {
		return setting, nil
	}
	for _, name := range []string{"main", "master"} {
		if r.hasBranch(name, env) {
			return name, nil
		}
	}
	if r.Branch == "" {
		return "", &Error{Code: core.ExitUsage, ID: "AR-E2006", Op: "name the default branch",
			Msg: fmt.Sprintf("no branch is checked out in %s, and neither main nor master is there", r.Root)}
	}
	return r.Branch, nil
}

// setting reads init.defaultBranch from the configuration git reads; none, the fallback.
func (r Repository) setting(env []string, fallback string) (string, error) {
	out, err := platform.Run(r.Root, env, "git", "config", "--get", "init.defaultBranch")
	if err != nil {
		return fallback, nil // the key is not set
	}
	if setting := strings.TrimSpace(out); setting != "" {
		return setting, nil
	}
	return fallback, nil
}

// hasBranch reports whether the repository has the branch.
func (r Repository) hasBranch(name string, env []string) bool {
	if name == "" {
		return false
	}
	_, err := platform.Run(r.Root, env, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// gitMessage returns git's trimmed output when present, falling back to err.Error() when the
// process could not be launched and produced no output.
func gitMessage(out string, err error) string {
	if msg := strings.TrimSpace(out); msg != "" {
		return msg
	}
	return err.Error()
}

// InitRepository makes the folder a repository whose checked-out branch is the one named: no
// commit and no file. A folder that cannot be made one is an environment problem.
func InitRepository(root, branch string, env []string) error {
	if out, err := platform.Run(root, env, "git", "init", "-q", "-b", branch); err != nil {
		return &Error{Code: core.ExitEnvironment, ID: "AR-E4002", Op: "make the repository of the project",
			Msg: gitMessage(out, err)}
	}
	return nil
}

// Change is one path a step writes, relative to the folder of the project, with slashes.
type Change struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Backup string `json:"backup,omitempty"` // where the other content was copied to, with ActionReplace
}

// Step is one step of making a vault. Preview says what the step would write and writes nothing;
// Apply does the work and returns what it wrote — nothing when all is in place.
type Step struct {
	Name string
	do   func(apply bool) ([]Change, error)
}

// Preview says what the step would write; nothing is written.
func (s Step) Preview() ([]Change, error) { return s.do(false) }

// Apply does the work of the step and returns what it wrote.
func (s Step) Apply() ([]Change, error) { return s.do(true) }

// Maker makes the vault of a project step by step (04 §3.1). Each step makes only what is
// missing: content that is in the vault directory is kept — a configuration, the memory files —
// except the root file with other content, which is copied to state/backups and replaced
// (AR-REQ-0105). No step commits: init makes exactly one commit of the vault (AR-AC-01141).
type Maker struct {
	Root string   // the folder of the project
	Env  []string // for git; none: the environment of the process
}

// Steps are the steps of making the vault, in the order of 04 §3.1.
func (m Maker) Steps() []Step {
	return []Step{
		{Name: StepDirectory, do: m.folders},
		{Name: StepRepository, do: m.repository},
		{Name: StepExclude, do: m.exclude},
		{Name: StepRootFile, do: m.rootFile},
		{Name: StepMemory, do: m.memory},
	}
}

// relative is a path under the folder of the project, with slashes.
func (m Maker) relative(path string) string {
	rel, err := filepath.Rel(m.Root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// folders makes the folder of the vault and every folder of the layout (03 §1) that is missing.
func (m Maker) folders(apply bool) ([]Change, error) {
	var changes []Change
	v := filepath.Join(m.Root, VaultDirName)
	paths := []string{v}
	for _, folder := range layoutFolders() {
		paths = append(paths, filepath.Join(v, filepath.FromSlash(folder)))
	}
	for _, path := range paths {
		fi, err := os.Stat(path)
		if err != nil && !platform.Missing(err) {
			return changes, err
		}
		if err == nil && fi.IsDir() {
			continue
		}
		// A path that is there and is no folder is blocked: making it fails and names the path,
		// and a preview says so too, writing nothing.
		if apply || err == nil {
			if err := platform.MkdirAllUser(path); err != nil {
				return changes, err
			}
		}
		changes = append(changes, Change{Path: m.relative(path), Action: ActionCreate})
	}
	return changes, nil
}

// repository makes the vault's own repository and the files it starts with, when missing.
func (m Maker) repository(apply bool) ([]Change, error) {
	v := filepath.Join(m.Root, VaultDirName)
	var changes []Change
	makeRepository := func() error {
		if out, err := platform.Run(v, m.Env, "git", "init", "-q", "-b", "main"); err != nil {
			return &Error{Code: core.ExitEnvironment, ID: "AR-E4002", Op: "make the repository of the vault",
				Msg: gitMessage(out, err)}
		}
		return nil
	}
	_, err := os.Stat(filepath.Join(v, ".git"))
	switch {
	case platform.Missing(err):
		if apply {
			if err := makeRepository(); err != nil {
				return changes, err
			}
		}
		changes = append(changes, Change{Path: m.relative(filepath.Join(v, ".git")), Action: ActionCreate})
	case err != nil:
		return changes, err
	case apply && !m.hasRepository():
		// A run killed while git made the repository leaves it half made — a folder that is no
		// repository for git. Git says so, and making it again completes it.
		if err := makeRepository(); err != nil {
			return changes, err
		}
	}
	// The templates a vault starts with. The configuration is among them: from here on the vault
	// can be locked and its records written.
	for _, f := range []struct{ tmpl, target string }{{"gitignore", ".gitignore"}, {"config.yaml", "config.yaml"}} {
		content, err := template(f.tmpl)
		if err != nil {
			return changes, err
		}
		written, err := m.seed(v, f.target, content, apply)
		if err != nil {
			return changes, err
		}
		changes = append(changes, written...)
	}
	for _, f := range records {
		written, err := m.seed(v, f.target, []byte(f.content), apply)
		if err != nil {
			return changes, err
		}
		changes = append(changes, written...)
	}
	return changes, nil
}

// hasRepository asks git whether the vault folder itself holds a whole repository. Setting
// GIT_CEILING_DIRECTORIES to the project root and requiring the output ".git" prevents git from
// walking up to the parent project's .git when the vault's own .git is half-made.
func (m Maker) hasRepository() bool {
	env := append(append([]string{}, m.Env...), "GIT_CEILING_DIRECTORIES="+m.Root)
	out, err := platform.Run(filepath.Join(m.Root, VaultDirName), env, "git", "rev-parse", "--git-dir")
	return err == nil && strings.TrimSpace(out) == ".git"
}

// exclude adds the entry of the vault to the project's .git/info/exclude when it is not there.
func (m Maker) exclude(apply bool) ([]Change, error) {
	path := filepath.Join(m.Root, ".git", "info", "exclude")
	data, err := os.ReadFile(path)
	if err != nil && !platform.Missing(err) {
		return nil, err
	}
	if hasExcludeEntry(data) {
		return nil, nil
	}
	if apply {
		if err := ensureExclude(path); err != nil {
			return nil, err
		}
	}
	return []Change{{Path: m.relative(path), Action: ActionAppend}}, nil
}

// rootFile writes AGENTREADY.md when it is missing and keeps the generated one; a root file with
// other content is copied to state/backups and replaced (AR-REQ-0105).
func (m Maker) rootFile(apply bool) ([]Change, error) {
	generated, err := RootFile()
	if err != nil {
		return nil, err
	}
	v := filepath.Join(m.Root, VaultDirName)
	path := filepath.Join(v, "AGENTREADY.md")
	existing, err := os.ReadFile(path)
	if platform.Missing(err) {
		return m.seed(v, "AGENTREADY.md", generated, apply)
	}
	if err != nil {
		return nil, err
	}
	if bytes.Equal(existing, generated) {
		return nil, nil
	}
	// The copy is named after the content it holds: the same content replaced again is there
	// already, and another content gets a copy of its own.
	sum := sha256.Sum256(existing)
	name := "AGENTREADY." + hex.EncodeToString(sum[:6]) + ".md"
	change := Change{Path: m.relative(path), Action: ActionReplace, Backup: m.relative(filepath.Join(v, "state", "backups", name))}
	if !apply {
		return []Change{change}, nil
	}
	backup := filepath.Join(v, "state", "backups", name)
	if _, err := os.Stat(backup); platform.Missing(err) {
		if err := platform.AtomicWritePoint("init.root-file.backup", backup, existing, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := platform.AtomicWritePoint("vault.create.AGENTREADY.md", path, generated, 0o600); err != nil {
		return nil, err
	}
	return []Change{change}, nil
}

// memory writes the memory templates that are missing; the memory of the project is kept.
func (m Maker) memory(apply bool) ([]Change, error) {
	v := filepath.Join(m.Root, VaultDirName)
	var changes []Change
	for _, f := range memoryFiles {
		content, err := template("memory/" + f)
		if err != nil {
			return changes, err
		}
		written, err := m.seed(v, filepath.Join("memory", f), content, apply)
		if err != nil {
			return changes, err
		}
		changes = append(changes, written...)
	}
	return changes, nil
}

// seed writes the content to the vault when nothing is there — existing content is kept
// (AR-NFR-0005) — and says so; nothing written, nothing said.
func (m Maker) seed(vaultDir, target string, content []byte, apply bool) ([]Change, error) {
	path := filepath.Join(vaultDir, filepath.FromSlash(target))
	if _, err := os.Stat(path); err == nil {
		return nil, nil
	} else if !platform.Missing(err) {
		return nil, err
	}
	if apply {
		if err := platform.AtomicWritePoint("vault.create."+filepath.ToSlash(target), path, content, 0o600); err != nil {
			return nil, err
		}
	}
	return []Change{{Path: m.relative(path), Action: ActionCreate}}, nil
}

// renderRootFile fills the embedded AGENTREADY.md template with the given product names.
func renderRootFile(display, binary, vaultDir, skillPrefix string) ([]byte, error) {
	raw, err := template("AGENTREADY.md")
	if err != nil {
		return nil, err
	}
	replacer := strings.NewReplacer(
		"{{display}}", display,
		"{{binary}}", binary,
		"{{vault_dir}}", vaultDir,
		"{{skill_prefix}}", skillPrefix,
	)
	return []byte(replacer.Replace(string(raw))), nil
}

// RootFile is the root file of a vault as the engine generates it (07 §1.1), rendered from
// internal/brand so a rename is a one-file change (AR-REQ-0117).
func RootFile() ([]byte, error) {
	return renderRootFile(brand.DisplayName(), brand.Binary(), brand.VaultDir(), brand.SkillPrefix())
}
