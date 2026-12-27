// Package gitx runs git. Every call is an argument vector with a fixed, locale-free environment; nothing here parses
// human-oriented git output when a plumbing form exists.
package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// MinVersion is the oldest git release AgentReady supports. Everything AgentReady runs, such as
// `init -b`, `var GIT_COMMITTER_IDENT` and `update-ref` with an old value, exists in it.
const MinVersion = "2.34.0"

// Repo is a git working tree.
type Repo struct {
	Dir     string        // working directory for git
	Extra   []string      // extra environment, e.g. GIT_INDEX_FILE
	Git     string        // the program to run; empty means Program()
	Env     []string      // the whole environment in place of the process's, when not nil
	Timeout time.Duration // bounds one command; 0 means five minutes

	genuine bool
}

// PinnedGitEnv and PinnedGit2Env name the git program the hook shims fix, and the one to use when that is gone, so that
// a PATH given to one git command cannot put another git in its place.
const (
	PinnedGitEnv  = "AGENTREADY_PIN_GIT"
	PinnedGit2Env = "AGENTREADY_PIN_GIT2"
)

// Program is the git the engine runs: the pinned one, otherwise git on the PATH.
func Program() string {
	for _, k := range []string{PinnedGitEnv, PinnedGit2Env} {
		if p := platform.Getenv(k); filepath.IsAbs(p) && platform.Exists(p) {
			return p
		}
	}
	return "git"
}

// devNull is the null device as git itself names it on every system (git for Windows translates it).
const devNull = "/dev/null"

// Genuine reads the history as the commits themselves state it. Replacement objects, grafts and the commit-graph file
// lie in .git, where whoever can write there can use them to give a commit another parent; a decision about a protected
// branch must not follow them.
func (r Repo) Genuine() Repo {
	r.Extra = append(append([]string{}, r.Extra...), "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+devNull)
	r.genuine = true
	return r
}

// Error is a git command that exited non-zero.
type Error struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *Error) Error() string {
	return fmt.Sprintf("git %s: exit %d: %s", strings.Join(e.Args, " "), e.Code, strings.TrimSpace(e.Stderr))
}

// baseEnv makes git output stable and non-interactive. AGENTREADY_IN_ENGINE marks git commands the engine runs, so
// that a post-commit hook they trigger does not wait for the vault lock the engine holds; it allows nothing.
var baseEnv = []string{"LC_ALL=C", "LANG=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat", "GIT_EDITOR=true", "AGENTREADY_IN_ENGINE=1"}

// longPaths lets git on Windows handle paths longer than 260 characters in the engine's own commands, whatever the
// user's configuration says; elsewhere there is no such limit and nothing is added.
var longPaths = func() []string {
	if runtime.GOOS == "windows" {
		return []string{"-c", "core.longpaths=true"}
	}
	return nil
}()

// repoVars locate a repository. Inside a git hook they name the worktree that runs the hook; with an absolute
// GIT_INDEX_FILE, which git exports from a linked worktree, a git command in another repository (the vault) or in
// another worktree would read and write that worktree's index.
var repoVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"}

// inherited returns the environment for a git command in r.Dir: nil (the process environment) when it carries no
// repository variables or when they belong to r.Dir's own worktree, otherwise the process environment without them.
func (r Repo) inherited() []string {
	env := platform.Environ()
	gitDir, found := "", false
	for _, kv := range env {
		for _, k := range repoVars {
			if strings.HasPrefix(kv, k+"=") {
				found = true
				if k == "GIT_DIR" {
					gitDir = kv[len(k)+1:]
				}
			}
		}
	}
	if !found || (gitDir != "" && r.Dir != "" && sameGitDir(ownGitDir(r.Dir), gitDir)) {
		return nil
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		keep := true
		for _, k := range repoVars {
			if strings.HasPrefix(kv, k+"=") {
				keep = false
			}
		}
		if keep {
			out = append(out, kv)
		}
	}
	return out
}

// ownGitDir is the git directory of the worktree whose top level is dir: dir/.git, or the directory a .git file
// names. It is "" when dir is not a worktree's top level.
func ownGitDir(dir string) string {
	p := filepath.Join(dir, ".git")
	st, err := os.Stat(p)
	switch {
	case err != nil:
		return ""
	case st.IsDir():
		return p
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	g, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return ""
	}
	if !filepath.IsAbs(g) {
		g = filepath.Join(dir, g)
	}
	return g
}

