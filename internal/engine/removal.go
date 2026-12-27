package engine

import (
	"debug/buildinfo"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// Removing AgentReady from a computer ('uninstall --global'). The projects come first, because their hooks block when
// the program is gone; the program that runs comes last, so that whatever fails before can be repeated. A project's
// vault is never touched, and the approval key goes only when the person asks for that by name.

// installerNotes is where the install scripts note what they changed, in the person's folder: a word and a path on
// each line.
const installerNotes = "installer.txt"

// The words of the installer's notes.
const (
	noteStartupFile = "startup-file" // a startup file that got the PATH line
	noteCreatedFile = "created-file" // one that did not exist before
	notePathEntry   = "path-entry"   // a folder put on the user's PATH on Windows
)

// pathMark ends the line that scripts/install.sh adds to a startup file.
const pathMark = "# added by the AgentReady installer"

// Removal is what taking AgentReady off this computer would do, and afterwards what it did.
type Removal struct {
	Projects   []RemovalProject `json:"projects"`
	NotFound   []string         `json:"projects_not_found"` // known once, and not there now
	Searched   []SearchedFolder `json:"searched"`
	Programs   []string         `json:"programs"`
	Leftovers  []string         `json:"leftovers"`       // beside a program: what an update set aside or did not finish
	Locked     []string         `json:"programs_locked"` // in a folder that only an administrator can change
	ProgramsBy []string         `json:"programs_left"`   // called by a project's hooks, but where no installer puts them, or built in a source folder
	Path       []PathChange     `json:"path_changes"`
	PathKept   []PathChange     `json:"path_kept"`
	UserDir    string           `json:"user_folder"`
	Records    []string         `json:"records"`   // AgentReady's own notes in the user folder
	KeyFiles   []string         `json:"key_files"` // the approval key and what belongs to it
	DeleteKey  bool             `json:"delete_key"`
	ByHand     []string         `json:"by_hand"` // what only the person can do
	Failed     []string         `json:"failed"`
	SetAside   []string         `json:"set_aside"` // Windows does not delete a program that is in use: where its file is now

	env     Env
	created map[string]bool // startup files the installer made
	running string          // the program that runs, when it is one of Programs
}

// SearchedFolder is a folder the person asked to look in for projects.
type SearchedFolder struct {
	Folder   string   `json:"folder"`
	Projects int      `json:"projects"`
	Unsure   []string `json:"unsure,omitempty"` // repositories that git does not look into, each with why
}

// RemovalProject is one project AgentReady is set up in.
type RemovalProject struct {
	Root string `json:"root"`
	// HooksOnly says why AgentReady cannot open the project: then only its git hooks are taken out.
	HooksOnly string   `json:"hooks_only,omitempty"`
	Blockers  []string `json:"blockers,omitempty"`
	// Stuck says why git could go on refusing commits there after the removal, and StuckDo what a person can do.
	Stuck     string   `json:"stuck,omitempty"`
	StuckDo   string   `json:"-"`
	ToolFiles []string `json:"tool_files,omitempty"` // agent tool files that still call AgentReady, when only the hooks go
	Done      bool     `json:"done"`
	// Result is what the removal in the project did.
	Result *UninstallResult `json:"result,omitempty"`

	note projectNote
}

// PathChange is one place that puts a folder on PATH.
type PathChange struct {
	Folder string `json:"folder"`
	File   string `json:"file,omitempty"` // the startup file; empty for the PATH Windows keeps
	Why    string `json:"why,omitempty"`  // why it stays
}

// RemovalOptions are the flags of 'uninstall --global'.
type RemovalOptions struct {
	Search    []string // folders to look for more projects in
	DeleteKey bool
}

// ProgramDirs lists the folders where a copy of the program can be: where the install scripts put it, Go's own folder
// and every folder on PATH. Tests replace it, so that no test ever finds the copy of the person who runs it.
var ProgramDirs = programDirs

func programDirs(getenv func(string) string, installed []string) []string {
	home := homeDir(getenv)
	dirs := append([]string{}, installed...)
	add := func(parts ...string) {
		if parts[0] != "" {
			dirs = append(dirs, filepath.Join(parts...))
		}
	}
	add(getenv("AGENTREADY_INSTALL_DIR"))
	if runtime.GOOS == "windows" {
		add(getenv("LOCALAPPDATA"), brand.Binary, "bin")
	} else {
		add(home, ".local", "bin")
	}
	add(getenv("GOBIN"))
	for _, p := range filepath.SplitList(getenv("GOPATH")) {
		add(p, "bin")
	}
	add(home, "go", "bin")
	for _, p := range filepath.SplitList(getenv("PATH")) {
		add(strings.Trim(p, `"`))
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if k := sameFolder(filepath.Clean(d)); filepath.IsAbs(d) && !seen[k] { // never what a project's own folder holds
			seen[k] = true
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

func homeDir(getenv func(string) string) string {
	if runtime.GOOS == "windows" {
		return getenv("USERPROFILE")
	}
	return getenv("HOME")
}

// RunningProgram is the program that runs. Tests replace it.
var RunningProgram = platform.Executable

// AdminOf and CanDelete ask the system about administrator rights. Tests replace them, to run the same for every user.
var (
	AdminOf   = platform.AdminOf
	CanDelete = platform.CanDelete
)

// isProgram reports whether a file is an AgentReady program, by what the Go linker wrote into it. It is never run to
// find out, and a file that only has the name is somebody else's.
func isProgram(path string) bool {
	info, err := buildinfo.ReadFile(path)
	return err == nil && strings.HasSuffix(info.Path, "/cmd/"+brand.Binary) && strings.EqualFold(info.Main.Path, "github.com/afterleads/agentready")
}

func programName() string {
	if runtime.GOOS == "windows" {
		return brand.Binary + ".exe"
	}
	return brand.Binary
}

// PlanRemoval finds everything AgentReady has on this computer and changes nothing.
func PlanRemoval(env Env, opt RemovalOptions) (*Removal, error) {
	if env.Clock == nil {
		env.Clock = core.SystemClock{}
	}
	get := env.Getenv
	if get == nil {
		get = os.Getenv
	}
	// What names a session or a vault is meant for one project, not for all of them.
	env.Session, env.Vault = "", ""
	env.Getenv = func(k string) string {
		if k == "AGENTREADY_SESSION" || k == "AGENTREADY_VAULT" {
			return ""
		}
		return get(k)
	}
	userDir, err := platform.UserDir()
	if err != nil {
		return nil, core.Internal(err)
	}
	if who, home := AdminOf(homeDir(env.Getenv), env.Getenv); who != "" && (platform.SameFile(home, homeDir(env.Getenv)) || platform.IsDir(platform.UserDirIn(home))) {
		return nil, core.M("AR-E0128", "{user}", who)
	}
	r := &Removal{Projects: []RemovalProject{}, NotFound: []string{}, Programs: []string{}, ProgramsBy: []string{}, Path: []PathChange{},
		PathKept: []PathChange{}, UserDir: userDir, KeyFiles: []string{}, DeleteKey: opt.DeleteKey, ByHand: []string{}, Failed: []string{},
		Searched: []SearchedFolder{}, Leftovers: []string{}, Locked: []string{}, Records: []string{}, SetAside: []string{},
		env: env, created: map[string]bool{}}
	if _, err := gitx.CheckVersion(); err != nil { // without git nothing says which hooks a project runs
		return nil, err
	}
	files, folders := r.installerNotes(userDir)
	if err := r.findProjects(userDir, opt.Search); err != nil {
		return nil, err
	}
	lines := r.pathLines(files)
	put := append([]string{}, folders...) // where the installer put a program, also when this terminal does not have the folder
	for _, c := range lines {
		put = append(put, c.Folder)
	}
	r.findPrograms(put)
	r.findPathChanges(lines, folders)

	r.Records = ownRecords(userDir)
	for _, name := range []string{approval.KeyFile, approval.EvidenceKeyFile} {
		if p := filepath.Join(userDir, name); platform.Exists(p) {
			r.KeyFiles = append(r.KeyFiles, p)
		}
	}
	r.KeyFiles = append(r.KeyFiles, recordFiles(filepath.Join(userDir, remotesDir))...)
	return r, nil
}

// ownRecords lists the notes of the installer and of the projects. The user folder can be any folder (AGENTREADY_HOME),
// also one where the person keeps a "projects" folder of their own, so only what AgentReady wrote counts, file by file.
func ownRecords(userDir string) []string {
	out := []string{}
	if p := filepath.Join(userDir, installerNotes); isInstallerNotes(p) {
		out = append(out, p)
	}
	return append(out, recordFiles(filepath.Join(userDir, projectsDir))...)
}

// recordName is what AgentReady calls a record of one repository.
var recordName = regexp.MustCompile(`^[0-9a-f]{32}\.json$`)

func recordFiles(dir string) []string {
	out := []string{}
	for _, name := range platform.ListedNames(dir) {
		if p := filepath.Join(dir, name); recordName.MatchString(name) && platform.IsFile(p) {
			out = append(out, p)
		}
	}
	return out
}

func isInstallerNotes(p string) bool {
	b, err := platform.ReadFile(p, 1<<20)
	if err != nil || !platform.IsFile(p) {
		return false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		word, _, _ := strings.Cut(line, " ")
		if word != noteStartupFile && word != noteCreatedFile && word != notePathEntry {
			return false
		}
	}
	return true
}

// installerNotes reads what the install scripts noted.
func (r *Removal) installerNotes(userDir string) (files, folders []string) {
	b, err := platform.ReadFile(filepath.Join(userDir, installerNotes), 1<<20)
	if err != nil {
		return nil, nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		word, path, _ := strings.Cut(strings.TrimRight(line, "\r"), " ")
		if !filepath.IsAbs(path) {
			continue
		}
		switch word {
		case noteCreatedFile:
			r.created[path] = true
			files = append(files, path)
		case noteStartupFile:
			files = append(files, path)
		case notePathEntry:
			folders = append(folders, path)
		}
	}
	return files, folders
}

func (r *Removal) findProjects(userDir string, search []string) error {
	list := knownProjects(userDir)
	for _, s := range search {
		abs := s
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(r.env.Cwd, abs)
		}
		if rest, ok := strings.CutPrefix(filepath.ToSlash(s), "~/"); ok && !platform.Exists(abs) { // PowerShell passes ~ on as it is
			abs = filepath.Join(homeDir(r.env.Getenv), filepath.FromSlash(rest))
		}
		if !platform.IsDir(abs) {
			return core.M("AR-E0005", "{value}", s, "{name}", "--search", "{reason}", errNotDir.Error(), "{allowed}", "a folder that holds projects")
		}
		found, unsure, err := searchProjects(platform.Canonical(abs))
		if err != nil {
			return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
		}
		r.Searched = append(r.Searched, SearchedFolder{Folder: abs, Projects: len(found), Unsure: unsure})
		list = append(list, found...)
	}
	seen := map[string]bool{}
	missing := map[string]bool{}
	placed := map[string]bool{} // repositories of which a working folder is known
	for _, n := range list {
		if !platform.SameFile(n.Root, n.GitDir) {
			placed[sameFolder(platform.Canonical(n.GitDir))] = true
		}
	}
	for _, n := range list {
		k := n.key()
		if seen[k] || platform.SameFile(n.Root, n.GitDir) && placed[sameFolder(platform.Canonical(n.GitDir))] {
			continue
		}
		seen[k] = true
		if !platform.IsDir(n.GitDir) {
			missing[n.Root] = true
			continue
		}
		if p, ok := r.inspect(n); ok {
			r.Projects = append(r.Projects, p)
		}
	}
	// A project that runs hooks of AgentReady's which none of these removals takes out would go on being refused.
	own := map[string]bool{}
	for _, p := range r.Projects {
		for _, d := range p.note.folders().own {
			own[platform.Canonical(d)] = true
		}
	}
	for i := range r.Projects {
		p := &r.Projects[i]
		for _, d := range p.note.folders().foreign {
			if p.Stuck == "" && !own[platform.Canonical(d)] && len(shimsIn(d)) > 0 {
				p.Stuck = "it runs the git hooks in " + d + ", which call AgentReady and belong to no project in the list"
				p.StuckDo = "run 'git config --unset core.hooksPath' in that project (with --global when it is set for every repository), or name the project the hooks belong to with --search <folder>"
			}
		}
	}
	for m := range missing {
		r.NotFound = append(r.NotFound, m)
	}
	sort.Strings(r.NotFound)
	sort.Slice(r.Projects, func(i, j int) bool { return r.Projects[i].Root < r.Projects[j].Root })
	return nil
}

// open opens a project the way 'agentready uninstall' run in its folder would.
func (r *Removal) open(n projectNote) (*Engine, error) {
	env := r.env
	env.Cwd = n.Root
	if platform.IsDir(n.Vault) { // it can be in a subfolder, where nobody looks by himself
		env.Vault = n.Vault
	}
	e, err := Open(env)
	if err != nil {
		return nil, err
	}
	e.PolicyExempt, e.Human = true, true
	return e, nil
}

// inspect looks at a project; ok is false when nothing of AgentReady is set up in it.
func (r *Removal) inspect(n projectNote) (p RemovalProject, ok bool) {
	p = RemovalProject{Root: n.Root, note: n}
	e, err := r.open(n)
	if err != nil {
		f := n.folders()
		p.ToolFiles = toolCalls(n.Root) // also when the project has no hooks
		r.byHand(n.Root, f, p.ToolFiles)
		why := core.As(err)
		p.HooksOnly = why.What
		if !brokenVault[why.Code] {
			p.HooksOnly, p.Stuck, p.StuckDo = "", why.What+": "+why.Why, why.Do
		} else if f.unsure != nil {
			p.Stuck, p.StuckDo = stuck(f.unsure)
		}
		return p, p.Stuck != "" || len(f.left()) > 0
	}
	p.Root = e.V.Root
	f, m, err := e.hookFolders()
	if err != nil {
		p.Stuck, p.StuckDo = stuck(err)
		return p, true
	}
	a, aerr := e.adapterManifest()
	if len(f.left()) == 0 && e.State.Hooks == "" && aerr == nil && len(a.Tools) == 0 {
		return p, false
	}
	p.Blockers = e.UninstallBlockers()
	managed := map[string]bool{}
	if aerr == nil {
		for _, t := range a.Tools {
			for _, file := range t.Files {
				managed[file.Path] = true
			}
		}
	}
	var left []string // tool files that call AgentReady and that no adapter's record names
	for _, t := range toolCalls(p.Root) {
		if !managed[t] {
			left = append(left, t)
		}
	}
	if m.Engine != "" {
		r.ProgramsBy = append(r.ProgramsBy, filepath.FromSlash(m.Engine))
	}
	r.byHand(p.Root, f, left)
	return p, true
}

// stuck puts an error of git's into words for one project.
func stuck(err error) (why, do string) {
	ce := core.As(err)
	if errors.Is(err, errNoTree) {
		return err.Error(), "name the folder that holds the project with --search <folder>"
	}
	return "git cannot say which hooks it runs there (" + ce.Why + ")", ce.Do
}

func (r *Removal) byHand(root string, f hookFolders, tools []string) {
	for _, t := range tools {
		r.ByHand = append(r.ByHand, filepath.Join(root, filepath.FromSlash(t))+" calls AgentReady: take its hooks out, or the agent tool stops there")
	}
	r.callsByHand(root, managerCalls(root, f))
}

const takeLineOut = " calls AgentReady: take that line out, or git stops there"

func (r *Removal) callsByHand(root string, calls []string) {
	for _, call := range calls {
		if !filepath.IsAbs(filepath.FromSlash(call)) {
			call = filepath.Join(root, filepath.FromSlash(call))
		}
		if l := filepath.FromSlash(call) + takeLineOut; !slices.Contains(r.ByHand, l) {
			r.ByHand = append(r.ByHand, l)
		}
	}
}

// StuckProject is the first project that would go on refusing commits after the removal, or nil.
func (r *Removal) StuckProject() *RemovalProject {
	for i := range r.Projects {
		if r.Projects[i].Stuck != "" {
			return &r.Projects[i]
		}
	}
	return nil
}

func (r *Removal) findPrograms(installed []string) {
	seen := map[string]bool{}
	add := func(p, key string) {
		if !seen[sameFolder(key)] {
			seen[sameFolder(key)] = true
			r.Programs = append(r.Programs, p)
		}
	}
	// Folders where only an installer puts a program. Anywhere else, one in a source folder is somebody's own build.
	sure := map[string]bool{}
	for _, d := range ProgramDirs(func(k string) string {
		if k == "PATH" {
			return ""
		}
		return r.env.Getenv(k)
	}, installed) {
		sure[sameFolder(platform.Canonical(d))] = true
	}
	// take plans the file and, when it is a link, the program it leads to.
	take := func(p string) bool {
		real, err := filepath.EvalSymlinks(p)
		if err != nil || !isProgram(real) {
			return false
		}
		own := func(f string) bool {
			return sure[sameFolder(platform.Canonical(filepath.Dir(f)))] || !inSourceFolder(f, homeDir(r.env.Getenv))
		}
		if !own(p) { // also a link that somebody keeps in a repository
			r.ProgramsBy = append(r.ProgramsBy, p)
			if !platform.IsLink(p) {
				return false
			}
		} else if platform.IsLink(p) {
			add(p, filepath.Join(platform.Canonical(filepath.Dir(p)), filepath.Base(p)))
		}
		if own(real) {
			if platform.IsLink(p) {
				add(real, real)
			} else {
				add(p, real)
			}
		} else {
			r.ProgramsBy = append(r.ProgramsBy, real)
		}
		return true
	}
	for _, d := range ProgramDirs(r.env.Getenv, installed) {
		take(filepath.Join(d, programName()))
	}
	if p, err := RunningProgram(); err == nil && take(p) {
		for _, q := range r.Programs { // by the name it is planned under
			if platform.SameFile(p, q) && !platform.IsLink(q) {
				r.running = q
			}
		}
	}
	sort.Strings(r.Programs)
	left := []string{}
	for _, p := range r.ProgramsBy {
		if real := platform.Canonical(p); !seen[sameFolder(real)] && isProgram(real) {
			seen[sameFolder(real)] = true
			left = append(left, p)
		}
	}
	r.ProgramsBy = left
	// A file in a folder that only an administrator changes is named instead, before anything is removed.
	mine := []string{}
	for _, p := range r.Programs {
		if CanDelete(p) {
			mine = append(mine, p)
			continue
		}
		r.Locked = append(r.Locked, p)
		if p == r.running {
			r.running = ""
		}
	}
	r.Programs = mine
	folders := map[string]bool{}
	for _, p := range r.Programs {
		if d := filepath.Dir(p); !folders[d] {
			folders[d] = true
			for _, name := range platform.ListedNames(d) {
				if isLeftover(name) && platform.IsFile(filepath.Join(d, name)) {
					r.Leftovers = append(r.Leftovers, filepath.Join(d, name))
				}
			}
		}
	}
}

// inSourceFolder reports whether a file lies in the working tree of a repository. A home folder that is one itself, to
// keep settings in, does not count.
func inSourceFolder(p, home string) bool {
	for d := filepath.Dir(p); filepath.Dir(d) != d; d = filepath.Dir(d) {
		if platform.Exists(filepath.Join(d, ".git")) && !platform.SameFile(d, home) {
			return true
		}
	}
	return false
}

// leftover is what the install scripts and a removal on Windows call a program they set aside because it ran, or one
// they did not finish.
var leftover = regexp.MustCompile(`^agentready(\.exe)?\.(new|new\.[A-Za-z0-9]{6}|new\.[0-9a-f]{8}|old-x?[0-9a-f]{8})$`)

func isLeftover(name string) bool { return leftover.MatchString(name) }

// others lists what a program folder holds besides AgentReady.
func (r *Removal) others(folder string) []string {
	ours := map[string]bool{}
	for _, p := range append(append([]string{}, r.Programs...), r.Locked...) {
		ours[sameFolder(platform.Canonical(filepath.Dir(p)))+"/"+sameFolder(filepath.Base(p))] = true
	}
	var out []string
	for _, name := range platform.ListedNames(folder) {
		if !ours[sameFolder(platform.Canonical(folder))+"/"+sameFolder(name)] && !isLeftover(name) {
			out = append(out, name)
		}
	}
	return out
}

// pathLines finds the lines that the installer put into startup files. One that was changed since is named for the
// person.
func (r *Removal) pathLines(files []string) []PathChange {
	if runtime.GOOS == "windows" {
		return nil
	}
	var out []PathChange
	home := homeDir(r.env.Getenv)
	for _, f := range startupFiles(home, r.env.Getenv, files) {
		b, err := platform.ReadFile(f, 1<<24)
		if err != nil {
			if slices.Contains(files, f) && platform.Exists(f) {
				r.ByHand = append(r.ByHand, f+" cannot be read ("+reason(err)+"): it may hold a line that ends with \""+pathMark+"\"; take it out")
			}
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasSuffix(strings.TrimRight(line, "\r"), pathMark) {
				continue
			}
			if folder, ok := pathLineFolder(strings.TrimRight(line, "\r"), home); ok {
				out = append(out, PathChange{Folder: folder, File: f})
			} else {
				r.ByHand = append(r.ByHand, f+" has a line of the AgentReady installer that was changed since: take it out if you do not need it")
			}
		}
	}
	return out
}

// findPathChanges finds what put AgentReady's folder on PATH: on Windows the entries the installer noted and its own
// default folder, elsewhere the lines that end with its mark. A folder other programs need stays on PATH.
func (r *Removal) findPathChanges(lines []PathChange, folders []string) {
	add := func(c PathChange) {
		if o := r.others(c.Folder); len(o) > 0 {
			c.Why = "other programs are in that folder (" + few(o, 3) + ")"
			r.PathKept = append(r.PathKept, c)
			return
		}
		r.Path = append(r.Path, c)
	}
	if runtime.GOOS == "windows" {
		if d := r.env.Getenv("LOCALAPPDATA"); d != "" {
			folders = append(folders, filepath.Join(d, brand.Binary, "bin"))
		}
		seen := map[string]bool{}
		for _, f := range folders {
			k := platform.PathEntryKey(f, r.env.Getenv)
			if has, err := platform.UserPathHas(f); err == nil && has && !seen[k] {
				add(PathChange{Folder: f})
			}
			seen[k] = true
		}
		for _, p := range r.Programs {
			f := filepath.Dir(p)
			k := platform.PathEntryKey(f, r.env.Getenv)
			if has, err := platform.UserPathHas(f); err == nil && has && !seen[k] && len(r.others(f)) == 0 {
				r.PathKept = append(r.PathKept, PathChange{Folder: f, Why: "the installer did not put it there"})
			}
			seen[k] = true
		}
		return
	}
	for _, c := range lines {
		add(c)
	}
}

// startupFiles are the files the installer may have changed: those it noted, and the usual ones in case it could not.
func startupFiles(home string, getenv func(string) string, noted []string) []string {
	list := append([]string{}, noted...)
	if home != "" {
		for _, f := range []string{".profile", ".bash_profile", ".bash_login", ".bashrc", ".zshrc", ".kshrc", ".mkshrc"} {
			list = append(list, filepath.Join(home, f))
		}
		list = append(list, filepath.Join(home, ".config", "fish", "conf.d", brand.Binary+".fish"))
	}
	if z := getenv("ZDOTDIR"); filepath.IsAbs(z) {
		list = append(list, filepath.Join(z, ".zshrc"))
	}
	if x := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		list = append(list, filepath.Join(x, "fish", "conf.d", brand.Binary+".fish"))
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range list {
		if k := platform.Canonical(f); !seen[k] { // two names of one file are one file
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}

// pathLineFolder reads the folder out of a line that scripts/install.sh wrote, for a POSIX shell or for fish. ok is
// false when the line is not as the script writes it.
func pathLineFolder(line, home string) (folder string, ok bool) {
	if rest, found := strings.CutPrefix(line, `case ":${PATH:-}:" in *":`); found {
		quoted, tail, found := strings.Cut(rest, `:"*) ;; *) export PATH="`)
		if !found || tail != quoted+`${PATH:+:$PATH}" ;; esac `+pathMark {
			return "", false
		}
		if after, found := strings.CutPrefix(quoted, "$HOME/"); found {
			return filepath.Join(home, unescape(after, "\\\"$`")), true
		}
		return unescape(quoted, "\\\"$`"), strings.HasPrefix(quoted, "/")
	}
	if rest, found := strings.CutPrefix(line, "contains -- "); found {
		quoted, tail, found := strings.Cut(rest, " $PATH; or set -gx PATH ")
		if !found || tail != quoted+" $PATH "+pathMark {
			return "", false
		}
		base := ""
		if after, found := strings.CutPrefix(quoted, `"$HOME"`); found {
			base, quoted = home, after
		}
		if len(quoted) < 3 || quoted[0] != '\'' || quoted[len(quoted)-1] != '\'' {
			return "", false
		}
		return filepath.Join(base, unescape(quoted[1:len(quoted)-1], `\'`)), quoted[1] == '/'
	}
	return "", false
}

// unescape drops the backslash before each of the special characters.
func unescape(s, special string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(special, s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// few names the first entries of a list and counts the rest.
func few(list []string, n int) string {
	if len(list) <= n {
		return strings.Join(list, ", ")
	}
	return strings.Join(list[:n], ", ") + " and " + itoa(len(list)-n) + " more"
}

// Blocked lists the projects with work under way, each with what is.
func (r *Removal) Blocked() []string {
	var out []string
	for _, p := range r.Projects {
		if len(p.Blockers) > 0 {
			out = append(out, p.Root+" ("+strings.Join(p.Blockers, "; ")+")")
		}
	}
	return out
}

// Nothing reports whether there is nothing to remove.
func (r *Removal) Nothing() bool {
	return len(r.Projects) == 0 && len(r.Programs) == 0 && len(r.Locked) == 0 && len(r.Path) == 0 && (!r.DeleteKey || len(r.KeyFiles) == 0)
}

// Run removes what was planned. A project that fails, or that still has a hook of AgentReady's afterwards, stops it
// before the program goes; anything after that is repeated by running it again, or named in Failed for the person to
// delete.
func (r *Removal) Run() error {
	for i := range r.Projects {
		p := &r.Projects[i]
		if err := r.removeProject(p); err != nil {
			ce := core.As(err)
			return core.M("AR-E0124", "{path}", p.Root, "{reason}", ce.What, "{do}", ce.Do)
		}
		p.Done = true
	}
	// Only now, because one project can use the hooks folder of another.
	for _, p := range r.Projects {
		f := p.note.folders()
		if f.unsure != nil {
			why, do := stuck(f.unsure)
			return core.M("AR-E0124", "{path}", p.Root, "{reason}", why, "{do}", do)
		}
		if left := f.left(); len(left) > 0 {
			return core.M("AR-E0124", "{path}", p.Root, "{reason}", "its git hooks still call AgentReady ("+few(left, 3)+")", "{do}", "delete these files")
		}
	}
	// A hook of the person's own is back under its own name now, or back at all.
	r.ByHand = slices.DeleteFunc(r.ByHand, func(l string) bool { return strings.HasSuffix(l, takeLineOut) })
	for _, p := range r.Projects {
		if p.Result != nil {
			r.callsByHand(p.Root, p.Result.ManagerCalls)
		}
	}
	fail := func(what string, err error) { r.Failed = append(r.Failed, what+" ("+reason(err)+")") }
	r.removePathChanges(fail)
	for _, p := range r.Programs {
		if p != r.running {
			r.removeProgram(p, fail)
		}
	}
	files := append(append([]string{}, r.Leftovers...), ownRecords(r.UserDir)...) // the projects' records were written again by their removal
	if r.DeleteKey {
		files = append(append(files, r.KeyFiles...), recordFiles(filepath.Join(r.UserDir, remotesDir))...)
	}
	for _, f := range files { // each is one file of AgentReady's own; a folder goes only when nothing else is in it
		if err := platform.Remove(f); err != nil {
			fail(f, err)
		}
	}
	if r.running != "" {
		r.removeProgram(r.running, fail)
	}
	if runtime.GOOS == "windows" { // the installer's default folder is AgentReady's own
		if d := r.env.Getenv("LOCALAPPDATA"); d != "" {
			platform.RemoveEmptyDir(filepath.Join(d, brand.Binary, "bin"))
		}
	}
	for _, d := range []string{filepath.Join(r.UserDir, projectsDir), filepath.Join(r.UserDir, remotesDir), r.UserDir} {
		platform.RemoveEmptyDir(d)
	}
	if len(r.Failed) > 0 {
		return core.M("AR-E0126", "{paths}", strings.Join(r.Failed, "; "))
	}
	return nil
}

// removeProgram deletes a program that is still AgentReady: the file can be another one than when the person read the
// list.
func (r *Removal) removeProgram(p string, fail func(string, error)) {
	if real, err := filepath.EvalSymlinks(p); err == nil && !isProgram(real) {
		fail(p, errors.New("it is not AgentReady any more"))
		return
	}
	aside, err := platform.RemoveProgram(p)
	if err != nil {
		fail(p, err)
	}
	if aside != "" {
		r.SetAside = append(r.SetAside, aside)
	}
}

func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func (r *Removal) removeProject(p *RemovalProject) error {
	if p.HooksOnly != "" {
		res, err := p.TakeOut()
		p.Result = res
		return err
	}
	e, err := r.open(p.note)
	if err != nil {
		return err
	}
	p.Result, err = e.Uninstall(false)
	return err
}

func (r *Removal) removePathChanges(fail func(string, error)) {
	done := map[string]bool{}
	for _, c := range r.Path {
		if c.File == "" {
			if err := platform.UserPathDrop(c.Folder); err != nil {
				fail("the entry "+c.Folder+" of your PATH", err)
			}
			continue
		}
		if done[c.File] {
			continue
		}
		done[c.File] = true
		if err := r.dropPathLines(c.File); err != nil {
			fail("the PATH line in "+c.File, err)
		}
	}
}

// dropPathLines takes the planned lines out of a startup file and keeps every other byte. A file that the installer
// made and that holds nothing else is deleted.
func (r *Removal) dropPathLines(file string) error {
	drop := map[string]bool{}
	for _, c := range r.Path {
		if c.File == file {
			drop[c.Folder] = true
		}
	}
	b, err := platform.ReadFile(file, 1<<24)
	if err != nil {
		return err
	}
	var keep []string
	for _, line := range strings.Split(string(b), "\n") {
		if l := strings.TrimRight(line, "\r"); strings.HasSuffix(l, pathMark) {
			if folder, ok := pathLineFolder(l, homeDir(r.env.Getenv)); ok && drop[folder] {
				continue
			}
		}
		keep = append(keep, line)
	}
	rest := strings.Join(keep, "\n")
	if strings.TrimSpace(rest) == "" && (r.created[file] || filepath.Base(file) == brand.Binary+".fish") && !platform.IsLink(file) {
		return platform.Remove(file)
	}
	return platform.RewriteFile(file, []byte(rest))
}
