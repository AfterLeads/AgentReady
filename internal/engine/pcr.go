package engine

import (
	"encoding/json"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/speccheck"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/trace"
)

// maxRecordBytes bounds the size of a change request record read back.
const maxRecordBytes = 4 << 20

// ChangeView is a change request with its rendered record.
type ChangeView struct {
	Change      *state.Change `json:"change"`
	File        string        `json:"file"`
	UnderChange []string      `json:"under_change"`
	Impact      *trace.Impact `json:"impact,omitempty"`
	Proposal    *Proposal     `json:"proposal,omitempty"`
	Restored    []string      `json:"restored,omitempty"`
	Next        string        `json:"next"`
	Text        string        `json:"-"`
}

// changeFile is the vault-relative path of a change request's record.
func changeFile(p *items.Plan, id string) string { return path.Join(p.Dir, "changes", id+".md") }

// openChange returns the open change request of a plan, or nil.
func (e *Engine) openChange(planID string) *state.Change {
	if ps := e.State.Plans[planID]; ps != nil && ps.Change != "" {
		if c := e.State.Changes[ps.Change]; c != nil && c.Open() {
			return c
		}
	}
	return nil
}

// underChange lists the plan files that differ from the base revision of an open change request: the files it
// changes, whether they were edited before or after it was opened.
func (e *Engine) underChange(s *items.Set, p *items.Plan, c *state.Change) []string {
	base, err := e.Revision(p, c.Base)
	if err != nil {
		return nil
	}
	return plan.Compare(base.Items, plan.ManifestItems(s, p)).Files()
}

// UnderChangeFunc returns, for a unit of work, the open change request of its plan and the files the unit rests on
// that the request changes. Work on them waits for the decision.
func (e *Engine) UnderChangeFunc(s *items.Set) func(feature, task string) (string, []string) {
	return func(feature, task string) (string, []string) {
		f := s.Features[s.Resolve(feature)]
		if f == nil {
			return "", nil
		}
		p := s.Plans[f.Plan]
		c := e.openChange(f.Plan)
		if p == nil || c == nil {
			return "", nil
		}
		base, err := e.Revision(p, c.Base)
		if err != nil {
			return "", nil
		}
		return c.ID, plan.Drifted(base.Items, plan.ManifestItems(s, p), plan.Affected(s, f.ID, s.Resolve(task)))
	}
}

// findChange resolves a change request by its identifier, or by its plan's identifier when that plan has one open.
func (e *Engine) findChange(s *items.Set, id string) (*state.Change, *items.Plan, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		var open []*state.Change
		for _, k := range sortedKeys(e.State.Changes) {
			if c := e.State.Changes[k]; c.Open() {
				open = append(open, c)
			}
		}
		if len(open) != 1 {
			return nil, nil, core.M("AR-E0709", "{what}", "this command", "{need}", "a change request", "{why}", strconv.Itoa(len(open))+" change requests are open",
				"{do}", "name one: 'agentready pcr show <AR-PCR-…>'")
		}
		return open[0], s.Plans[open[0].Plan], nil
	}
	if p := s.Plans[s.Resolve(id)]; p != nil {
		if c := e.openChange(p.ID); c != nil {
			return c, p, nil
		}
		return nil, nil, core.M("AR-E0846", "{plan}", p.ID)
	}
	c := e.State.Changes[id]
	if c == nil {
		return nil, nil, notFound(id, "change request", "run 'agentready plan status <plan>' to see its open change request")
	}
	p := s.Plans[c.Plan]
	if p == nil {
		return nil, nil, notFound(c.Plan, "plan", "run 'agentready plan list'")
	}
	return c, p, nil
}