// sameGitDir compares a worktree's git directory with an inherited GIT_DIR (relative to the process directory).
func sameGitDir(own, inherited string) bool {
	if own == "" {
		return false
	}
	if !filepath.IsAbs(inherited) {
		abs, err := filepath.Abs(inherited)
		if err != nil {
			return false
		}
		inherited = abs
	}
	a, err1 := filepath.EvalSymlinks(own)
	b, err2 := filepath.EvalSymlinks(inherited)
	if err1 != nil || err2 != nil {
		return filepath.Clean(own) == filepath.Clean(inherited)
	}
	return a == b
}

// Run runs git with the arguments and returns standard output with the trailing newline removed.
func (r Repo) Run(args ...string) (string, error) {
	out, err := r.RunBytes(nil, args...)
	return strings.TrimRight(string(out), "\n"), err
}

// RunBytes runs git with optional standard input and returns raw standard output.
func (r Repo) RunBytes(stdin []byte, args ...string) ([]byte, error) {
	prog, env, timeout := r.Git, r.Env, r.Timeout
	if prog == "" {
		prog = Program()
	}
	if env == nil {
		env = r.inherited()
	}
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	argv := append([]string{prog}, longPaths...)
	if r.genuine {
		argv = append(argv, "-c", "core.commitGraph=false")
	}
	c := platform.Cmd{Args: append(argv, args...), Dir: r.Dir, Env: env, Extra: append(append([]string{}, baseEnv...), r.Extra...), Timeout: timeout}
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	res, err := platform.Run(c)
	if err != nil {
		if errors.Is(err, platform.ErrNotFound) {
			return nil, core.M("AR-E0301", "{min}", MinVersion)
		}
		return nil, core.Internal(err)
	}
	if res.TimedOut {
		return res.Stdout, &Error{Args: args, Code: res.ExitCode, Stderr: "no answer within " + timeout.String()}
	}
	if res.ExitCode != 0 {
		return res.Stdout, &Error{Args: args, Code: res.ExitCode, Stderr: string(res.Stderr)}
	}
	return res.Stdout, nil
}

// Ok runs git and reports whether it exited zero; other failures are returned.
func (r Repo) Ok(args ...string) (bool, error) {
	_, err := r.Run(args...)
	if err == nil {
		return true, nil
	}
	if _, isGit := err.(*Error); isGit {
		return false, nil
	}
	return false, err
}

// Wrap turns a git failure into the catalog error AR-E0304.
func Wrap(err error) error {
	if err == nil {
		return nil
	}
	if ge, ok := err.(*Error); ok {
		return core.M("AR-E0304", "{cmd}", "git "+strings.Join(ge.Args, " "), "{reason}", Reason(ge.Stderr))
	}
	return err
}

// Reason is the line of git's output that says what went wrong: the first that is no hint or warning. ssh and a remote
// speak before git's own summary.
func Reason(stderr string) string {
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		if l != "" && !strings.HasPrefix(low, "hint:") && !strings.HasPrefix(low, "warning:") {
			return strings.TrimPrefix(l, "fatal: ")
		}
	}
	return "git gave no reason"
}

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// Version returns the installed git version, e.g. "2.47.1".
func Version() (string, error) {
	out, err := Repo{}.Run("version")
	if err != nil {
		return "", Wrap(err) // git reads the person's settings even for this, and names the line it cannot read
	}
	m := versionRE.FindStringSubmatch(out)
	if m == nil {
		return "", core.Internal(fmt.Errorf("unrecognised git version %q", out))
	}
	if m[3] == "" {
		m[3] = "0"
	}
	return m[1] + "." + m[2] + "." + m[3], nil
}

// VersionAtLeast compares dotted versions numerically.
func VersionAtLeast(have, want string) bool {
	h, w := strings.Split(have, "."), strings.Split(want, ".")
	for i := 0; i < 3; i++ {
		var a, b int
		if i < len(h) {
			a, _ = strconv.Atoi(h[i])
		}
		if i < len(w) {
			b, _ = strconv.Atoi(w[i])
		}
		if a != b {
			return a > b
		}
	}
	return true
}

// CheckVersion refuses a git older than MinVersion.
func CheckVersion() (string, error) {
	v, err := Version()
	if err != nil {
		return "", err
	}
	if !VersionAtLeast(v, MinVersion) {
		return v, core.M("AR-E0302", "{found}", v, "{min}", MinVersion)
	}
	return v, nil
}

