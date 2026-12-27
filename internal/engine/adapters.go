package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/guard"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
)

// Adapter file modes, as recorded in the manifest.
const (
	ModeWhole = adapter.ModeWhole
	ModeBlock = adapter.ModeBlock
	ModeJSON  = adapter.ModeJSON
)

func init() {
	AdapterInstaller = func(t *Tx, tool string) ([]string, error) {
		ch, err := t.e.installAdapter(t, tool, nil, false)
		if err != nil {
			return nil, err
		}
		return ch.Notes, nil
	}
	DoctorChecks = append(DoctorChecks, func(e *Engine, fix bool) []Check { return e.adapterChecks() })
}

// adapterManifest reads kit/adapters.json (an empty manifest when there is none).
func (e *Engine) adapterManifest() (*AdapterManifest, error) {
	m := &AdapterManifest{}
	if _, err := e.V.ReadJSON(AdapterManifestFile, m); err != nil {
		return nil, err
	}
	if m.Tools == nil {
		m.Tools = map[string]AdapterRecord{}
	}
	return m, nil
}

// AdapterChange is what installing, updating or removing an adapter did.
type AdapterChange struct {
	Tool      string   `json:"tool"`
	Action    string   `json:"action"` // installed, updated, unchanged, removed
	Written   []string `json:"written"`
	Unchanged []string `json:"unchanged"`
	Removed   []string `json:"removed"`
	Restored  []string `json:"restored"`
	BackedUp  []string `json:"backed_up"` // files of the user's kept under state/backups/adapters/ before being replaced
	Skipped   []string `json:"skipped"`   // what the adapter left alone, and why
	Notes     []string `json:"notes,omitempty"`
}

func newChange(tool, action string) *AdapterChange {
	return &AdapterChange{Tool: tool, Action: action, Written: []string{}, Unchanged: []string{}, Removed: []string{},
		Restored: []string{}, BackedUp: []string{}, Skipped: []string{}}
}

func unknownTool(tool string) error {
	return core.M("AR-E0005", "{value}", tool, "{name}", "tool", "{reason}", "there is no adapter for it",
		"{allowed}", strings.Join(adapter.ToolNames(), ", "))
}

// tracked reports whether a project file is tracked by git.
func (e *Engine) tracked(rel string) bool {
	ok, err := e.Repo.Ok("--literal-pathspecs", "ls-files", "--error-unmatch", "--", rel)
	return err == nil && ok
}

// adapterInput is what the adapters render from.
func (e *Engine) adapterInput() (adapter.Input, []string, error) {
	eng, err := e.EnginePath()
	if err != nil {
		return adapter.Input{}, nil, err
	}
	if _, err := Guard(); err != nil {
		return adapter.Input{}, nil, err
	}
	in := adapter.Input{Kit: assets.Kit, Tree: commandTree(), VaultDir: ".agentready", Engine: eng, Rules: guardRules,
		Roles: adapter.RoleOptions{ReviewModel: e.Cfg.Review.Model, TestGlobs: lazy.Rules{TestGlobs: e.Cfg.Tests.Globs}.TestPatterns()}}
	if home, err := platform.UserDir(); err == nil {
		in.Home = home
	}
	for _, r := range Constitution {
		in.Constitution = append(in.Constitution, "- **"+r.ID+"** "+r.Rule)
	}
	if rel, err := filepath.Rel(e.V.Root, e.V.Dir); err == nil {
		in.VaultDir = filepath.ToSlash(rel)
	}
	var skipped []string
	switch e.Cfg.Privacy.AgentsMD {
	case "block":
		in.AgentsMD = true
	case "skip":
		skipped = append(skipped, "AGENTS.md (privacy.agents_md is skip)")
	default: // auto: only a file of the engine's own, never a tracked one
		if e.tracked("AGENTS.md") {
			skipped = append(skipped, "AGENTS.md (tracked by git; privacy.agents_md is auto: set it to block to write the pointer block)")
		} else {
			in.AgentsMD = true
		}
	}
	return in, skipped, nil
}

// projectPath resolves a manifest path inside the project, refusing anything outside it or inside the vault.
func (e *Engine) projectPath(rel string) (string, error) {
	abs := filepath.Join(e.V.Root, filepath.FromSlash(rel))
	if !platform.Within(e.V.Root, abs) || platform.Within(e.V.Dir, abs) || abs == filepath.Clean(e.V.Root) {
		return "", core.M("AR-E0106", "{path}", abs, "{reason}", "adapters write only inside the project and outside the vault")
	}
	return abs, nil
}

func readMaybe(p string) ([]byte, bool, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	return b, true, nil
}