// PCROpen opens a change request on a plan's approved baseline. The files that already differ from the
// baseline are attributed to it.
func (e *Engine) PCROpen(planID, reason string) (*ChangeView, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "pcr open", "{need}", "--reason", "{why}", "a change request records why the approved plan changes", "{do}", "pass --reason \"<why>\"")
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	ps := e.State.Plans[p.ID]
	if ps == nil || ps.Baseline == 0 {
		return nil, core.M("AR-E0844", "{plan}", p.ID)
	}
	if c := e.openChange(p.ID); c != nil {
		return nil, core.M("AR-E0843", "{plan}", p.ID, "{pcr}", c.ID)
	}
	base := e.baselineOf(p)
	if base == nil {
		return nil, core.M("AR-E0813", "{plan}", p.ID, "{rev}", strconv.Itoa(ps.Baseline))
	}
	files := plan.Compare(base.Items, plan.ManifestItems(s, p)).Files()
	var out *ChangeView
	err = e.Mutate("pcr open", func(t *Tx) error {
		id, err := e.V.Allocate(core.KindPCR)
		if err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "pcr.opened", Subject: map[string]string{"pcr": id, "plan": p.ID},
			Data: map[string]any{"base_revision": ps.Baseline, "reason": reason, "by": e.ActorName(), "files": orEmpty(files)}}); err != nil {
			return err
		}
		c := e.State.Changes[id]
		out = &ChangeView{Change: c, File: changeFile(p, id), UnderChange: orEmpty(files),
			Next: "edit the items of " + p.ID + ", then run 'agentready pcr propose " + id + "'"}
		out.Text = renderChange(c, nil, nil, nil, "")
		if err := e.V.Write(out.File, []byte(out.Text)); err != nil {
			return err
		}
		t.Commit("pcr open " + id + " (" + p.ID + " revision " + strconv.Itoa(ps.Baseline) + "): " + reason)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PCRPropose runs the proposal checks, computes the diff against the base revision and the impact, renders the
// record and records the proposed revision.
func (e *Engine) PCRPropose(id string) (*ChangeView, error) {
	s0, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	c, p, err := e.findChange(s0, id)
	if err != nil {
		return nil, err
	}
	if !c.Open() {
		return nil, core.M("AR-E0847", "{pcr}", c.ID, "{status}", c.Status)
	}
	if files := e.underChange(s0, p, c); len(files) == 0 {
		return nil, core.M("AR-E0845", "{pcr}", c.ID, "{rev}", strconv.Itoa(c.Base), "{plan}", p.ID)
	}
	s, p, res, err := e.proposalChecks(p.ID)
	if err != nil {
		return &ChangeView{Change: c, Proposal: res}, err
	}
	files := e.underChange(s, p, c)
	im := trace.ImpactOf(s, e.State, changedItems(s, files))
	out := &ChangeView{Change: c, File: changeFile(p, c.ID), UnderChange: files, Impact: &im, Proposal: res}
	err = e.recordRevision(s, p, c.Reason, c, res, func(t *Tx, m *plan.Manifest) error {
		if err := t.Emit(eventlog.Event{Type: "pcr.proposed", Subject: map[string]string{"pcr": c.ID, "plan": p.ID},
			Data: map[string]any{"revision": m.Revision, "hash": m.Hash, "files": files, "impact": im}}); err != nil {
			return err
		}
		out.Change = e.State.Changes[c.ID]
		out.Text = renderChange(out.Change, m, &im, res, "")
		return e.V.Write(out.File, []byte(out.Text))
	})
	if err != nil {
		return out, err
	}
	out.Next = "request the plan review of revision " + strconv.Itoa(out.Change.Revision) + " with 'agentready review request --plan " + p.ID + "'"
	return out, nil
}

// PCRCancel withdraws a change request: its proposed revision is withdrawn and the base content is restored, after the
// edits as they stood were committed to the vault history.
func (e *Engine) PCRCancel(id, reason string) (*ChangeView, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "pcr cancel", "{need}", "--reason", "{why}", "a cancelled change request records why", "{do}", "pass --reason \"<why>\"")
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	c, p, err := e.findChange(s, id)
	if err != nil {
		return nil, err
	}
	if !c.Open() {
		return nil, core.M("AR-E0847", "{pcr}", c.ID, "{status}", c.Status)
	}
	out := &ChangeView{File: changeFile(p, c.ID)}
	err = e.Mutate("pcr cancel", func(t *Tx) error {
		if c.Revision > 0 {
			if m, err := e.Revision(p, c.Revision); err == nil && m.Status == "proposed" {
				m.Status, m.DecidedAt = "withdrawn", e.Stamp()
				if err := e.V.WriteJSON(plan.RevisionFile(p.Dir, m.Revision), m); err != nil {
					return err
				}
			}
		}
		restored, retired, err := e.restoreBase(s, p, c)
		if err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "pcr.decided", Subject: map[string]string{"pcr": c.ID, "plan": p.ID},
			Data: map[string]any{"outcome": "cancelled", "revision": c.Revision, "reason": reason, "restored": orEmpty(restored), "retired": orEmpty(retired)}}); err != nil {
			return err
		}
		out.Change, out.Restored = e.State.Changes[c.ID], restored
		if err := e.decideChangeFile(p, out.Change, "cancelled: "+reason+"; the base content of revision "+strconv.Itoa(c.Base)+" was restored"); err != nil {
			return err
		}
		t.Commit("pcr cancel " + c.ID + ": " + reason)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Next = "revision " + strconv.Itoa(c.Base) + " of " + p.ID + " stays the baseline"
	return out, nil
}