// noWorkTree reports whether git found no working tree, as opposed to one it could not look at: a settings file it
// cannot read or a folder that belongs to someone else is a problem to name, not a missing project.
func (e *Error) noWorkTree() bool {
	return strings.Contains(e.Stderr, "not a git repository") || strings.Contains(e.Stderr, "must be run in a work tree")
}

// NoRepository reports whether git found no repository at all.
func NoRepository(err error) bool {
	ge, ok := err.(*Error)
	return ok && strings.Contains(ge.Stderr, "not a git repository")
}

// TopLevel returns the root of the working tree containing dir, or "" when dir is not in a repository. Any other
// failure of git is an error that names git's reason.
func TopLevel(dir string) (string, error) {
	key, cache := filepath.Clean(dir), cacheable(dir)
	if cache {
		if top, ok := cachedTopLevel(key); ok {
			return top, nil
		}
	}
	out, err := Repo{Dir: dir}.Run("rev-parse", "--show-toplevel")
	if err != nil {
		if ge, isGit := err.(*Error); isGit && ge.noWorkTree() {
			return "", nil
		}
		return "", Wrap(err)
	}
	if cache && out != "" {
		rememberTopLevel(key, out)
	}
	return out, nil
}

// CommonDir returns the absolute path of the repository's common git directory (shared by all worktrees).
func (r Repo) CommonDir() (string, error) {
	key, cache := filepath.Clean(r.Dir), len(r.Extra) == 0 && cacheable(r.Dir)
	if cache {
		if common, ok := cachedCommonDir(key); ok {
			return common, nil
		}
	}
	out, err := r.Run("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil && cache && out != "" {
		rememberCommonDir(key, out)
	}
	return out, Wrap(err)
}

// GitDir returns the absolute path of this worktree's git directory.
func (r Repo) GitDir() (string, error) {
	out, err := r.Run("rev-parse", "--path-format=absolute", "--git-dir")
	return out, Wrap(err)
}

// Head returns the commit at HEAD, or "" when the branch has no commit yet.
func (r Repo) Head() (string, error) {
	out, err := r.Run("rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		if _, isGit := err.(*Error); isGit {
			return "", nil
		}
		return "", err
	}
	return out, nil
}

// Branch returns the checked-out branch name, or "" when HEAD is detached.
func (r Repo) Branch() (string, error) {
	return r.headBranch()
}

// headBranch is the branch HEAD names, without refs/heads/. The full ref is asked for and cut here, because
// --short would answer "heads/<name>" when a tag of the same name exists.
func (r Repo) headBranch() (string, error) {
	out, err := r.Run("symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		if _, isGit := err.(*Error); isGit {
			return "", nil
		}
		return "", err
	}
	return strings.TrimPrefix(out, "refs/heads/"), nil
}

// RevParse resolves a revision to an object id; ok is false when it does not exist.
func (r Repo) RevParse(rev string) (oid string, ok bool, err error) {
	out, err := r.Run("rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		if _, isGit := err.(*Error); isGit {
			return "", false, nil
		}
		return "", false, err
	}
	return out, true, nil
}

// BranchExists reports whether refs/heads/<name> exists.
func (r Repo) BranchExists(name string) (bool, error) {
	_, ok, err := r.RevParse("refs/heads/" + name)
	return ok, err
}

// Config reads a configuration value; "" when unset.
func (r Repo) Config(key string) (string, error) {
	out, err := r.Run("config", "--get", key)
	if err != nil {
		if _, isGit := err.(*Error); isGit {
			return "", nil
		}
		return "", err
	}
	return out, nil
}

// HooksPath returns the absolute path of the folder git runs hooks from in this worktree. Unlike Config it says so when
// git cannot tell, for example because a configuration file is broken or the repository belongs to another user.
func (r Repo) HooksPath() (string, error) {
	out, err := r.Run("rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		return "", Wrap(err)
	}
	return filepath.Clean(filepath.FromSlash(out)), nil
}

// Identity returns the committer identity git would use (configuration or environment). Empty values mean git has
// none and a commit would fail.
func (r Repo) Identity() (name, email string, err error) {
	// user.useConfigOnly stops git from guessing an address from the host name: a commit in the owner's name
	// needs an identity they configured (or set in GIT_COMMITTER_* and EMAIL).
	out, err := r.Run("-c", "user.useConfigOnly=true", "var", "GIT_COMMITTER_IDENT")
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) {
			return "", "", nil
		}
		return "", "", err
	}
	lt, gt := strings.IndexByte(out, '<'), strings.IndexByte(out, '>')
	if lt < 0 || gt < lt {
		return "", "", nil
	}
	return strings.TrimSpace(out[:lt]), out[lt+1 : gt], nil
}