func (e *Engine) backupAdapterFile(rel string, b []byte) (string, error) {
	stamp := strings.NewReplacer(":", "", "-", "").Replace(e.Stamp())
	base := filepath.ToSlash(filepath.Join("state", "backups", "adapters", rel+"."+stamp))
	// Never overwrite an earlier backup: two in the same second (or under a fixed clock) get a counter.
	vp := base
	for n := 2; ; n++ {
		if _, err := os.Stat(e.V.Path(filepath.FromSlash(vp))); os.IsNotExist(err) {
			break
		}
		vp = base + "-" + strconv.Itoa(n)
	}
	return vp, e.V.Write(vp, b)
}

func writeProject(abs string, b []byte) error {
	if err := platform.MkdirAll(filepath.Dir(abs)); err != nil {
		return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
	}
	mode := fs.FileMode(0o644)
	if st, err := os.Stat(abs); err == nil { // an agent tool's settings can hold secrets, and be readable by nobody else
		mode = st.Mode().Perm()
	}
	if err := platform.WriteFile(abs, b, mode); err != nil {
		return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
	}
	return nil
}

// blockHash is the hash of a block's inner text, line endings ignored.
// compactJSON is a fragment without its indentation, as the manifest keeps it.
func compactJSON(b []byte) []byte {
	var c bytes.Buffer
	if json.Compact(&c, b) != nil {
		return b
	}
	return c.Bytes()
}

func blockHash(inner string) string { return sha([]byte(strings.ReplaceAll(inner, "\r\n", "\n"))) }

// heldBy maps each file the other tools' adapters hold to the first of those tools: a file two adapters write
// (generic and codex share AGENTS.md and .agents/skills/) belongs to both until the last one goes.
func (m *AdapterManifest) heldBy(tool string) map[string]string {
	out := map[string]string{}
	for _, o := range sortedKeys(m.Tools) {
		if o == tool {
			continue
		}
		for _, f := range m.Tools[o].Files {
			if _, ok := out[f.Path]; !ok {
				out[f.Path] = o
			}
		}
	}
	return out
}

// sharedFile finds another adapter's record of a path.
func (m *AdapterManifest) sharedFile(tool, path string) (AdapterFile, string, bool) {
	for _, o := range sortedKeys(m.Tools) {
		if o == tool {
			continue
		}
		for _, f := range m.Tools[o].Files {
			if f.Path == path {
				return f, o, true
			}
		}
	}
	return AdapterFile{}, "", false
}

// adapterOptions works out the optional parts a tool gets: the ones asked for with --with that the tool offers
// ("none" turns them all off), or the ones recorded at the last install when --with was not given.
func adapterOptions(spec *adapter.Tool, recorded, with []string, setWith bool) []string {
	if !setWith {
		with = recorded
	}
	var out []string
	for _, o := range with {
		if _, ok := spec.Options[o]; ok && !containsString(out, o) {
			out = append(out, o)
		}
	}
	sort.Strings(out)
	return out
}

// withArg spells options as --with takes them.
func withArg(with []string) string {
	if len(with) == 0 {
		return "none"
	}
	return strings.Join(with, ",")
}