// PCRShow returns a change request with its record and, while it is open, the files it changes.
func (e *Engine) PCRShow(id string) (*ChangeView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	c, p, err := e.findChange(s, id)
	if err != nil {
		return nil, err
	}
	out := &ChangeView{Change: c, File: changeFile(p, c.ID), UnderChange: []string{}}
	if c.Open() {
		out.UnderChange = orEmpty(e.underChange(s, p, c))
	}
	if b, err := platform.ReadFile(e.V.Path(out.File), maxRecordBytes); err == nil {
		out.Text = string(b)
	}
	switch c.Status {
	case "open":
		out.Next = "edit the items, then run 'agentready pcr propose " + c.ID + "'"
	case "proposed":
		out.Next = "plan review of revision " + strconv.Itoa(c.Revision) + ", then 'agentready approval request --plan " + p.ID + "'"
	default:
		out.Next = "nothing: the change request is " + c.Status
	}
	return out, nil
}

// restoreBase writes back the base revision's content of every file the change request changed: changed and removed
// files from the base tag, added files deleted. The edits as they stood are committed to the vault history first.
// It also returns the identifiers created since the base whose files the restore removed: they are retired, never
// reused (the counters do not go back), and no longer expected on disk.
func (e *Engine) restoreBase(s *items.Set, p *items.Plan, c *state.Change) (restored, retired []string, err error) {
	base, err := e.Revision(p, c.Base)
	if err != nil {
		return nil, nil, err
	}
	files := plan.Compare(base.Items, plan.ManifestItems(s, p)).Files()
	if c.Revision > 0 {
		if m, err := e.Revision(p, c.Revision); err == nil {
			for _, f := range plan.Compare(base.Items, m.Items).Files() {
				if !contains(files, f) {
					files = append(files, f)
				}
			}
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, nil, nil
	}
	if _, err := e.V.Commit(c.ID + ": the edits as they stood before the base content was restored"); err != nil {
		return nil, nil, err
	}
	tag := plan.RevisionTag(p.ID, c.Base)
	for _, f := range files {
		if _, inBase := base.Items[f]; !inBase {
			for id, file := range e.State.Items {
				if file == f {
					retired = append(retired, id)
				}
			}
			if err := platform.Remove(e.V.Path(f)); err != nil && platform.Exists(e.V.Path(f)) {
				return nil, nil, err
			}
			continue
		}
		b, ok, err := e.V.Show(tag, f)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			return nil, nil, core.M("AR-E0848", "{file}", f, "{tag}", tag)
		}
		if err := e.V.Write(f, b); err != nil {
			return nil, nil, err
		}
	}
	sort.Strings(retired)
	return files, retired, nil
}

// decideChange ends the change request behind a decided plan revision (called from decidePlan).
func (e *Engine) decideChange(tx *Tx, s *items.Set, p *items.Plan, rev int, approved bool, apr string) error {
	var c *state.Change
	for _, k := range sortedKeys(e.State.Changes) {
		if x := e.State.Changes[k]; x.Plan == p.ID && x.Revision == rev && x.Open() {
			c = x
		}
	}
	if c == nil {
		return nil
	}
	data := map[string]any{"outcome": "approved", "revision": rev, "approval": apr}
	note := "approved through " + apr + ": revision " + strconv.Itoa(rev) + " is the baseline"
	if !approved {
		restored, retired, err := e.restoreBase(s, p, c)
		if err != nil {
			return err
		}
		data["outcome"], data["restored"], data["retired"] = "rejected", orEmpty(restored), orEmpty(retired)
		note = "denied through " + apr + ": the base content of revision " + strconv.Itoa(c.Base) + " was restored; the rejected edits stay in the vault history"
	}
	if err := tx.Emit(eventlog.Event{Type: "pcr.decided", Subject: map[string]string{"pcr": c.ID, "plan": p.ID}, Data: data}); err != nil {
		return err
	}
	return e.decideChangeFile(p, e.State.Changes[c.ID], note)
}