// Ident returns the author ("GIT_AUTHOR_IDENT") or committer ("GIT_COMMITTER_IDENT") identity the next commit
// gets, from the environment and configuration as git decides. Empty values mean git has none.
func (r Repo) Ident(which string) (name, email string, err error) {
	out, err := r.Run("-c", "user.useConfigOnly=true", "var", which)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) {
			return "", "", nil
		}
		return "", "", err
	}
	lt, gt := strings.IndexByte(out, '<'), strings.IndexByte(out, '>')
	if lt < 0 || gt < lt {
		return "", "", nil
	}
	return strings.TrimSpace(out[:lt]), out[lt+1 : gt], nil
}

// StatusEntry is one line of `git status --porcelain=v1 -z`.
type StatusEntry struct {
	XY   string
	Path string
}

// Status lists changed and untracked files, ignoring the paths for which skip returns true.
func (r Repo) Status(skip func(path string) bool) ([]StatusEntry, error) {
	out, err := r.RunBytes(nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, Wrap(err)
	}
	var list []StatusEntry
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		p := string(parts[i])
		if len(p) < 4 {
			continue
		}
		e := StatusEntry{XY: p[:2], Path: p[3:]}
		if e.XY[0] == 'R' || e.XY[0] == 'C' {
			i++ // the source path follows
		}
		if skip != nil && skip(e.Path) {
			continue
		}
		list = append(list, e)
	}
	return list, nil
}

// Position is where a working tree stands: its branch ("" when HEAD is detached), its commit ("" before the first
// one) and its changed and untracked files.
type Position struct {
	Branch, Head string
	Changes      []StatusEntry
}

// Position asks git once for what Branch, Head and Status would each ask for, using the branch header of
// `git status --porcelain=v2`. Entries are reported as Status reports them; skip works the same way.
func (r Repo) Position(skip func(path string) bool) (Position, error) {
	out, err := r.RunBytes(nil, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		return Position{}, Wrap(err)
	}
	var pos Position
	detached := false
	parts := bytes.Split(out, []byte{0})
	for i := 0; i < len(parts); i++ {
		p := string(parts[i])
		var e StatusEntry
		switch {
		case strings.HasPrefix(p, "# branch.oid "):
			if oid := p[len("# branch.oid "):]; oid != "(initial)" {
				pos.Head = oid
			}
			continue
		case strings.HasPrefix(p, "# branch.head "):
			if pos.Branch = p[len("# branch.head "):]; pos.Branch == "(detached)" {
				pos.Branch, detached = "", true
			}
			continue
		case strings.HasPrefix(p, "1 "): // 1 XY sub mH mI mW hH hI path
			f := strings.SplitN(p, " ", 9)
			if len(f) < 9 {
				continue
			}
			e = StatusEntry{XY: f[1], Path: f[8]}
		case strings.HasPrefix(p, "2 "): // 2 XY sub mH mI mW hH hI Xscore path, then the source path
			f := strings.SplitN(p, " ", 10)
			i++
			if len(f) < 10 {
				continue
			}
			e = StatusEntry{XY: f[1], Path: f[9]}
		case strings.HasPrefix(p, "u "): // u XY sub m1 m2 m3 mW h1 h2 h3 path
			f := strings.SplitN(p, " ", 11)
			if len(f) < 11 {
				continue
			}
			e = StatusEntry{XY: f[1], Path: f[10]}
		case strings.HasPrefix(p, "? "):
			e = StatusEntry{XY: "??", Path: p[2:]}
		default:
			continue
		}
		e.XY = strings.ReplaceAll(e.XY, ".", " ")
		if skip != nil && skip(e.Path) {
			continue
		}
		pos.Changes = append(pos.Changes, e)
	}
	if detached {
		// A branch may be named "(detached)"; only git's own answer tells the two apart.
		if pos.Branch, err = r.Branch(); err != nil {
			return Position{}, err
		}
	}
	return pos, nil
}

