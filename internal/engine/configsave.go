package engine

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/request"
)

// ConfigChange is one setting a new configuration changes: a dotted key, or gates.<id> for one gate.
type ConfigChange struct {
	Key  string `json:"key"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

// ConfigPreview says what saving a configuration would change and whether a person must confirm it.
type ConfigPreview struct {
	Changes []ConfigChange `json:"changes"`
	// Weakens lists every way the new configuration loosens protection: against config.yaml as it is now and
	// against the approved policy. Saving any of them needs a person at the terminal.
	Weakens []string `json:"weakens"`
	// NeedsPerson is true when Weakens is not empty.
	NeedsPerson bool `json:"needs_person"`
	// PolicyRequest is true when the save also files and approves a policy request, because the configuration is
	// weaker than the approved policy.
	PolicyRequest bool `json:"policy_request"`
}

// ConfigSaveResult is what saving the configuration did.
type ConfigSaveResult struct {
	Saved     bool           `json:"saved"`
	Path      string         `json:"path"` // the full path of config.yaml
	Seq       int64          `json:"seq,omitempty"`
	Changes   []ConfigChange `json:"changes"`
	Weakens   []string       `json:"weakens"`
	Policy    string         `json:"policy_request,omitempty"` // the policy request filed and approved with the save
	Confirmed bool           `json:"confirmed"`                // a person confirmed it at the terminal
}

// ConfigFileSHA is the SHA-256 of config.yaml as it is on disk, so that a page that loaded it can tell whether it
// changed since.
func (e *Engine) ConfigFileSHA() string {
	b, err := platform.ReadFile(e.V.Path("config.yaml"), 64<<20)
	if err != nil {
		return ""
	}
	return sha256Hex(b)
}

// ConfigText is config.yaml as it is on disk.
func (e *Engine) ConfigText() string {
	b, _ := platform.ReadFile(e.V.Path("config.yaml"), 64<<20)
	return string(b)
}

// ConfigPath is the full path of config.yaml.
func (e *Engine) ConfigPath() string { return e.V.Path("config.yaml") }

// normaliseConfig fixes what a settings editor may not change: the schema version and the adapters, which the
// adapter commands keep.
func (e *Engine) normaliseConfig(next config.Config) config.Config {
	next.SchemaVersion = config.SchemaVersion
	next.Adapters = config.Adapters{Installed: append([]string{}, e.Cfg.Adapters.Installed...)}
	if next.Adapters.Installed == nil {
		next.Adapters.Installed = []string{}
	}
	return next
}

// PreviewConfig compares a configuration with config.yaml and the approved policy. It writes nothing.
func (e *Engine) PreviewConfig(next config.Config) (*ConfigPreview, error) {
	next = e.normaliseConfig(next)
	if err := next.Validate(); err != nil {
		return nil, err
	}
	p := &ConfigPreview{Changes: configChanges(e.Cfg, next), Weakens: []string{}}
	nextPol := config.PolicyOf(next)
	seen := map[string]bool{}
	add := func(ws []string) {
		for _, w := range ws {
			if !seen[w] {
				seen[w] = true
				p.Weakens = append(p.Weakens, w)
			}
		}
	}
	add(config.Weakenings(config.PolicyOf(e.Cfg), nextPol))
	if e.Cfg.Profile != "lazy" && next.Profile == "lazy" {
		// Under another profile the lazy settings do nothing and nothing guards them, so a person sees the ones that let
		// AgentReady approve more than usual before they count.
		add(config.LazyLooser(config.Defaults().Lazy, next.Lazy))
	}
	if approved, err := e.approvedPolicy(); err != nil {
		return nil, err
	} else if approved != nil {
		if w := config.Weakenings(*approved, nextPol); len(w) > 0 {
			add(w)
			p.PolicyRequest = true
		}
	}
	p.NeedsPerson = len(p.Weakens) > 0
	return p, nil
}

// SaveConfig writes a configuration to config.yaml, keeping the earlier file so that 'undo' can put it back. A
// configuration that loosens protection is written only when person is true, which the caller sets once a person
// confirmed the change at their own terminal; when it is weaker than the approved policy, the save also files the
// policy request and records that person's approval, so that work goes on under the new rules.
func (e *Engine) SaveConfig(next config.Config, person bool, reason string) (*ConfigSaveResult, error) {
	return e.saveConfig(next, person, configSave{Reason: reason, Where: "the settings page", Channel: "tty",
		Note: "confirmed by a person at the terminal of agentready ui"})
}

// configSave says where a configuration comes from and how the person behind it decided.
type configSave struct {
	Reason  string
	Where   string // named in the vault's history and in the undo list
	Channel string // how the person decided, for the policy request a weaker configuration needs
	Note    string
	Extra   func(*Tx) error // runs in the change that writes the file
}

func (e *Engine) saveConfig(next config.Config, person bool, how configSave) (*ConfigSaveResult, error) {
	next = e.normaliseConfig(next)
	if err := next.Validate(); err != nil {
		return nil, err
	}
	out := RenderConfig(next)
	parsed, err := config.Parse(out)
	if err != nil {
		return nil, core.Internal(err) // invariant: a valid configuration reads back
	}
	p, err := e.PreviewConfig(parsed)
	if err != nil {
		return nil, err
	}
	res := &ConfigSaveResult{Path: e.ConfigPath(), Changes: p.Changes, Weakens: p.Weakens, Confirmed: person && p.NeedsPerson}
	if len(p.Changes) == 0 && bytes.Equal(out, []byte(e.ConfigText())) {
		return res, nil
	}
	if p.NeedsPerson && !person {
		return nil, core.M("AR-E1201", "{changes}", joinSemi(p.Weakens)).With("weakens", p.Weakens)
	}
	if how.Extra == nil { // the settings page switches Lazy mode too
		if ev := e.lazySwitchEvent(parsed, how.Channel); ev != nil {
			how.Extra = func(t *Tx) error { return t.Emit(*ev) }
		}
	}
	if p.PolicyRequest { // a key that cannot be used must stop the save before the file changes, not between the two
		if _, err := e.approvalKey(true); err != nil {
			return nil, err
		}
	}
	before, was := []byte(e.ConfigText()), e.Cfg
	if err := e.writeConfig(parsed, out, p, how); err != nil {
		if !bytes.Equal(before, out) && e.ConfigFileSHA() == sha256Hex(out) { // the file is written, and what follows failed
			e.Cfg, e.cfgSHA = parsed, sha256Hex(out)
			e.takeBack(was, before, how)
		}
		return nil, err
	}
	res.Saved = true
	if last, ok, _ := e.Log.LastEvent(); ok {
		res.Seq = last.Seq
	}
	if p.PolicyRequest {
		id, err := e.approveWeakerPolicy(how)
		if err != nil {
			e.takeBack(was, before, how)
			return nil, err
		}
		res.Policy = id
	}
	return res, nil
}

// takeBack puts the earlier config.yaml back when a save, or the approval that a weaker one needs, could not be recorded,
// so that the project is not left with settings nobody approved. What stopped the save can stop the record of this too;
// the file is back in any case.
func (e *Engine) takeBack(was config.Config, before []byte, how configSave) {
	ev := e.lazySwitchEvent(was, how.Channel)
	how.Where, how.Reason, how.Extra = how.Where+", taken back", "the change could not be recorded", func(t *Tx) error {
		if ev == nil {
			return nil
		}
		return t.Emit(*ev)
	}
	_ = e.writeConfig(was, before, &ConfigPreview{Changes: configChanges(e.Cfg, was), Weakens: []string{}, NeedsPerson: true, PolicyRequest: true}, how)
	if len(before) > 0 && e.ConfigFileSHA() != sha256Hex(before) {
		_ = e.V.Write("config.yaml", before)
	}
	e.Cfg, e.cfgSHA = was, e.ConfigFileSHA()
}

// writeConfig writes the file under the vault lock and records the change. A stricter or equal configuration is
// adopted as the approved policy by the same change; a weaker one skips the policy check here, since the person who
// confirmed it approves the policy request right after.
func (e *Engine) writeConfig(next config.Config, out []byte, p *ConfigPreview, how configSave) error {
	exempt := e.PolicyExempt
	if p.NeedsPerson && p.PolicyRequest {
		e.PolicyExempt, e.Human = true, true
	} else { // nothing the approved policy forbids; in a project with no policy yet, this change adopts it as the first one
		e.policyNext, e.Human = &next, e.Human || p.NeedsPerson
	}
	defer func() { e.PolicyExempt, e.policyNext = exempt, nil }()
	err := e.Mutate("config save", func(t *Tx) error {
		if e.cfgSHA != "" && e.ConfigFileSHA() != e.cfgSHA {
			return core.M("AR-E1206")
		}
		saved, err := e.saveForUndo("config.yaml")
		if err != nil {
			return err
		}
		if err := e.V.Write("config.yaml", out); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "config.saved", Subject: map[string]string{},
			Data: map[string]any{"previous": saved, "sha": sha256Hex(out), "changes": len(p.Changes), "weakens": p.Weakens,
				"confirmed": p.NeedsPerson, "reason": how.Reason, "where": how.Where}}); err != nil {
			return err
		}
		if how.Extra != nil {
			if err := how.Extra(t); err != nil {
				return err
			}
		}
		t.Commit("config: " + core.Count(len(p.Changes), "setting") + " changed in " + how.Where)
		return nil
	})
	if err != nil {
		return err
	}
	e.Cfg, e.cfgSHA = next, sha256Hex(out)
	return nil
}

// approveWeakerPolicy files the policy request for config.yaml as it is now and records the approval of the person
// who confirmed the change, then adopts it. The caller has proved that person.
func (e *Engine) approveWeakerPolicy(how configSave) (string, error) {
	exempt := e.PolicyExempt
	e.PolicyExempt, e.Human = true, true
	v, err := e.FileRequest(RequestOptions{Kind: request.Policy, Reason: how.Reason})
	if err != nil {
		e.PolicyExempt = exempt
		return "", err
	}
	if _, err := e.Decide(v.ID, true, how.Note, how.Channel); err != nil {
		e.PolicyExempt = exempt
		return v.ID, err
	}
	e.PolicyExempt = exempt
	// The next change adopts an approved policy; this one does it at once, so status shows it.
	return v.ID, e.Mutate("config adopt", func(*Tx) error { return nil })
}

// configUndoPick finds the settings change to undo (entry seq, or the newest one with 0) and what putting back its
// earlier file would change.
func (e *Engine) configUndoPick(seq int64) (*UndoEntry, config.Config, *ConfigPreview, error) {
	var back config.Config
	list, err := e.ConfigSaves()
	if err != nil {
		return nil, back, nil, err
	}
	var pick *UndoEntry
	for i := range list {
		u := &list[i]
		if (seq == 0 && u.Next()) || u.Seq == seq {
			pick = u
			break
		}
	}
	if pick == nil {
		return nil, back, nil, core.M("AR-E0980")
	}
	if !pick.Undoable {
		return nil, back, nil, core.M("AR-E0988", "{what}", pick.What, "{why}", pick.Why)
	}
	b, err := platform.ReadFile(e.V.Path(pick.restore), 64<<20)
	if err != nil {
		return nil, back, nil, core.M("AR-E0988", "{what}", pick.What, "{why}", "the saved copy cannot be read")
	}
	if back, err = config.Parse(b); err != nil {
		return nil, back, nil, err
	}
	p, err := e.PreviewConfig(back)
	if err != nil {
		return nil, back, nil, err
	}
	return pick, back, p, nil
}

// ConfigSaves lists the recorded changes of config.yaml that undo can put back, newest first.
func (e *Engine) ConfigSaves() ([]UndoEntry, error) {
	list, err := e.UndoList(1 << 30)
	if err != nil {
		return nil, err
	}
	out := []UndoEntry{}
	for _, u := range list {
		if u.Target == "config.yaml" {
			out = append(out, u)
		}
	}
	return out, nil
}

// PreviewConfigUndo says what undoing a settings change (entry seq, or the newest with 0) would change. It writes
// nothing.
func (e *Engine) PreviewConfigUndo(seq int64) (*ConfigPreview, error) {
	_, _, p, err := e.configUndoPick(seq)
	return p, err
}

// ConfigUndo puts back the config.yaml a recorded settings change replaced (entry seq, or the newest one with 0).
// Putting back a configuration that loosens protection needs person, as a save does; note says how the person confirmed.
func (e *Engine) ConfigUndo(seq int64, person bool, reason, note string) (*ConfigSaveResult, error) {
	pick, back, p, err := e.configUndoPick(seq)
	if err != nil {
		return nil, err
	}
	if p.NeedsPerson && !person {
		return nil, core.M("AR-E1201", "{changes}", joinSemi(p.Weakens)).With("weakens", p.Weakens)
	}
	if p.PolicyRequest {
		if _, err := e.approvalKey(true); err != nil {
			return nil, err
		}
	}
	exempt, before, was := e.PolicyExempt, []byte(e.ConfigText()), e.Cfg
	how := configSave{Reason: reason, Channel: "tty", Note: note, Where: "an undo"}
	if p.NeedsPerson {
		e.PolicyExempt, e.Human = true, true
	}
	u, err := e.Undo(pick.Seq)
	e.PolicyExempt = exempt
	if err != nil {
		if b, rerr := platform.ReadFile(e.V.Path(pick.restore), 64<<20); rerr == nil && !bytes.Equal(b, before) && e.ConfigFileSHA() == sha256Hex(b) {
			e.Cfg, e.cfgSHA = back, sha256Hex(b) // the file is written, and what follows failed
			e.takeBack(was, before, how)
		}
		return nil, err
	}
	e.Cfg, e.cfgSHA = back, e.ConfigFileSHA()
	res := &ConfigSaveResult{Saved: true, Path: e.ConfigPath(), Seq: u.Seq, Changes: p.Changes, Weakens: p.Weakens, Confirmed: person && p.NeedsPerson}
	if p.PolicyRequest {
		id, err := e.approveWeakerPolicy(how)
		if err != nil {
			e.takeBack(was, before, how)
			return nil, err
		}
		res.Policy = id
	}
	return res, nil
}

// AdapterOptions are the installed adapters, each with the options it was installed with.
func (e *Engine) AdapterOptions() (map[string][]string, error) {
	m, err := e.adapterManifest()
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for tool, rec := range m.Tools {
		out[tool] = append([]string{}, rec.Options...)
	}
	return out, nil
}

// configChanges lists what next changes against cur: each leaf key, and each gate by its id.
func configChanges(cur, next config.Config) []ConfigChange {
	out := []ConfigChange{}
	for _, k := range config.Keys() {
		if k == "gates" || k == "adapters.installed" || k == "schema_version" {
			continue
		}
		a, _ := cur.Get(k)
		b, _ := next.Get(k)
		if !sameJSON(a, b) {
			out = append(out, ConfigChange{Key: k, From: a, To: b})
		}
	}
	old := map[string]config.Gate{}
	for _, g := range cur.Gates {
		old[g.ID] = g
	}
	ids := map[string]bool{}
	for _, g := range next.Gates {
		ids[g.ID] = true
		o, ok := old[g.ID]
		switch {
		case !ok:
			out = append(out, ConfigChange{Key: "gates." + g.ID, From: nil, To: g})
		case !sameJSON(o, g):
			out = append(out, ConfigChange{Key: "gates." + g.ID, From: o, To: g})
		}
	}
	var gone []string
	for id := range old {
		if !ids[id] {
			gone = append(gone, id)
		}
	}
	sort.Strings(gone)
	for _, id := range gone {
		out = append(out, ConfigChange{Key: "gates." + id, From: old[id], To: nil})
	}
	return out
}

func sameJSON(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func joinSemi(list []string) string {
	var b bytes.Buffer
	for i, s := range list {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(s)
	}
	return b.String()
}

// configEntryWhat names a recorded settings change in the undo list.
func configEntryWhat(ev eventlog.Event) string {
	n, where := ev.Int("changes"), ev.Str("where")
	if where == "" {
		where = "the settings page"
	}
	return "the settings saved in " + where + " (" + core.Count(n, "setting") + ", entry " + strconv.FormatInt(ev.Seq, 10) + ")"
}