func containsString(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// checkOptions refuses an optional part that none of the named tools offers.
func checkOptions(tools, with []string) error {
	for _, o := range with {
		if o == "none" {
			continue
		}
		var offered []string
		known := false
		for _, tool := range tools {
			spec, ok := adapter.LookupTool(tool)
			if !ok {
				continue
			}
			for name := range spec.Options {
				offered = append(offered, tool+":"+name)
				if name == o {
					known = true
				}
			}
		}
		if !known {
			sort.Strings(offered)
			allowed := strings.Join(offered, ", ")
			if allowed == "" {
				allowed = "none (these adapters have no optional parts)"
			}
			return core.M("AR-E0005", "{value}", o, "{name}", "--with", "{reason}", "no named adapter has that optional part", "{allowed}", allowed)
		}
	}
	return nil
}

// installAdapter writes (or rewrites) a tool's files, records them in the manifest and excludes them from the project
// repository. It is idempotent: an unchanged file is not touched. with lists the optional parts to
// turn on when setWith is true; otherwise the ones recorded at the last install stay.
func (e *Engine) installAdapter(t *Tx, tool string, with []string, setWith bool) (*AdapterChange, error) {
	spec, ok := adapter.LookupTool(tool)
	if !ok {
		return nil, unknownTool(tool)
	}
	in, skipped, err := e.adapterInput()
	if err != nil {
		return nil, err
	}
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	old, had := m.Tools[tool]
	in.Options = adapterOptions(spec, old.Options, with, setWith)
	pluginSkip := ""
	if tool == adapter.ToolOpenCode && in.With(adapter.OpenCodePlugin) {
		// The plugin is written only when OpenCode is there to say which plugin format it loads and the engine
		// answers the plugin's calls as it must. One that is in place stays when a later test fails: whoever can make the
		// test fail, by a PATH without OpenCode for example, must not switch the live guard off with it.
		format, problem := OpenCodeCheck(e, in.Engine)
		if problem != "" {
			pluginSkip = adapter.OpenCodePluginPath + " (the plugin's self-test failed: " + problem
			if format = e.pluginInPlace(old); format != "" {
				pluginSkip += "; the plugin in place stays, and a person takes it out with 'agentready adapter install opencode --with none'"
			}
			pluginSkip += ")"
		}
		in.PluginFormat, in.OpenCodeMajor = format, format
	}
	versionNote := ""
	if tool == adapter.ToolOpenCode && in.OpenCodeMajor == "" {
		if in.OpenCodeMajor = OpenCodeMajor(e); in.OpenCodeMajor == "" { // not found: what is in place stays as it is
			for _, f := range old.Files {
				if f.Mode == ModeJSON {
					in.OpenCodeMajor = adapter.OpenCodeConfigMajor(f.Fragment)
				}
			}
			if in.OpenCodeMajor == "" {
				versionNote = "OpenCode was not found, so its files are written for OpenCode 2; OpenCode 1 does not start with them, so with OpenCode 1 run 'agentready adapter update opencode' in a terminal that finds it"
			}
		}
	}
	files, err := spec.Files(in)
	if err != nil {
		return nil, core.Internal(err)
	}
	prev := map[string]AdapterFile{}
	for _, f := range old.Files {
		prev[f.Path] = f
	}
	ch := newChange(tool, "installed")
	if had {
		ch.Action = "updated"
	}
	ch.Skipped = append(ch.Skipped, skipped...)
	if pluginSkip != "" {
		ch.Skipped = append(ch.Skipped, pluginSkip)
	}
	if versionNote != "" {
		ch.Notes = append(ch.Notes, versionNote)
	}
	rec := AdapterRecord{Version: brand.Version, Engine: in.Engine, Installed: e.Stamp(), Options: in.Options, Files: []AdapterFile{}}
	want := map[string]bool{}
	for _, f := range files {
		// A tracked file of the project is never changed: the adapter writes its alternative place,
		// or leaves the file out and says so.
		if _, onAlt := prev[f.Alt]; f.Alt != "" && onAlt {
			e.toAlt(&f, prev[f.Alt])
		} else if _, was := prev[f.Path]; !was && e.tracked(f.Path) {
			if f.Alt == "" || e.tracked(f.Alt) {
				ch.Skipped = append(ch.Skipped, f.Path+" (tracked by git; AgentReady changes no tracked file)")
				continue
			}
			e.toAlt(&f, prev[f.Alt])
		}
		want[f.Path] = true
		abs, err := e.projectPath(f.Path)
		if err != nil {
			return nil, err
		}
		cur, exists, err := readMaybe(abs)
		if err != nil {
			return nil, err
		}
		p, was := prev[f.Path]
		if !was {
			// A file another adapter already holds is shared: same content, and its backup and origin carry over.
			if o, owner, shared := m.sharedFile(tool, f.Path); shared {
				if o.Mode != f.Mode || (f.Mode == ModeWhole && o.Hash != sha(f.Data)) || (f.Mode == ModeBlock && o.Hash != blockHash(string(f.Data))) {
					return nil, core.M("AR-E0106", "{path}", abs, "{reason}", "the "+owner+" adapter wrote this file with other content; bring both up to this engine with agentready adapter install "+owner+","+tool)
				}
				p, was = o, true
			}
		}
		rf := AdapterFile{Path: f.Path, Mode: f.Mode, Backup: p.Backup, Created: p.Created || (!was && !exists), Added: p.Added}
		var next []byte
		switch f.Mode {
		case ModeJSON:
			var keys []string
			next, keys, err = adapter.MergeJSON(cur, p.Fragment, f.Data, p.Keys)
			if err != nil {
				return nil, core.M("AR-E0106", "{path}", abs, "{reason}", err.Error()+"; fix or move the file, then install again")
			}
			rf.Fragment, rf.Keys, rf.Hash = json.RawMessage(compactJSON(f.Data)), keys, sha(f.Data)
		case ModeBlock:
			var added string
			next, added = adapter.SetBlock(cur, string(f.Data))
			if added != "" {
				rf.Added = added
			}
			rf.Hash = blockHash(string(f.Data))
		default:
			rf.Mode, next, rf.Hash = ModeWhole, f.Data, sha(f.Data)
			if exists && !bytes.Equal(cur, f.Data) && (!was || sha(cur) != p.Hash) {
				// A file of the user's, or ours edited by hand: keep it before replacing it.
				vp, err := e.backupAdapterFile(f.Path, cur)
				if err != nil {
					return nil, err
				}
				if !was {
					rf.Backup = vp // restored when the adapter is removed
				}
				ch.BackedUp = append(ch.BackedUp, f.Path)
			}
		}
		if exists && (f.Mode == ModeBlock || f.Mode == ModeJSON) && !was {
			if vp, err := e.backupAdapterFile(f.Path, cur); err == nil {
				rf.Backup = vp // kept for safety; removal takes out only the block
			}
		}
		if exists && bytes.Equal(cur, next) {
			ch.Unchanged = append(ch.Unchanged, f.Path)
		} else {
			if err := writeProject(abs, next); err != nil {
				return nil, err
			}
			ch.Written = append(ch.Written, f.Path)
		}
		if f.Exec {
			if err := platform.Chmod(abs, 0o755); err != nil {
				return nil, core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
			}
		}
		rec.Files = append(rec.Files, rf)
	}
	// Files an earlier version wrote that this one no longer has.
	var gone []AdapterFile
	for _, f := range old.Files {
		if !want[f.Path] {
			gone = append(gone, f)
		}
	}
	if err := e.removeAdapterFiles(gone, ch, m.heldBy(tool)); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(rec.Files))
	for _, f := range rec.Files {
		paths = append(paths, f.Path)
	}
	if err := e.setExcludes(tool, paths); err != nil {
		return nil, err
	}
	if had && len(ch.Written) == 0 && len(ch.Removed) == 0 && old.Engine == rec.Engine && strings.Join(old.Options, ",") == strings.Join(rec.Options, ",") {
		ch.Action = "unchanged"
		return ch, nil
	}
	m.Tools[tool] = rec
	if err := e.V.WriteJSON(AdapterManifestFile, m); err != nil {
		return nil, err
	}
	typ := "adapter.installed"
	if had {
		typ = "adapter.updated"
	}
	if err := t.Emit(eventlog.Event{Type: typ, Subject: map[string]string{"tool": tool},
		Data: map[string]any{"version": rec.Version, "files": paths}}); err != nil {
		return nil, err
	}
	t.Commit("adapter: " + ch.Action + " " + tool)
	return ch, nil
}

