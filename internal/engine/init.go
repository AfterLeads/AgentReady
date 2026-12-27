package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/detect"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/vault"
)

// InitOptions are the flags of init.
type InitOptions struct {
	Mode     string // "", new, existing
	Adapters []string
	NoHooks  bool
	DryRun   bool
}

// InitReport describes what init found and did.
type InitReport struct {
	Root          string        `json:"root"`
	Vault         string        `json:"vault"`
	Mode          string        `json:"mode"`
	DefaultBranch string        `json:"default_branch"`
	CreateRepo    bool          `json:"create_repository"`
	RootCommit    bool          `json:"root_commit"`
	Resumed       bool          `json:"resumed"`
	DryRun        bool          `json:"dry_run"`
	Detected      detect.Result `json:"detected"`
	Writes        []string      `json:"writes,omitempty"`
	NoChanges     bool          `json:"no_changes"`
	Done          []string      `json:"steps_done"`
	Skipped       []string      `json:"steps_skipped"`
	Next          []string      `json:"next"`
	Notes         []string      `json:"notes,omitempty"` // what the adapters have to say about their install
	// Settings says what happened to a config.yaml that was missing in a vault that has history.
	Settings string `json:"settings,omitempty"`
	// Remotes are the remotes protected branches follow, trusted at the first use: name → address.
	Remotes map[string]string `json:"trusted_remotes,omitempty"`
}

// InitSteps are the recorded steps in order.
var InitSteps = []string{"exclude", "root-commit", "config", "root-file", "memory", "kit", "hooks", "adapters", "vault-commit"}

// HookInstaller installs the git hooks; set by the hooks feature. Nil means hooks are not available in this build.
var HookInstaller func(t *Tx) error

// AdapterInstaller installs one adapter; set by the adapter feature.
var AdapterInstaller func(t *Tx, tool string) ([]string, error)

// KitInstaller writes the kit (skills and agent roles) into the vault; set by the kit feature.
var KitInstaller func(t *Tx) error

// projectHasFiles reports whether the folder holds anything besides .git and the vault directory.
func projectHasFiles(root string) (bool, error) {
	entries, err := platform.ListDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, e := range entries {
		if e.Name() != ".git" && e.Name() != brand.VaultDir {
			return true, nil
		}
	}
	return false, nil
}