// Tree returns the tree of a commit.
func (r Repo) Tree(commit string) (string, error) {
	out, err := r.Run("rev-parse", "--verify", commit+"^{tree}")
	return out, Wrap(err)
}

// TreeEmpty reports whether the commit's tree has no entries. It works for SHA-1 and SHA-256 repositories alike,
// which a comparison with a fixed empty-tree object id would not.
func (r Repo) TreeEmpty(commit string) (bool, error) {
	out, err := r.Run("ls-tree", "--name-only", commit)
	if err != nil {
		return false, Wrap(err)
	}
	return out == "", nil
}

// RemoteHead returns the branch named by refs/remotes/<remote>/HEAD, or "".
func (r Repo) RemoteHead(remote string) (string, error) {
	out, err := r.Run("symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD")
	if err != nil {
		if _, isGit := err.(*Error); isGit {
			return "", nil
		}
		return "", err
	}
	return strings.TrimPrefix(out, "refs/remotes/"+remote+"/"), nil
}

// DefaultBranch resolves the branch to protect, first match wins: the remote's HEAD; init.defaultBranch when that
// branch exists; main; master; the checked-out branch. ok is false for a detached head with no match.
func (r Repo) DefaultBranch(remote string) (branch string, ok bool, err error) {
	head, err := r.Head()
	if err != nil {
		return "", false, err
	}
	cur, err := r.Branch()
	if err != nil {
		return "", false, err
	}
	if head == "" { // no commit yet: the checked-out (unborn) branch
		if cur != "" {
			return cur, true, nil
		}
		return "", false, nil
	}
	if b, err := r.RemoteHead(remote); err != nil {
		return "", false, err
	} else if b != "" {
		return b, true, nil
	}
	candidates := []string{}
	if d, err := r.Config("init.defaultBranch"); err != nil {
		return "", false, err
	} else if d != "" {
		candidates = append(candidates, d)
	}
	candidates = append(candidates, "main", "master")
	for _, c := range candidates {
		if ok, err := r.BranchExists(c); err != nil {
			return "", false, err
		} else if ok {
			return c, true, nil
		}
	}
	if cur != "" {
		return cur, true, nil
	}
	return "", false, nil
}

// UnbornBranch returns the branch HEAD points to when it has no commit (e.g. right after `git init`).
func (r Repo) UnbornBranch() (string, error) {
	return r.headBranch()
}

// CommitTree creates a commit object from a tree with the given parents and message, honouring the user's
// identity and signing settings, and returns its id.
func (r Repo) CommitTree(tree string, parents []string, message string) (string, error) {
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	out, err := r.RunBytes([]byte(message), args...)
	if err != nil {
		return "", Wrap(err)
	}
	return strings.TrimSpace(string(out)), nil
}

// UpdateRef sets ref to newOid only when it currently equals oldOid ("" means: must not exist).
func (r Repo) UpdateRef(ref, newOid, oldOid, reason string) error {
	if oldOid == "" {
		oldOid = strings.Repeat("0", len(newOid))
	}
	_, err := r.Run("update-ref", "-m", reason, ref, newOid, oldOid)
	return Wrap(err)
}

// Refs lists refs under a prefix with their object ids.
func (r Repo) Refs(prefix string) (map[string]string, error) {
	out, err := r.Run("for-each-ref", "--format=%(refname) %(objectname)", prefix)
	if err != nil {
		return nil, Wrap(err)
	}
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			m[f[0]] = f[1]
		}
	}
	return m, nil
}

// IsAncestor reports whether a is an ancestor of b.
func (r Repo) IsAncestor(a, b string) (bool, error) {
	return r.Ok("merge-base", "--is-ancestor", a, b)
}

// LsFiles lists tracked files (repository-relative, forward slashes).
func (r Repo) LsFiles() ([]string, error) {
	out, err := r.RunBytes(nil, "ls-files", "-z")
	if err != nil {
		return nil, Wrap(err)
	}
	var files []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			files = append(files, string(p))
		}
	}
	return files, nil
}

// LsWorkFiles lists tracked and untracked, non-ignored files (repository-relative, forward slashes).
func (r Repo) LsWorkFiles() ([]string, error) {
	out, err := r.RunBytes(nil, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, Wrap(err)
	}
	seen := map[string]bool{}
	var files []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 && !seen[string(p)] {
			seen[string(p)] = true
			files = append(files, string(p))
		}
	}
	return files, nil
}

// ShortOid returns the first seven characters of an object id.
func ShortOid(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}
