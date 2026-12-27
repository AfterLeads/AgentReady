package engine

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/platform"
)

// EngineEnv names the variable that overrides the engine path written into the hook shims. Packagers set it when the
// binary is reached through a stable path (a symlink that survives upgrades); without it the running binary's own
// path is used.
const EngineEnv = "AGENTREADY_ENGINE"

// InEngineEnv is set on every git command the engine runs. It is never trusted to allow anything: it only keeps a
// post-commit hook from taking the vault lock that the engine already holds.
const InEngineEnv = "AGENTREADY_IN_ENGINE"

const hooksManifestFile = "state/hooks.json"

// HookManifest records what was installed, so that status and doctor can tell a shim that changed from one that
// is missing.
type HookManifest struct {
	Engine string `json:"engine"`
	Dir    string `json:"dir"`
	// Earlier are other folders the hooks were written to before core.hooksPath changed. Git runs them again when it
	// changes back, so uninstall looks there, too.
	Earlier []string            `json:"earlier_dirs,omitempty"`
	Hooks   map[string]HookFile `json:"hooks"`
	At      string              `json:"installed_at"`
}

// HookFile is one installed shim.
type HookFile struct {
	Hash    string `json:"hash"`
	Chained bool   `json:"chained,omitempty"`
}

// HookState is one hook as status reports it.
type HookState struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	State   string `json:"state"` // ok, missing, modified, engine-missing
	Chained bool   `json:"chained,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// HooksStatus is the result of hooks status, install and repair.
type HooksStatus struct {
	Dir       string            `json:"dir"`
	Engine    string            `json:"engine"`
	Installed bool              `json:"installed"`
	Healthy   bool              `json:"healthy"`
	Hooks     []HookState       `json:"hooks"`
	Shadowed  string            `json:"shadowed_by,omitempty"` // core.hooksPath, when git reads another directory
	Managers  []hooks.Manager   `json:"managers,omitempty"`
	Snippets  []string          `json:"snippets,omitempty"`
	Warnings  []string          `json:"warnings,omitempty"`
	Chained   []string          `json:"chained,omitempty"`
	Replaced  []string          `json:"replaced,omitempty"`
	Bases     map[string]string `json:"protection_bases,omitempty"`
	Remotes   []RemoteView      `json:"remotes,omitempty"` // whether protected branches may follow each remote
}

func init() {
	HookInstaller = func(t *Tx) error {
		_, err := t.e.installHooks(t, false)
		return err
	}
	DoctorChecks = append(DoctorChecks, func(e *Engine, fix bool) []Check { return []Check{e.hooksCheck(fix)} })
}

func (e *Engine) getenv(k string) string {
	if e.Env.Getenv == nil {
		return os.Getenv(k)
	}
	return e.Env.Getenv(k)
}

// EnginePath is the absolute path the shims call.
func (e *Engine) EnginePath() (string, error) {
	p := e.getenv(EngineEnv)
	if p == "" {
		x, err := platform.Executable()
		if err != nil {
			return "", core.Internal(err)
		}
		p = x
	}
	if !filepath.IsAbs(p) {
		return "", core.M("AR-E0958", "{path}", p, "{why}", EngineEnv+" must be an absolute path", "{do}", "set it to the absolute path of the agentready binary")
	}
	return filepath.Clean(p), nil
}

// shimEngine is the engine path as written into a shim (forward slashes, which git's shell understands everywhere).
func shimEngine(p string) string { return filepath.ToSlash(p) }

// hooksDir finds where git reads hooks for this repository. shadowed is core.hooksPath when it points to a tracked
// directory of the working tree that AgentReady must not change; the shims then go to the repository's own hooks
// directory and the manager has to call AgentReady.
func (e *Engine) hooksDir() (dir, shadowed string, err error) {
	common, err := e.Repo.CommonDir()
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(e.Repo.Dir, common)
	}
	own := filepath.Join(common, "hooks")
	hp, err := e.Repo.Config("core.hooksPath")
	if err != nil || hp == "" {
		return own, "", err
	}
	abs := hp
	if strings.HasPrefix(hp, "~/") {
		if home, herr := os.UserHomeDir(); herr == nil {
			abs = filepath.Join(home, hp[2:])
		}
	}
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(e.Repo.Dir, abs)
	}
	abs = filepath.Clean(abs)
	if filepath.Clean(abs) == filepath.Clean(own) {
		return own, "", nil
	}
	if !platform.Within(e.Repo.Dir, abs) || platform.Within(common, abs) {
		if platform.Within(common, abs) {
			return abs, "", nil
		}
		return "", "", core.M("AR-E0958", "{path}", abs, "{why}", "core.hooksPath points outside this repository; hooks there are shared with other repositories and AgentReady installs nothing there without the human",
			"{do}", "a human unsets it (git config --unset core.hooksPath, with --global where it is set for every repository) or sets a repository-local hooks path, then runs 'agentready hooks install'; meanwhile 'agentready init --no-hooks' sets the project up without the hooks")
	}
	rel, _ := filepath.Rel(e.Repo.Dir, abs)
	ignored, _ := e.Repo.Ok("check-ignore", "-q", "--no-index", "--", filepath.ToSlash(rel)+"/")
	if ignored {
		return abs, "", nil // a generated directory such as husky's .husky/_: install there and chain
	}
	return own, hp, nil
}

func (e *Engine) readHookManifest() (*HookManifest, error) {
	m := &HookManifest{Hooks: map[string]HookFile{}}
	if _, err := e.V.ReadJSON(hooksManifestFile, m); err != nil {
		return nil, err
	}
	if m.Hooks == nil {
		m.Hooks = map[string]HookFile{}
	}
	return m, nil
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// HooksInstall installs the shims; replace (human channel) takes over from foreign hooks instead of chaining them.
func (e *Engine) HooksInstall(replace bool) (*HooksStatus, error) {
	var st *HooksStatus
	err := e.MutateDuringStop("hooks install", func(t *Tx) error {
		var err error
		st, err = e.installHooks(t, replace)
		if err == nil {
			t.Commit("hooks: installed in " + st.Dir)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

// HooksRepair restores missing or changed shims; it never moves a protection base.
func (e *Engine) HooksRepair() (*HooksStatus, error) {
	var st *HooksStatus
	err := e.MutateDuringStop("hooks repair", func(t *Tx) error {
		var err error
		st, err = e.writeShims(t, false, "hooks.repaired")
		if err == nil {
			t.Commit("hooks: repaired in " + st.Dir)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

func (e *Engine) installHooks(t *Tx, replace bool) (*HooksStatus, error) {
	first := e.State.Hooks == ""
	st, err := e.writeShims(t, replace, "hooks.installed")
	if err != nil {
		return nil, err
	}
	// The protection base is recorded by the first installation and by a replacement of foreign hooks; installing
	// or repairing the engine's own hooks never moves it.
	if first || (replace && len(st.Replaced) > 0) {
		bases, err := e.recordBases(t, replace && len(st.Replaced) > 0)
		if err != nil {
			return nil, err
		}
		st.Bases = bases
	}
	return st, nil
}

// protectedBranches lists the protected branches by name: those of config.yaml and those of the approved policy. The
// hooks run while config.yaml is weaker than the policy, so taking a branch off the list there frees it only once a
// human approved that.
func (e *Engine) protectedBranches() []string {
	seen := map[string]bool{}
	var out []string
	add := func(b string) {
		if b != "" && !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	names := append([]string{}, e.Cfg.Git.ProtectedBranches...)
	if p, _ := e.approvedPolicy(); p != nil {
		names = append(names, p.ProtectedBranches...)
	} else { // none yet, or its record was changed: every branch protected so far stays so
		names = append(names, sortedKeys(e.State.Protected)...)
	}
	for _, b := range names {
		if b == "auto" {
			add(e.State.DefaultBranch)
		} else {
			add(b)
		}
	}
	sort.Strings(out)
	return out
}

// recordBases emits protection.started at the current tip of every protected branch that has none yet (all of them
// when force is set).
func (e *Engine) recordBases(t *Tx, force bool) (map[string]string, error) {
	out := map[string]string{}
	for _, b := range e.protectedBranches() {
		if _, has := e.State.Protected[b]; has && !force {
			continue
		}
		tip, ok, err := e.Repo.RevParse("refs/heads/" + b)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if err := t.Emit(eventlog.Event{Type: "protection.started", Subject: map[string]string{"branch": b}, Data: map[string]any{"base": tip}}); err != nil {
			return nil, err
		}
		out[b] = tip
	}
	return out, nil
}

// writeShims writes every shim, chaining or replacing foreign hooks, and records the manifest.
func (e *Engine) writeShims(t *Tx, replace bool, event string) (*HooksStatus, error) {
	dir, shadowed, err := e.hooksDir()
	if err != nil {
		return nil, err
	}
	engine, err := e.EnginePath()
	if err != nil {
		return nil, err
	}
	if err := platform.MkdirAll(dir); err != nil {
		return nil, core.M("AR-E0958", "{path}", dir, "{why}", err.Error(), "{do}", "check the permissions of the directory")
	}
	m, err := e.readHookManifest()
	if err != nil {
		return nil, err
	}
	st := &HooksStatus{Dir: dir, Engine: engine, Installed: true}
	pins := e.shimPins(dir, replace)
	stamp := strings.NewReplacer(":", "", "-", "").Replace(e.Stamp())
	for _, name := range hooks.Names {
		p := filepath.Join(dir, name)
		shim := []byte(hooks.Shim(shimEngine(engine), name, pins))
		cur, rerr := os.ReadFile(p)
		switch {
		case errors.Is(rerr, fs.ErrNotExist):
		case rerr != nil:
			return nil, core.Internal(rerr)
		case hooks.IsShim(cur):
		default:
			// A foreign hook: back it up, then chain it or, with replace, retire it.
			backup := filepath.ToSlash(filepath.Join("state", "backups", "hooks", name+"."+stamp))
			if err := e.V.Write(backup, cur); err != nil {
				return nil, err
			}
			if replace {
				if err := platform.Remove(p); err != nil {
					return nil, core.Internal(err)
				}
				_ = platform.Remove(p + hooks.ChainedSuffix)
				st.Replaced = append(st.Replaced, name)
				break
			}
			chained := p + hooks.ChainedSuffix
			if platform.Exists(chained) {
				prev, _ := os.ReadFile(chained)
				if err := e.V.Write(filepath.ToSlash(filepath.Join("state", "backups", "hooks", name+hooks.ChainedSuffix+"."+stamp)), prev); err != nil {
					return nil, err
				}
			}
			if err := platform.Move(p, chained); err != nil {
				return nil, core.Internal(err)
			}
			_ = platform.Chmod(chained, 0o755)
			st.Chained = append(st.Chained, name)
		}
		if replace && platform.Exists(p+hooks.ChainedSuffix) {
			// --replace retires a hook chained by an earlier installation as well.
			prev, _ := os.ReadFile(p + hooks.ChainedSuffix)
			if err := e.V.Write(filepath.ToSlash(filepath.Join("state", "backups", "hooks", name+"."+stamp)), prev); err != nil {
				return nil, err
			}
			if err := platform.Remove(p + hooks.ChainedSuffix); err != nil {
				return nil, core.Internal(err)
			}
			st.Replaced = append(st.Replaced, name)
		}
		if err := platform.WriteFile(p, shim, 0o755); err != nil {
			return nil, core.M("AR-E0958", "{path}", p, "{why}", err.Error(), "{do}", "check the permissions of the hooks directory")
		}
		_ = platform.Chmod(p, 0o755)
		m.Hooks[name] = HookFile{Hash: sha(shim), Chained: platform.Exists(p + hooks.ChainedSuffix)}
	}
	if m.Dir != "" && !platform.SameFile(m.Dir, dir) && !slices.Contains(m.Earlier, m.Dir) {
		m.Earlier = append(m.Earlier, m.Dir)
	}
	m.Engine, m.Dir, m.At = engine, dir, e.Stamp()
	if err := e.V.WriteJSON(hooksManifestFile, m); err != nil {
		return nil, err
	}
	chained := []string{}
	for _, n := range hooks.Names {
		if m.Hooks[n].Chained {
			chained = append(chained, n)
		}
	}
	if err := t.Emit(eventlog.Event{Type: event, Data: map[string]any{"hooks": hooks.Names, "path": dir, "chained": chained, "replaced": st.Replaced}}); err != nil {
		return nil, err
	}
	e.describeManagers(st, shadowed, engine)
	full, err := e.hookStates(m, dir)
	if err != nil {
		return nil, err
	}
	st.Hooks, st.Healthy = full, healthy(full)
	return st, nil
}

// shimPins are the pins for the shims in dir. Pins that shims there already have stay while their folder and program
// exist: anyone may repair the hooks, but only a person (install --replace) gives them another user folder or git.
func (e *Engine) shimPins(dir string, renew bool) hooks.Pins {
	var p hooks.Pins
	if home, err := platform.UserDir(); err == nil {
		p.Home = filepath.ToSlash(home)
	}
	if g := gitPrograms(); len(g) > 0 {
		p.Git = filepath.ToSlash(g[0])
		if len(g) > 1 {
			p.Git2 = filepath.ToSlash(g[1])
		}
	}
	if !platform.SameFile(e.V.Dir, filepath.Join(e.Repo.Dir, brand.VaultDir)) {
		p.Vault = filepath.ToSlash(e.V.Dir)
	}
	if renew {
		return p
	}
	for _, name := range hooks.Names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !hooks.IsShim(b) {
			continue
		}
		old := hooks.ShimPins(b)
		if platform.IsDir(old.Home) {
			p.Home = old.Home
		}
		if (old.Git != "" && platform.Exists(old.Git)) || (old.Git2 != "" && platform.Exists(old.Git2)) {
			p.Git, p.Git2 = old.Git, old.Git2
		}
		if old.Home != "" {
			break
		}
	}
	return p
}

// pinShims gives the shims an older version wrote their pins. Only a shim that is what AgentReady wrote is rewritten,
// and it keeps its engine; anything else is for 'hooks repair'.
func (e *Engine) pinShims() {
	m, err := e.readHookManifest()
	if err != nil {
		return
	}
	dir, _, err := e.hooksDir()
	if err != nil {
		return
	}
	pins, changed := e.shimPins(dir, false), false
	for _, name := range hooks.Names {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil || !hooks.IsShim(b) || m.Hooks[name].Hash != sha(b) || hooks.ShimPins(b).Home != "" {
			continue
		}
		shim := []byte(hooks.Shim(hooks.ShimEngine(b), name, pins))
		if platform.WriteFile(p, shim, 0o755) != nil {
			return
		}
		_ = platform.Chmod(p, 0o755)
		m.Hooks[name], changed = HookFile{Hash: sha(shim), Chained: m.Hooks[name].Chained}, true
	}
	if changed {
		_ = e.V.WriteJSON(hooksManifestFile, m)
	}
}

func (e *Engine) describeManagers(st *HooksStatus, shadowed, engine string) {
	st.Shadowed = shadowed
	st.Managers = hooks.DetectManagers(e.Repo.Dir, shadowed)
	if shadowed != "" {
		st.Warnings = append(st.Warnings, "core.hooksPath is "+shadowed+": git runs the hooks there, not the shims in "+st.Dir+"; add the lines below to the manager's hooks (the reference-transaction shim needs core.hooksPath unset or pointing to the hooks directory)")
	}
	for _, m := range st.Managers {
		if s := hooks.Snippet(m, shimEngine(engine)); s != "" {
			st.Snippets = append(st.Snippets, s)
		}
	}
}

func healthy(list []HookState) bool {
	for _, h := range list {
		if h.State != "ok" {
			return false
		}
	}
	return true
}

func (e *Engine) hookStates(m *HookManifest, dir string) ([]HookState, error) {
	var out []HookState
	for _, name := range hooks.Names {
		p := filepath.Join(dir, name)
		h := HookState{Name: name, Path: p, Chained: platform.Exists(p + hooks.ChainedSuffix)}
		b, err := os.ReadFile(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			h.State, h.Detail = "missing", "no hook file"
		case err != nil:
			return nil, core.Internal(err)
		case !hooks.IsShim(b) || (m.Hooks[name].Hash != "" && m.Hooks[name].Hash != sha(b)):
			h.State, h.Detail = "modified", "the file is not the shim AgentReady wrote"
		default:
			eng := hooks.ShimEngine(b)
			if st, serr := os.Stat(filepath.FromSlash(eng)); serr != nil || st.IsDir() || (runtime.GOOS != "windows" && st.Mode()&0o111 == 0) {
				h.State, h.Detail = "engine-missing", "the engine is not at "+eng
			} else if runtime.GOOS != "windows" {
				if fi, ferr := os.Stat(p); ferr == nil && fi.Mode()&0o111 == 0 {
					h.State, h.Detail = "modified", "the shim is not executable"
				} else {
					h.State = "ok"
				}
			} else {
				h.State = "ok"
			}
		}
		out = append(out, h)
	}
	return out, nil
}

// HooksStatus reports every hook.
func (e *Engine) HooksStatus() (*HooksStatus, error) {
	dir, shadowed, err := e.hooksDir()
	if err != nil {
		return nil, err
	}
	engine, _ := e.EnginePath()
	m, err := e.readHookManifest()
	if err != nil {
		return nil, err
	}
	st := &HooksStatus{Dir: dir, Engine: m.Engine, Installed: e.State.Hooks != ""}
	if st.Engine == "" {
		st.Engine = engine
	}
	list, err := e.hookStates(m, dir)
	if err != nil {
		return nil, err
	}
	st.Hooks, st.Healthy = list, healthy(list)
	for _, h := range list {
		if h.Chained {
			st.Chained = append(st.Chained, h.Name)
		}
	}
	if len(e.State.Protected) > 0 {
		st.Bases = map[string]string{}
		for b, base := range e.State.Protected {
			st.Bases[b] = base
		}
	}
	e.describeManagers(st, shadowed, st.Engine)
	st.Remotes, _ = e.compareRemotes()
	if home, err := platform.UserDir(); err == nil && len(list) > 0 {
		if b, err := os.ReadFile(list[0].Path); err == nil {
			if pin := hooks.ShimPins(b).Home; platform.IsDir(pin) && platform.Canonical(pin) != platform.Canonical(home) {
				st.Warnings = append(st.Warnings, "the hooks use the approval key in "+pin+", this shell uses "+home+": if you moved the folder, run 'agentready hooks install --replace' in your own terminal; otherwise unset "+platform.HomeEnv)
			}
		}
	}
	return st, nil
}

// hooksCheck is the doctor check: missing hooks warn with the install command; a missing or modified
// shim of installed hooks fails with the repair command.
func (e *Engine) hooksCheck(fix bool) Check {
	if e.State.Hooks == "" {
		return Check{Name: "hooks", Result: "warn", Detail: "the git hooks are not installed: commits and pushes are not checked", Do: "agentready hooks install"}
	}
	st, err := e.HooksStatus()
	if err != nil {
		return Check{Name: "hooks", Result: "fail", Detail: err.Error(), Do: "agentready hooks status"}
	}
	var bad []string
	for _, h := range st.Hooks {
		if h.State != "ok" {
			bad = append(bad, h.Name+" "+h.State)
		}
	}
	if len(bad) == 0 {
		c := Check{Name: "hooks", Result: "ok", Detail: "all " + strconv.Itoa(len(st.Hooks)) + " hooks installed in " + st.Dir}
		if st.Shadowed != "" {
			c.Result, c.Detail, c.Do = "warn", "core.hooksPath ("+st.Shadowed+") takes precedence over the installed hooks", "agentready hooks status (shows the lines to add to the hook manager)"
		}
		return c
	}
	c := Check{Name: "hooks", Result: "fail", Detail: strings.Join(bad, ", "), Do: "agentready hooks repair"}
	if fix {
		if _, err := e.HooksRepair(); err == nil {
			c = Check{Name: "hooks", Result: "ok", Detail: "repaired " + strings.Join(bad, ", "), Fixed: true}
		}
	}
	return c
}

// tokenMAC seals a token with the approval key, so that a token file written by anyone else is refused.
func tokenMAC(key []byte, t *Token) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join([]string{t.ID, t.Purpose, t.Ref, t.Old, t.New, t.Expires}, "\x00")))
	return hex.EncodeToString(m.Sum(nil))
}

// validToken returns the token the engine passed to this git command, when it is genuine, unexpired and unconsumed.
// The environment variable alone is never trusted.
func (e *Engine) validToken() *Token {
	id := e.getenv("AGENTREADY_TOKEN")
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return nil
	}
	var t Token
	ok, err := e.V.ReadJSON("state/tokens/"+id+".json", &t)
	if err != nil || !ok || t.ID != id || t.Consumed != "" || t.MAC == "" {
		return nil
	}
	exp, err := core.ParseTime(t.Expires)
	if err != nil || !tokenClock.Now().Before(exp) {
		return nil
	}
	key, kerr := e.approvalKey(false)
	if kerr != nil {
		return nil
	}
	got, err := hex.DecodeString(t.MAC)
	want, _ := hex.DecodeString(tokenMAC(key, &t))
	if err != nil || !hmac.Equal(got, want) {
		return nil
	}
	return &t
}