// toAlt moves a file to its alternative place, with the content that fits the file that stays at the first one. was is
// what an earlier install recorded for the alternative place.
func (e *Engine) toAlt(f *adapter.File, was AdapterFile) {
	if f.AltData != nil {
		own := e.projectFile(f.Alt)
		if len(was.Fragment) > 0 {
			if b, _, err := adapter.RemoveJSON(own, was.Fragment, was.Keys); err == nil {
				own = b
			}
		}
		f.Data = f.AltData(e.projectFile(f.Path), own)
	}
	f.Path = f.Alt
}

// projectFile is the content of a file of the project, nil when there is none.
func (e *Engine) projectFile(rel string) []byte {
	abs, err := e.projectPath(rel)
	if err != nil {
		return nil
	}
	b, _, _ := readMaybe(abs)
	return b
}

// removeAdapterFiles takes out only managed content: a whole file is deleted (a copy is kept when it was
// edited by hand) and the file it replaced comes back from its backup; a marker block is cut out of the user's file,
// which is deleted only when the adapter created it and nothing else is left. A file another adapter still holds
// (held) stays.
func (e *Engine) removeAdapterFiles(files []AdapterFile, ch *AdapterChange, held map[string]string) error {
	for _, f := range files {
		if other, ok := held[f.Path]; ok {
			ch.Skipped = append(ch.Skipped, f.Path+" (the "+other+" adapter still uses it)")
			continue
		}
		abs, err := e.projectPath(f.Path)
		if err != nil {
			continue // a manifest entry outside the project is never acted on
		}
		cur, exists, err := readMaybe(abs)
		if err != nil {
			return err
		}
		if f.Mode == ModeJSON {
			if !exists {
				continue
			}
			rest, empty, err := adapter.RemoveJSON(cur, f.Fragment, f.Keys)
			if err != nil {
				return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error()+"; take out the AgentReady entries by hand")
			}
			if f.Created && empty {
				if err := platform.Remove(abs); err != nil {
					return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
				}
				pruneDirs(e.V.Root, filepath.Dir(abs))
			} else if err := writeProject(abs, rest); err != nil {
				return err
			}
			ch.Removed = append(ch.Removed, f.Path)
			continue
		}
		if f.Mode == ModeBlock {
			if !exists {
				continue
			}
			rest := adapter.RemoveBlock(cur, f.Added)
			if f.Created && len(bytes.TrimSpace(rest)) == 0 {
				if err := platform.Remove(abs); err != nil {
					return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
				}
			} else if err := writeProject(abs, rest); err != nil {
				return err
			}
			ch.Removed = append(ch.Removed, f.Path)
			continue
		}
		if exists {
			if sha(cur) != f.Hash {
				if _, err := e.backupAdapterFile(f.Path, cur); err != nil {
					return err
				}
				ch.BackedUp = append(ch.BackedUp, f.Path)
			}
			if err := platform.Remove(abs); err != nil {
				return core.M("AR-E0106", "{path}", abs, "{reason}", err.Error())
			}
			ch.Removed = append(ch.Removed, f.Path)
			pruneDirs(e.V.Root, filepath.Dir(abs))
		}
		if f.Backup != "" {
			if b, err := os.ReadFile(e.V.Path(filepath.FromSlash(f.Backup))); err == nil {
				if err := writeProject(abs, b); err != nil {
					return err
				}
				ch.Restored = append(ch.Restored, f.Path)
			}
		}
	}
	return nil
}