// decideChangeFile records the outcome in the change request's record.
func (e *Engine) decideChangeFile(p *items.Plan, c *state.Change, note string) error {
	f := changeFile(p, c.ID)
	b, err := platform.ReadFile(e.V.Path(f), maxRecordBytes)
	if err != nil {
		b = []byte(renderChange(c, nil, nil, nil, ""))
	}
	text := string(b)
	if i := strings.Index(text, "\nstatus: "); i >= 0 {
		j := strings.Index(text[i+1:], "\n")
		text = text[:i+1] + "status: " + c.Status + text[i+1+j:]
	}
	if i := strings.Index(text, "\n## Decision\n"); i >= 0 {
		text = text[:i]
	}
	text = strings.TrimRight(text, "\n") + "\n\n## Decision\n\n" + strings.ToUpper(c.Status[:1]) + c.Status[1:] + " at " + c.DecidedAt + ": " + note + "\n"
	return e.V.Write(f, []byte(text))
}

// changedItems maps changed files to the identifiers of the plan items they define.
func changedItems(s *items.Set, files []string) []string {
	byFile := map[string][]string{}
	for id, f := range s.Defined {
		switch core.KindOf(id) {
		case core.KindREQ, core.KindNFR, core.KindSPEC, core.KindADR, core.KindFEAT, core.KindTASK:
			byFile[f] = append(byFile[f], id)
		}
	}
	var out []string
	for _, f := range files {
		ids := byFile[f]
		sort.Strings(ids)
		out = append(out, ids...)
	}
	return out
}

func quoteYAML(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// renderChange renders the record of a change request: frontmatter, the diff, the checks and the impact.
func renderChange(c *state.Change, m *plan.Manifest, im *trace.Impact, res *Proposal, decision string) string {
	var b strings.Builder
	b.WriteString("---\nid: " + c.ID + "\nplan: " + c.Plan + "\nbase_revision: " + strconv.Itoa(c.Base) + "\n")
	if c.Revision > 0 {
		b.WriteString("proposed_revision: " + strconv.Itoa(c.Revision) + "\n")
	}
	b.WriteString("status: " + c.Status + "\nreason: " + quoteYAML(c.Reason) + "\n---\n\n")
	b.WriteString("# " + c.ID + ": change request on " + c.Plan + "\n\nGenerated by AgentReady; do not edit.\n\n")
	b.WriteString("Opened at " + c.OpenedAt + " by " + dashIfEmpty(c.By) + " on revision " + strconv.Itoa(c.Base) + ": " + c.Reason + "\n")
	if len(c.Files) > 0 {
		b.WriteString("\nAlready different from the baseline when it was opened: " + strings.Join(c.Files, ", ") + "\n")
	}
	if m == nil || m.Diff == nil {
		b.WriteString("\n## Summary\n\nNot proposed yet.\n")
		return b.String()
	}
	d := m.Diff
	b.WriteString("\n## Summary\n\nRevision " + strconv.Itoa(m.Revision) + " changes revision " + strconv.Itoa(c.Base) + ": " +
		strconv.Itoa(len(d.Added)) + " added, " + strconv.Itoa(len(d.Changed)) + " changed, " + strconv.Itoa(len(d.Removed)) + " removed (" + m.Hash + ").\n")
	for _, part := range []struct {
		name  string
		files []string
	}{{"Added", d.Added}, {"Changed", d.Changed}, {"Removed", d.Removed}} {
		if len(part.files) == 0 {
			continue
		}
		b.WriteString("\n### " + part.name + "\n\n")
		for _, f := range part.files {
			b.WriteString("- " + f + "\n")
		}
	}
	b.WriteString("\n## Checks\n\nlint, plan check, trace and spec check: no errors.\n")
	if res != nil && res.Score != nil {
		b.WriteString("Completeness: " + speccheck.FormatScore(res.Score.Score) + " (minimum " + strconv.Itoa(res.Score.Min) + ").\n")
	}
	if im != nil {
		b.WriteString("\n## Impact\n\n")
		for _, part := range []struct {
			name string
			ids  []string
		}{{"Requirements", im.Requirements}, {"Criteria", im.Criteria}, {"Specifications", im.Specs}, {"Features", im.Features},
			{"Tasks", im.Tasks}, {"Tests", im.Tests}, {"Reviews", im.Reviews}, {"Approvals", im.Approvals}} {
			b.WriteString("- " + part.name + ": " + dashList(part.ids) + "\n")
		}
	}
	if decision != "" {
		b.WriteString("\n## Decision\n\n" + decision + "\n")
	}
	return b.String()
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func dashList(l []string) string {
	if len(l) == 0 {
		return "—"
	}
	return strings.Join(l, ", ")
}