// Init creates or completes the vault of the project in env.Cwd.
func Init(env Env, opt InitOptions) (*InitReport, error) {
	if env.Clock == nil {
		env.Clock = core.SystemClock{}
	}
	if _, err := gitx.CheckVersion(); err != nil {
		return nil, err
	}
	if opt.Mode != "" && opt.Mode != "new" && opt.Mode != "existing" {
		return nil, core.M("AR-E0005", "{value}", opt.Mode, "{name}", "--mode", "{reason}", "the mode is new or existing", "{allowed}", "new, existing")
	}
	top, err := gitx.TopLevel(env.Cwd)
	if err != nil {
		return nil, err
	}
	rep := &InitReport{DryRun: opt.DryRun, Done: []string{}, Skipped: []string{}}
	root := top
	if root == "" {
		root, err = filepath.Abs(env.Cwd)
		if err != nil {
			return nil, core.Internal(err)
		}
		rep.CreateRepo = true
	} else {
		r, _, err := vault.Locate(env.Cwd, "")
		if err != nil {
			return nil, err
		}
		root = r
	}
	vdir := filepath.Join(root, brand.VaultDir)
	if env.Vault != "" {
		vdir, _ = filepath.Abs(env.Vault)
	}
	rep.Root, rep.Vault = root, vdir
	repo := gitx.Repo{Dir: root}
	if rep.CreateRepo || !platform.Exists(filepath.Join(vdir, "state", "VERSION")) { // one that is set up goes on, wherever it is
		if err := checkPlace(env, root, !rep.CreateRepo, opt.Mode != ""); err != nil {
			return nil, err
		}
	}

	// Detection: mode, default branch, identity. Nothing is written before this block ends.
	files, err := projectHasFiles(root)
	if err != nil {
		return nil, core.Internal(err)
	}
	head := ""
	if !rep.CreateRepo {
		if head, err = repo.Head(); err != nil {
			return nil, err
		}
	}
	mode := "existing"
	emptyTree := false
	if head != "" {
		if emptyTree, err = repo.TreeEmpty(head); err != nil {
			return nil, err
		}
	}
	if !files && (head == "" || emptyTree) {
		mode = "new"
	}
	if files && head == "" {
		return nil, core.M("AR-E0306")
	}
	var prior *state.Snapshot
	if platform.Exists(filepath.Join(vdir, "state", "VERSION")) {
		if v, err := vault.Open(env.Cwd, env.Vault, env.Clock); err == nil {
			if s, err := state.Rebuild(eventlog.Log{Dir: v.Path("state", "events"), Clock: env.Clock}); err == nil && s.Mode != "" {
				prior = s
				rep.Resumed = true
			}
		} else if ce := core.As(err); ce != nil && ce.Code != "AR-E0102" {
			return nil, err
		}
	}
	if prior != nil {
		mode = prior.Mode
	} else if opt.Mode != "" && opt.Mode != mode {
		return nil, core.M("AR-E0307", "{detected}", mode, "{asked}", opt.Mode)
	}
	rep.Mode = mode
	switch {
	case prior != nil:
		rep.DefaultBranch = prior.DefaultBranch
	case rep.CreateRepo:
		d, err := repo.Config("init.defaultBranch")
		if err != nil {
			return nil, err
		}
		if d == "" {
			d = "main"
		}
		rep.DefaultBranch = d
	default:
		cfgRemote := "origin"
		b, ok, err := repo.DefaultBranch(cfgRemote)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, core.M("AR-E0308")
		}
		rep.DefaultBranch = b
	}
	rep.RootCommit = head == "" && (prior == nil || !hasStep(prior, "root-commit"))
	if rep.RootCommit {
		name, email, err := repo.Identity()
		if err != nil {
			return nil, err
		}
		if name == "" || email == "" {
			return nil, core.M("AR-E0305")
		}
	}
	rep.Detected = detect.Detect(root)
	if opt.DryRun {
		rep.Writes = plannedWrites(rep, vdir, prior, opt)
		rep.Next = []string{"agentready init" + modeFlag(opt.Mode)}
		return rep, nil
	}

	// Repository and vault.
	if rep.CreateRepo {
		if err := platform.MkdirAll(root); err != nil {
			return nil, core.M("AR-E0106", "{path}", root, "{reason}", err.Error())
		}
		if _, err := repo.Run("init", "-q", "-b", rep.DefaultBranch); err != nil {
			return nil, gitx.Wrap(err)
		}
	}
	v := &vault.Vault{Root: root, Dir: vdir, Clock: env.Clock}
	for _, d := range vault.Dirs {
		if err := platform.MkdirAll(v.Path(filepath.FromSlash(d))); err != nil {
			return nil, core.M("AR-E0106", "{path}", v.Path(d), "{reason}", err.Error())
		}
	}
	history, err := v.HasHistory()
	if err != nil {
		return nil, err
	}
	if !history {
		if err := v.InitRepo(); err != nil {
			return nil, err
		}
		if prior != nil {
			rep.Notes = append(rep.Notes, "the history in "+v.Path(".git")+" was missing or damaged; AgentReady records its changes there again")
		}
	}
	if !platform.Exists(v.Path(".gitignore")) {
		if err := v.Write(".gitignore", []byte(strings.Join(vault.Ignored, "\n")+"\n")); err != nil {
			return nil, err
		}
	}
	if !platform.Exists(v.Path("state", "VERSION")) {
		if err := v.Write("state/VERSION", []byte("1\n")); err != nil {
			return nil, err
		}
	}
	if !platform.Exists(v.Path("state", "counters.json")) {
		if err := v.WriteJSON("state/counters.json", vault.Counters{}); err != nil {
			return nil, err
		}
	}
	if !platform.Exists(v.Path("config.yaml")) {
		if b, saved := lastSettings(v); b != nil {
			if err := v.Write("config.yaml", b); err != nil {
				return nil, err
			}
			rep.Settings = "config.yaml was missing. The version that AgentReady saved last is back" + saved
		}
	}
	if !platform.Exists(v.Path("config.yaml")) {
		if prior != nil {
			rep.Settings = "config.yaml was missing, and AgentReady's history has none. It is new, with the default settings: look through it, or run 'agentready ui'"
		}
		cfg := config.Defaults()
		cfg.Project.Name = filepath.Base(root)
		cfg.Project.Projects[0].Types = append([]string{}, rep.Detected.Types...)
		cfg.Gates = rep.Detected.Gates
		cfg.GateProfiles = detect.Profiles(cfg.Gates)
		if len(cfg.Gates) == 0 {
			cfg.Gates, cfg.GateProfiles = HygieneGates()
		}
		if err := v.Write("config.yaml", RenderConfig(cfg)); err != nil {
			return nil, err
		}
	}
	// What was lost is still to be told when init stops here, so the next run finds it missing again.
	stopped := func(err error) (*InitReport, error) {
		if rep.Settings != "" {
			_ = os.Remove(v.Path("config.yaml"))
		}
		return nil, err
	}
	e, err := Open(Env{Cwd: root, Vault: env.Vault, Getenv: env.Getenv, Clock: env.Clock, Random: env.Random, Session: env.Session})
	if err != nil {
		return stopped(err)
	}
	// init never adopts the policy: the person adjusts the gates detection proposed, and may choose a profile, before
	// the first changing command adopts config.yaml as it then is (docs/requests.md). Running init again on a vault
	// whose config.yaml is weaker than the approved policy continues the setup and leaves the policy alone.
	e.PolicyExempt = true
	err = e.MutateDuringStop("init", func(t *Tx) error {
		s := e.State
		if s.Mode == "" {
			if err := t.Emit(eventlog.Event{Type: "vault.initialised", Data: map[string]any{"mode": mode, "default_branch": rep.DefaultBranch, "engine": brand.Version}}); err != nil {
				return err
			}
		}
		step := func(name string, fn func() (bool, error)) error {
			if hasStep(s, name) {
				return nil
			}
			did, err := fn()
			if err != nil {
				return err
			}
			if !did {
				rep.Skipped = append(rep.Skipped, name)
				return nil
			}
			rep.Done = append(rep.Done, name)
			return t.Emit(eventlog.Event{Type: "init.step.completed", Data: map[string]any{"step": name}})
		}
		if err := step("exclude", func() (bool, error) { return true, e.addExclude() }); err != nil {
			return err
		}
		if err := step("root-commit", func() (bool, error) {
			if !rep.RootCommit {
				return true, nil
			}
			return true, e.rootCommit(rep.DefaultBranch)
		}); err != nil {
			return err
		}
		if _, ok := s.Protected[rep.DefaultBranch]; !ok {
			base, _, err := repo.RevParse("refs/heads/" + rep.DefaultBranch)
			if err != nil {
				return err
			}
			if err := t.Emit(eventlog.Event{Type: "protection.started", Subject: map[string]string{"branch": rep.DefaultBranch}, Data: map[string]any{"base": base}}); err != nil {
				return err
			}
		}
		if err := step("config", func() (bool, error) { return true, nil }); err != nil {
			return err
		}
		if err := step("root-file", func() (bool, error) { return true, e.WriteRootFile() }); err != nil {
			return err
		}
		if err := step("memory", func() (bool, error) { return true, e.writeMemoryTemplates() }); err != nil {
			return err
		}
		if err := step("kit", func() (bool, error) {
			if KitInstaller == nil {
				return false, nil
			}
			return true, KitInstaller(t)
		}); err != nil {
			return err
		}
		if err := step("hooks", func() (bool, error) {
			if opt.NoHooks || HookInstaller == nil {
				return false, nil
			}
			return true, HookInstaller(t)
		}); err != nil {
			return err
		}
		if err := step("adapters", func() (bool, error) {
			if len(opt.Adapters) == 0 {
				return false, nil
			}
			if AdapterInstaller == nil {
				return false, core.M("AR-E0005", "{value}", strings.Join(opt.Adapters, ","), "{name}", "--adapters", "{reason}", "this build has no adapters", "{allowed}", "none")
			}
			for _, tool := range opt.Adapters {
				notes, err := AdapterInstaller(t, tool)
				if err != nil {
					return false, err
				}
				rep.Notes = append(rep.Notes, notes...)
			}
			return true, nil
		}); err != nil {
			return err
		}
		if err := e.trustOnFirstUse(t); err != nil {
			return err
		}
		t.Commit("init: vault " + mode + " project, protecting " + rep.DefaultBranch)
		return nil
	})
	if err != nil {
		return stopped(err)
	}
	rep.NoChanges = rep.Resumed && len(rep.Done) == 0 && rep.Settings == "" && history
	rep.Remotes = e.State.Remotes
	rep.Next = []string{}
	unconfirmed, own := false, false
	for _, g := range e.Cfg.Gates {
		unconfirmed = unconfirmed || g.Confirm
		own = own || !strings.HasPrefix(g.Run, "builtin:")
	}
	switch {
	case !own: // only the built-in repository checks, or none
		rep.Next = append(rep.Next, "once the project has code, add its checks (build, tests) under gates: in "+brand.VaultDir+"/config.yaml, or with 'agentready ui'")
	case unconfirmed:
		rep.Next = append(rep.Next, "review "+brand.VaultDir+"/config.yaml and confirm the proposed gates, or use 'agentready ui'")
	}
	rep.Next = append(rep.Next, "agentready status")
	if opt.NoHooks || HookInstaller == nil {
		rep.Next = append(rep.Next, "agentready hooks install")
	}
	return rep, nil
}