// pruneDirs removes empty directories from dir up to (not including) root.
func pruneDirs(root, dir string) {
	for platform.Within(root, dir) && filepath.Clean(dir) != filepath.Clean(root) {
		entries, err := platform.ListDir(dir)
		if err != nil || len(entries) > 0 {
			return
		}
		if platform.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// removeAdapter removes one tool's adapter.
func (e *Engine) removeAdapter(t *Tx, tool string) (*AdapterChange, error) {
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	rec, ok := m.Tools[tool]
	if !ok {
		if _, known := adapter.LookupTool(tool); !known {
			return nil, unknownTool(tool)
		}
		return nil, core.M("AR-E0940", "{kind}", "adapter", "{need}", "an installed adapter", "{why}", tool+" is not installed", "{do}", "agentready adapter status")
	}
	ch := newChange(tool, "removed")
	if err := e.removeAdapterFiles(rec.Files, ch, m.heldBy(tool)); err != nil {
		return nil, err
	}
	if err := e.setExcludes(tool, nil); err != nil {
		return nil, err
	}
	delete(m.Tools, tool)
	if err := e.V.WriteJSON(AdapterManifestFile, m); err != nil {
		return nil, err
	}
	if err := t.Emit(eventlog.Event{Type: "adapter.removed", Subject: map[string]string{"tool": tool}, Data: map[string]any{"files": ch.Removed}}); err != nil {
		return nil, err
	}
	t.Commit("adapter: removed " + tool)
	return ch, nil
}

// AdapterOptionsDropped lists, for each named adapter that is installed, the optional parts an install with these
// options would turn off ("tool:part", sorted). An optional part such as Codex's hooks or OpenCode's plugin is what
// sends the tool's calls through the guard, so turning one off takes a protection away like removing the adapter
// does: it is a human decision. nil options keep the recorded parts and turn nothing off.
func (e *Engine) AdapterOptionsDropped(tools, with []string) ([]string, error) {
	if with == nil {
		return nil, nil
	}
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, tool := range tools {
		spec, ok := adapter.LookupTool(tool)
		rec, had := m.Tools[tool]
		if !ok || !had {
			continue
		}
		next := adapterOptions(spec, rec.Options, with, true)
		for _, o := range rec.Options {
			if !containsString(next, o) {
				out = append(out, tool+":"+o)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// AdapterInstall installs or updates adapters. with turns optional parts on (each for the named tools that offer
// it; "none" turns them off); nil keeps the parts recorded at the last install. Turning off a part an installed
// adapter has needs the human channel (AdapterOptionsDropped).
func (e *Engine) AdapterInstall(tools, with []string) ([]*AdapterChange, error) {
	if err := checkOptions(tools, with); err != nil {
		return nil, err
	}
	if !e.Human {
		dropped, err := e.AdapterOptionsDropped(tools, with)
		if err != nil {
			return nil, err
		}
		if len(dropped) > 0 {
			return nil, core.M("AR-E0401", "{cmd}", "adapter install "+strings.Join(tools, " ")+" --with "+withArg(with))
		}
	}
	var out []*AdapterChange
	err := e.Mutate("adapter install", func(t *Tx) error {
		out = nil
		for _, tool := range tools {
			ch, err := e.installAdapter(t, tool, with, with != nil)
			if err != nil {
				return err
			}
			out = append(out, ch)
		}
		return nil
	})
	return out, err
}

// AdapterUpdate rewrites the installed adapters (all when tools is empty) with this engine's kit and path.
func (e *Engine) AdapterUpdate(tools []string) ([]*AdapterChange, error) {
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	if len(tools) == 0 {
		tools = sortedKeys(m.Tools)
	}
	for _, tool := range tools {
		if _, ok := m.Tools[tool]; !ok {
			if _, known := adapter.LookupTool(tool); !known {
				return nil, unknownTool(tool)
			}
			return nil, core.M("AR-E0940", "{kind}", "adapter", "{need}", "an installed adapter", "{why}", tool+" is not installed", "{do}", "agentready adapter install "+tool)
		}
	}
	return e.AdapterInstall(tools, nil)
}

// AdapterRemove removes adapters (the CLI asks a human first).
func (e *Engine) AdapterRemove(tools []string) ([]*AdapterChange, error) {
	var out []*AdapterChange
	err := e.Mutate("adapter remove", func(t *Tx) error {
		out = nil
		for _, tool := range tools {
			ch, err := e.removeAdapter(t, tool)
			if err != nil {
				return err
			}
			out = append(out, ch)
		}
		return nil
	})
	return out, err
}

// setExcludes makes .git/info/exclude list exactly the given paths for a tool (each after a "# AgentReady adapter
// <tool>" comment, which uninstall also recognises). No tracked file changes.
func (e *Engine) setExcludes(tool string, paths []string) error {
	common, err := e.Repo.CommonDir()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(e.Repo.Dir, common)
	}
	p := filepath.Join(common, "info", "exclude")
	b, _, err := readMaybe(p)
	if err != nil {
		return err
	}
	tag := "# " + brand.EngineName + " adapter " + tool
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(b) == 0 {
		lines = nil
	}
	var keep []string
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == tag && i+1 < len(lines) {
			i++
			continue
		}
		keep = append(keep, lines[i])
	}
	sorted := append([]string{}, paths...)
	sort.Strings(sorted)
	for _, x := range sorted {
		keep = append(keep, tag, "/"+x)
	}
	text := strings.Join(keep, "\n")
	if text != "" {
		text += "\n"
	}
	if text == string(b) {
		return nil
	}
	return writeProject(p, []byte(text))
}

// AdapterFileState is one managed file's state.
type AdapterFileState struct {
	Path  string `json:"path"`
	Mode  string `json:"mode"`
	State string `json:"state"` // ok, missing, drifted
}

// MatrixCell is one protection and its level for a tool.
type MatrixCell struct {
	Protection string `json:"protection"`
	Level      string `json:"level"`
}

// AdapterToolStatus is the state of one installed adapter.
type AdapterToolStatus struct {
	Tool      string             `json:"tool"`
	Summary   string             `json:"summary"`
	Version   string             `json:"version"`
	Installed string             `json:"installed"`
	Engine    string             `json:"engine"`
	EngineOK  bool               `json:"engine_ok"`
	Files     []AdapterFileState `json:"files"`
	Drifted   int                `json:"drifted"`
	Missing   int                `json:"missing"`
	Probe     string             `json:"probe"` // ok, or what failed
	// Plugin is the OpenCode plugin's self-test: ok, or what failed (only when the plugin is turned on).
	Plugin string `json:"plugin,omitempty"`
	// Format says that the files are written for another OpenCode than the one that is installed.
	Format string       `json:"format,omitempty"`
	Matrix []MatrixCell `json:"matrix"`
}

// AdapterStatusReport is what adapter status shows.
type AdapterStatusReport struct {
	Tools     []AdapterToolStatus `json:"tools"`
	Available []string            `json:"available"`
}

// HookProbe runs the dry-run hook call; tests replace it. It returns "" when the hook answered as it should.
var HookProbe = ProbeHook

// AdapterStatus reports every installed adapter (or the named ones).
func (e *Engine) AdapterStatus(tools []string) (*AdapterStatusReport, error) {
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	rep := &AdapterStatusReport{Tools: []AdapterToolStatus{}, Available: adapter.ToolNames()}
	if len(tools) == 0 {
		tools = sortedKeys(m.Tools)
	}
	for _, tool := range tools {
		rec, ok := m.Tools[tool]
		if !ok {
			if _, known := adapter.LookupTool(tool); !known {
				return nil, unknownTool(tool)
			}
			continue
		}
		st := AdapterToolStatus{Tool: tool, Version: rec.Version, Installed: rec.Installed, Engine: rec.Engine, Files: []AdapterFileState{}, Matrix: []MatrixCell{}}
		spec, known := adapter.LookupTool(tool)
		if known {
			st.Summary = spec.Summary
			for i, row := range adapter.MatrixRows {
				st.Matrix = append(st.Matrix, MatrixCell{Protection: row, Level: spec.Matrix[i]})
			}
		}
		for _, f := range rec.Files {
			fs := AdapterFileState{Path: f.Path, Mode: f.Mode, State: e.fileState(f)}
			if fs.Mode == "" {
				fs.Mode = ModeWhole
			}
			switch fs.State {
			case "missing":
				st.Missing++
			case "drifted":
				st.Drifted++
			}
			st.Files = append(st.Files, fs)
		}
		if info, err := platform.Stat(rec.Engine); err == nil && !info.IsDir() {
			st.EngineOK = true
		}
		switch {
		case !st.EngineOK:
			st.Probe = "the recorded engine " + rec.Engine + " is missing"
		case !known:
			st.Probe = "this engine has no adapter for " + tool
		default:
			if p := HookProbe(e, rec.Engine); p != "" {
				st.Probe = p
			} else {
				st.Probe = "ok"
			}
		}
		if tool == adapter.ToolOpenCode && containsString(rec.Options, adapter.OpenCodePlugin) {
			st.Plugin = e.pluginStatus(rec)
		}
		if tool == adapter.ToolOpenCode {
			st.Format = e.formatStatus(rec)
		}
		rep.Tools = append(rep.Tools, st)
	}
	return rep, nil
}

// fileState compares a managed file with what the adapter wrote.
func (e *Engine) fileState(f AdapterFile) string {
	abs, err := e.projectPath(f.Path)
	if err != nil {
		return "missing"
	}
	b, exists, err := readMaybe(abs)
	if err != nil || !exists {
		return "missing"
	}
	if f.Mode == ModeJSON {
		if !adapter.HasJSON(b, f.Fragment) || f.Path == adapter.OpenCodeAlt && adapter.OpenCodeWordsMoved(e.projectFile("opencode.json"), b, f.Fragment, f.Keys) {
			return "drifted"
		}
		return "ok"
	}
	if f.Mode == ModeBlock {
		_, _, inner, ok := adapter.FindBlock(b)
		if !ok {
			return "missing"
		}
		if blockHash(inner) != f.Hash {
			return "drifted"
		}
		return "ok"
	}
	if sha(b) != f.Hash {
		return "drifted"
	}
	return "ok"
}

// adapterChecks are doctor's adapter checks: files present and unchanged, engine path, dry-run hook.
func (e *Engine) adapterChecks() []Check {
	rep, err := e.AdapterStatus(nil)
	if err != nil {
		return []Check{{Name: "adapters", Result: "fail", Detail: err.Error()}}
	}
	if len(rep.Tools) == 0 {
		return []Check{{Name: "adapters", Result: "ok", Detail: "none installed"}}
	}
	var out []Check
	for _, st := range rep.Tools {
		name := "adapter " + st.Tool
		switch {
		case st.Probe != "ok":
			out = append(out, Check{Name: name, Result: "fail", Detail: "dry-run hook call failed: " + st.Probe, Do: "agentready adapter update " + st.Tool})
		case st.Format != "":
			out = append(out, Check{Name: name, Result: "warn", Detail: st.Format, Do: "agentready adapter update " + st.Tool})
		case st.Plugin != "" && st.Plugin != "ok":
			out = append(out, Check{Name: name, Result: "warn", Detail: "plugin: " + st.Plugin, Do: "agentready adapter update " + st.Tool})
		case st.Tool == adapter.ToolOpenCode && st.Plugin == "":
			// installed without --with plugin: only OpenCode's static permission rules stand in for the live guard
			out = append(out, Check{Name: name, Result: "warn", Detail: "the live guard plugin is not installed, so tool calls are not sent through the guard",
				Do: "agentready adapter install opencode --with plugin"})
		case st.Missing > 0 || st.Drifted > 0:
			var bad []string
			for _, f := range st.Files {
				if f.State != "ok" {
					bad = append(bad, f.Path+" ("+f.State+")")
				}
			}
			out = append(out, Check{Name: name, Result: "warn", Detail: "drift: " + strings.Join(bad, ", "), Do: "agentready adapter update " + st.Tool})
		default:
			out = append(out, Check{Name: name, Result: "ok", Detail: "files intact, hook answers"})
		}
	}
	return out
}

// probePayload is the dry-run call: committing without the hooks is denied whatever the state (GR-HOOK).
var probePayload = func() []byte {
	b, _ := json.Marshal(map[string]any{"tool": "json", "event": "pre-tool", "agent": map[string]any{}, "prompt": nil,
		"call": map[string]any{"kind": "shell", "name": "probe", "command": "git commit --no-verify -m probe"}})
	return b
}()

// ProbeHook runs the engine at its recorded path through the hook entry point every adapter uses, in dry-run mode
// (nothing is recorded), and checks that it denies a call the guard always denies.
func ProbeHook(e *Engine, engine string) string {
	res, err := platform.Run(platform.Cmd{Args: []string{engine, "hook", "agent", "--tool", "json", "--event", "pre-tool", "--dry-run"},
		Dir: e.Work.Dir, Stdin: bytes.NewReader(probePayload), Timeout: 10 * time.Second, Cap: 1 << 16})
	if err != nil {
		return "could not run " + engine + ": " + err.Error()
	}
	if res.TimedOut {
		return "the hook did not answer within 10 seconds"
	}
	var a struct {
		Decision string `json:"decision"`
	}
	if json.Unmarshal(res.Stdout, &a) != nil || a.Decision != "deny" {
		return "the hook did not deny a call it must deny (exit " + strconv.Itoa(res.ExitCode) + ": " + strings.TrimSpace(capText(string(res.Stdout)+string(res.Stderr), 200)) + ")"
	}
	return ""
}

// OpenCodeCheck is the OpenCode plugin's self-test; tests replace it. It answers the plugin format to write ("1" or
// "2", the OpenCode major version) and "" when the test passed, or what failed.
var OpenCodeCheck = openCodeCheck

// OpenCodeMajor asks OpenCode for its major version, "1" or "2", and answers "" when it is not there; tests replace it.
var OpenCodeMajor = func(e *Engine) string {
	res, err := platform.Run(platform.Cmd{Args: []string{"opencode", "--version"}, Dir: e.Work.Dir, Timeout: 15 * time.Second, Cap: 1 << 12})
	if err != nil || res.TimedOut || res.ExitCode != 0 {
		return ""
	}
	return pluginFormat(string(res.Stdout))
}

// openCodeCheck reads OpenCode's version, then calls the engine at its recorded path as the plugin does, in dry-run
// mode: a write to the vault's configuration must be denied and a read of README.md allowed.
func openCodeCheck(e *Engine, engine string) (string, string) {
	res, err := platform.Run(platform.Cmd{Args: []string{"opencode", "--version"}, Dir: e.Work.Dir, Timeout: 15 * time.Second, Cap: 1 << 12})
	switch {
	case err != nil:
		return "", "OpenCode was not found (" + err.Error() + "); install it, then run 'agentready adapter update opencode'"
	case res.TimedOut || res.ExitCode != 0:
		return "", "'opencode --version' did not answer (exit " + strconv.Itoa(res.ExitCode) + ")"
	}
	format := pluginFormat(string(res.Stdout))
	if format == "" {
		return "", "could not read OpenCode's version from " + strconv.Quote(capText(strings.TrimSpace(string(res.Stdout)), 80))
	}
	vault := ".agentready"
	if rel, err := filepath.Rel(e.V.Root, e.V.Dir); err == nil {
		vault = filepath.ToSlash(rel)
	}
	for _, c := range []struct{ tool, path, want string }{{"write", vault + "/config.yaml", guard.Deny}, {"read", "README.md", guard.Allow}} {
		payload, _ := json.Marshal(map[string]any{"tool": c.tool, "args": map[string]any{"filePath": c.path, "content": "self-test"}, "cwd": e.Work.Dir})
		r, err := platform.Run(platform.Cmd{Args: []string{engine, "hook", "agent", "--tool", "opencode", "--event", "pre-tool", "--dry-run"},
			Dir: e.Work.Dir, Stdin: bytes.NewReader(payload), Timeout: 10 * time.Second, Cap: 1 << 16})
		if err != nil {
			return "", "could not run " + engine + ": " + err.Error()
		}
		var a struct {
			Decision string `json:"decision"`
			Reason   string `json:"reason"`
		}
		if json.Unmarshal(r.Stdout, &a) != nil || a.Decision != c.want {
			return "", "the engine answered " + strconv.Quote(a.Decision) + " to a " + c.tool + " of " + c.path + ", not " + c.want +
				strings.TrimSuffix(" ("+capText(a.Reason, 120)+")", " ()")
		}
	}
	return format, ""
}

// pluginInPlace is the format of the plugin an earlier install wrote and that is still there, "" when there is none.
func (e *Engine) pluginInPlace(rec AdapterRecord) string {
	for _, f := range rec.Files {
		if f.Path != adapter.OpenCodePluginPath {
			continue
		}
		abs, err := e.projectPath(f.Path)
		if err != nil {
			return ""
		}
		b, _, _ := readMaybe(abs)
		return adapter.OpenCodePluginFormat(b)
	}
	return ""
}

// pluginFormat is the plugin format for what 'opencode --version' prints: "2" from 2.x on, "1" before; "" when it
// names no version.
func pluginFormat(version string) string {
	digits := ""
	for _, r := range version {
		if r >= '0' && r <= '9' {
			digits += string(r)
		} else if digits != "" {
			break
		}
	}
	major, err := strconv.Atoi(digits)
	switch {
	case err != nil || major == 0:
		return ""
	case major >= 2:
		return "2"
	}
	return "1"
}

// formatStatus says when OpenCode's files are written for another version of it than the one that is installed: version
// 1 does not start with the settings of version 2, and neither loads the other's plugin. "" when they fit, or when
// OpenCode does not answer.
func (e *Engine) formatStatus(rec AdapterRecord) string {
	major := OpenCodeMajor(e)
	if major == "" {
		return ""
	}
	written := e.pluginInPlace(rec)
	for _, f := range rec.Files {
		if f.Mode == ModeJSON && (written == "" || written == major) {
			written = adapter.OpenCodeConfigMajor(f.Fragment)
		}
	}
	if written == "" || written == major {
		return ""
	}
	return "OpenCode " + major + " is installed, but its files are written for OpenCode " + written + ", so it may not start, or start without the guard"
}

// OpenCodePluginWritten reports whether OpenCode's plugin is one of the files in place; the option alone does not
// write it, because its self-test may have failed.
func (e *Engine) OpenCodePluginWritten() bool {
	m, err := e.adapterManifest()
	return err == nil && e.pluginInPlace(m.Tools[adapter.ToolOpenCode]) != ""
}

// pluginStatus runs the plugin's self-test for adapter status and says whether the plugin is in place.
func (e *Engine) pluginStatus(rec AdapterRecord) string {
	if _, problem := OpenCodeCheck(e, rec.Engine); problem != "" {
		return "self-test failed: " + problem
	}
	for _, f := range rec.Files {
		if f.Path == adapter.OpenCodePluginPath {
			return "ok"
		}
	}
	return "the self-test passes now but the plugin is not written; run 'agentready adapter update opencode'"
}