// lastSettings is the newest config.yaml in the vault's history that can be used, and when it was saved, as the end of a
// sentence. A file that was lost must not come back as the defaults: those would quietly drop the person's checks and
// their profile.
func lastSettings(v *vault.Vault) (text []byte, saved string) {
	// Where a part of the history is damaged, git lists what comes before that part, and fails.
	out, _ := v.Repo().Run("log", "--diff-filter=AM", "--format=%H %cs", "--", "config.yaml")
	for _, line := range append(strings.Split(out, "\n"), "HEAD") {
		rev, day, _ := strings.Cut(line, " ")
		if rev == "" {
			continue
		}
		if b, ok, err := v.Show(rev, "config.yaml"); err == nil && ok {
			if _, err := config.Parse(b); err == nil {
				if day != "" {
					day = ", from " + day
				}
				return b, day
			}
		}
	}
	return nil, ""
}

func modeFlag(m string) string {
	if m == "" {
		return ""
	}
	return " --mode " + m
}

func hasStep(s *state.Snapshot, step string) bool {
	for _, x := range s.InitSteps {
		if x == step {
			return true
		}
	}
	return false
}

// addExclude keeps the vault out of the product repository through .git/info/exclude (no tracked file changes).
func (e *Engine) addExclude() error {
	common, err := e.Repo.CommonDir()
	if err != nil {
		return err
	}
	p := filepath.Join(common, "info", "exclude")
	b, _ := os.ReadFile(p)
	line := "/" + brand.VaultDir + "/"
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	text := string(b)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "# AgentReady vault (its own repository)\n" + line + "\n"
	if err := platform.MkdirAll(filepath.Dir(p)); err != nil {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	return platform.WriteFile(p, []byte(text), 0o644)
}

// rootCommit places an empty commit on the default branch, whatever the index holds.
func (e *Engine) rootCommit(branch string) error {
	tree, err := e.Repo.Run("mktree")
	if err != nil {
		return gitx.Wrap(err)
	}
	oid, err := e.Repo.CommitTree(tree, nil, "chore(repo): initial commit\n")
	if err != nil {
		return err
	}
	return e.Repo.UpdateRef("refs/heads/"+branch, oid, "", "agentready: root commit")
}

// plannedWrites lists, for a dry run, everything init would create or change, in the order it would: the project
// repository and its root commit, the exclude entry, the vault's files and folders, and the git hooks. Files that
// exist already are left out, because init never rewrites them.
func plannedWrites(rep *InitReport, vdir string, prior *state.Snapshot, opt InitOptions) []string {
	var out []string
	add := func(what string) { out = append(out, what) }
	rel := func(p string) string {
		r, err := filepath.Rel(rep.Root, p)
		if err != nil {
			return p
		}
		return filepath.ToSlash(r)
	}
	missing := func(p string) bool { return !platform.Exists(p) }
	if rep.CreateRepo {
		add(".git/ (a new git repository on " + rep.DefaultBranch + ")")
	}
	if rep.RootCommit {
		add("an empty root commit on " + rep.DefaultBranch)
	}
	if prior == nil || !hasStep(prior, "exclude") {
		add(".git/info/exclude (the line /" + brand.VaultDir + "/)")
	}
	v := rel(vdir)
	if missing(filepath.Join(vdir, ".git")) {
		add(v + "/.git/ (the vault's own repository)")
	}
	for _, f := range []string{".gitignore", "config.yaml", "state/VERSION", "state/counters.json"} {
		if missing(filepath.Join(vdir, filepath.FromSlash(f))) {
			if f == "config.yaml" {
				if b, _ := lastSettings(&vault.Vault{Dir: vdir}); b != nil {
					add(v + "/" + f + " (the version AgentReady saved last)")
					continue
				}
			}
			add(v + "/" + f)
		}
	}
	add(v + "/AGENTREADY.md")
	add(v + "/state/events/ (the worklog) and " + v + "/state/state.json")
	names := make([]string, 0, len(MemoryTemplates))
	for name := range MemoryTemplates {
		if missing(filepath.Join(vdir, "memory", name)) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		add(v + "/memory/" + n)
	}
	for _, d := range vault.Dirs {
		if missing(filepath.Join(vdir, filepath.FromSlash(d))) {
			add(v + "/" + d + "/")
		}
	}
	if KitInstaller != nil && (prior == nil || !hasStep(prior, "kit")) {
		add(v + "/kit/ (skills and agent roles)")
	}
	if !opt.NoHooks && HookInstaller != nil && (prior == nil || !hasStep(prior, "hooks")) {
		add(".git/hooks/ (the AgentReady git hooks)")
	}
	for _, a := range opt.Adapters {
		add("the " + a + " adapter's files")
	}
	return out
}

// HygieneGates are the gates init writes when detection finds no command to run, as in a new project with no code
// yet: the built-in repository checks and the secrets scan, which need no toolchain. Without them a task could name no
// gate, so the agent could not finish a plan, and only a human may add gates. The human adds the project's build and
// test commands beside them once they exist. They are built in, so they need no confirmation.
func HygieneGates() ([]config.Gate, config.GateProfiles) {
	g := func(id, run, tag string) config.Gate { return config.Gate{ID: id, Run: run, Tags: []string{tag}} }
	gates := []config.Gate{
		g("files", "builtin:files", "hygiene"),
		g("conflicts", "builtin:conflicts", "hygiene"),
		g("portability", "builtin:portability", "hygiene"),
		g("text", "builtin:text", "hygiene"),
		g("secrets", "builtin:secrets", "security"),
	}
	all := func() []string { return []string{"files", "conflicts", "portability", "text", "secrets"} }
	return gates, config.GateProfiles{Task: []string{"files", "conflicts", "secrets"}, Feature: all(), Merge: all(),
		Phase: all(), Stop: []string{}, Release: all()}
}
