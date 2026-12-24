package engine

import (
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
)

// TaskStatuses are the summary statuses of a task in the order the progress views list them.
var TaskStatuses = []string{"planned", "in_progress", "blocked", "done", "reviewed", "approved", "merged"}

// ProgressGroup counts the tasks of a plan, phase or feature by summary status.
type ProgressGroup struct {
	ID     string         `json:"id"`
	Title  string         `json:"title"`
	Status string         `json:"status"`
	Total  int            `json:"total"`
	Counts map[string]int `json:"counts"`
}

// Activity is one recent event.
type Activity struct {
	TS      string `json:"ts"`
	Type    string `json:"type"`
	Subject string `json:"subject"`
	By      string `json:"by"`
}

// Progress is the content of views/PROGRESS.md.
type Progress struct {
	Updated  string          `json:"updated"`
	Totals   map[string]int  `json:"totals"`
	Plans    []ProgressGroup `json:"plans"`
	Phases   []ProgressGroup `json:"phases"`
	Features []ProgressGroup `json:"features"`
	Pending  []string        `json:"pending"`
	Blocked  []string        `json:"blocked"`
	Recent   []Activity      `json:"recent"`
	Gates    []GateView      `json:"gates"`
	Branches []BranchView    `json:"branches"`
	Rules    []RuleView      `json:"rules"`
}

// RecentLimit is how many events the progress view lists.
const RecentLimit = 10

// TaskSummary is the summary status of a task's engine state.
func TaskSummary(ts *state.Task, fs *state.Feature) string {
	switch {
	case fs != nil && fs.MergedAt != "":
		return "merged"
	case ts == nil:
		return "planned"
	case ts.Approved:
		// The approval facet: a human decision (or Lazy mode's mandate) covers the task; invalidation clears it.
		return "approved"
	case ts.Review == "passed" && ts.Work == "done":
		return "reviewed"
	case ts.Work == "done":
		return "done"
	case ts.Work == "blocked":
		return "blocked"
	case ts.Work == "active":
		return "in_progress"
	}
	return "planned"
}

func newCounts() map[string]int {
	m := map[string]int{}
	for _, s := range TaskStatuses {
		m[s] = 0
	}
	return m
}

// BuildProgress counts tasks per plan, phase and feature and lists what waits for a human, the blockers and the
// recent activity.
func (e *Engine) BuildProgress() (*Progress, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p := &Progress{Totals: newCounts(), Plans: []ProgressGroup{}, Phases: []ProgressGroup{}, Features: []ProgressGroup{},
		Pending: []string{}, Blocked: []string{}, Recent: []Activity{}}
	plans, phases, features := map[string]*ProgressGroup{}, map[string]*ProgressGroup{}, map[string]*ProgressGroup{}
	for _, id := range sortedKeys(s.Plans) {
		pl := s.Plans[id]
		status := "draft"
		if ps := e.State.Plans[id]; ps != nil && ps.Status != "" {
			status = ps.Status
		}
		plans[id] = &ProgressGroup{ID: id, Title: pl.Title, Status: status, Counts: newCounts()}
	}
	for _, id := range sortedKeys(s.Features) {
		f := s.Features[id]
		status := "planned"
		if fs := e.State.Features[id]; fs != nil && fs.Status != "" {
			status = fs.Status
		}
		features[id] = &ProgressGroup{ID: id, Title: f.Title, Status: status, Counts: newCounts()}
		if f.Phase != "" && phases[f.Phase] == nil {
			title, status := "", "planned"
			if ph := phaseOf(s, f.Phase); ph != nil {
				title = ph.Title
			}
			if st := e.State.Phases[f.Phase]; st != nil && st.Status != "" {
				status = st.Status
				if st.Tag != "" {
					status += " at " + st.Tag
				}
			}
			phases[f.Phase] = &ProgressGroup{ID: f.Phase, Title: title, Status: status, Counts: newCounts()}
		}
	}
	for _, tid := range sortedKeys(s.Tasks) {
		t := s.Tasks[tid]
		fid := s.Resolve(t.Feature)
		f := s.Features[fid]
		ts := e.State.Tasks[tid]
		st := TaskSummary(ts, e.State.Features[fid])
		p.Totals[st]++
		for _, g := range []*ProgressGroup{features[fid], plans[t.Plan], phaseGroup(phases, f)} {
			if g != nil {
				g.Counts[st]++
				g.Total++
			}
		}
		if ts != nil && ts.Work == "blocked" {
			line := tid + " " + t.Title + ": " + ts.Blocked + " (" + orDash(ts.BlockKind) + "; unblocked when " + orDash(ts.BlockUntil) + ")"
			p.Blocked = append(p.Blocked, line)
		}
	}
	for _, id := range sortedKeys(plans) {
		p.Plans = append(p.Plans, *plans[id])
	}
	for _, id := range sortedKeys(phases) {
		p.Phases = append(p.Phases, *phases[id])
	}
	for _, id := range sortedKeys(features) {
		p.Features = append(p.Features, *features[id])
	}
	p.Pending = e.pendingHuman(s)
	last, err := e.Log.Last(RecentLimit)
	if err != nil {
		return nil, err
	}
	ring := make([]Activity, 0, len(last))
	for _, ev := range last {
		by := ev.Actor.Session
		if by == "" {
			by = ev.Actor.Role
		}
		ring = append(ring, Activity{TS: ev.TS, Type: ev.Type, Subject: subjectLine(ev.Subject), By: by})
	}
	for i := len(ring) - 1; i >= 0; i-- {
		p.Recent = append(p.Recent, ring[i])
	}
	if len(p.Recent) > 0 {
		p.Updated = p.Recent[0].TS
	}
	titles := map[string]string{}
	for id, f := range s.Features {
		titles[id] = f.Title
	}
	p.Gates, p.Branches, p.Rules = e.gateViews(), e.branchViews(titles), e.ruleViews()
	return p, nil
}

func phaseOf(s *items.Set, id string) *items.Phase {
	for _, pl := range s.Plans {
		for i := range pl.Roadmap {
			if pl.Roadmap[i].Phase == id {
				return &pl.Roadmap[i]
			}
		}
	}
	return nil
}

func phaseGroup(m map[string]*ProgressGroup, f *items.Feature) *ProgressGroup {
	if f == nil {
		return nil
	}
	return m[f.Phase]
}

func subjectLine(m map[string]string) string {
	keys := sortedKeys(m)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return strings.Join(out, " ")
}

// pendingHuman lists what waits for a human decision.
func (e *Engine) pendingHuman(s *items.Set) []string {
	var list []HumanItem
	add := func(trigger, text string) { list = append(list, HumanItem{Trigger: trigger, Text: text}) }
	if e.State.Stop != nil {
		add("stop", "clear the emergency stop when it is safe: agentready stop --clear ("+e.State.Stop.Reason+")")
	}
	for _, id := range sortedKeys(e.State.Plans) {
		if ps := e.State.Plans[id]; ps.Proposed > 0 {
			add("approval", "decide on revision "+strconv.Itoa(ps.Proposed)+" of "+id+" (proposed)")
		}
	}
	for _, id := range sortedKeys(e.State.Approvals) {
		a := e.State.Approvals[id]
		if a.Status != "pending" {
			continue
		}
		switch a.Kind {
		case "request", "policy":
			what := a.Request
			if a.Target != "" {
				what += " " + a.Target
			}
			add("request", "decide on request "+id+" ("+what+"): agentready approve "+id+" or agentready deny "+id)
		default:
			add("approval", "decide on "+id+" ("+a.Kind+" "+a.Subject+"): agentready approve "+id+" or agentready deny "+id)
		}
	}
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" {
			trigger := "escalation"
			if x.Kind == "integrity" {
				trigger = "integrity"
			}
			add(trigger, "resolve "+id+" on "+x.Subject+": "+x.Cause)
		}
	}
	if e.State.Hooks == "" {
		add("environment", "install the git hooks: agentready hooks install")
	}
	for _, q := range s.Questions {
		if q.Status == "open" && len(q.Blocks) > 0 {
			add("", "answer "+q.ID+": "+q.Question)
		}
	}
	return HumanItems(e.Cfg.Triggers, list)
}

// HumanItem is something that waits on a human, with the intervention trigger that makes it one. An
// empty trigger is always shown: an open question that blocks planned work.
type HumanItem struct {
	Trigger string
	Text    string
}

// HumanTriggers are the configurable human intervention triggers.
var HumanTriggers = []string{"approval", "request", "escalation", "integrity", "stop", "environment"}

// HumanItems keeps the items whose trigger is listed in triggers, in order.
func HumanItems(triggers []string, list []HumanItem) []string {
	on := map[string]bool{"": true}
	for _, t := range triggers {
		on[t] = true
	}
	out := []string{}
	for _, it := range list {
		if on[it.Trigger] {
			out = append(out, it.Text)
		}
	}
	return out
}

var statusHeads = map[string]string{"planned": "Planned", "in_progress": "In progress", "blocked": "Blocked", "done": "Done",
	"reviewed": "Reviewed", "approved": "Approved", "merged": "Merged"}

// RenderProgress renders views/PROGRESS.md.
func RenderProgress(p *Progress) string {
	var b strings.Builder
	b.WriteString("# Progress\n<!-- generated by AgentReady; do not edit -->\n\n")
	total := 0
	var parts []string
	for _, st := range TaskStatuses {
		total += p.Totals[st]
		if n := p.Totals[st]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+strings.ToLower(statusHeads[st]))
		}
	}
	line := strconv.Itoa(total) + " tasks"
	if len(parts) > 0 {
		line += ": " + strings.Join(parts, ", ")
	}
	if p.Updated != "" {
		line += " · as of " + p.Updated
	}
	b.WriteString(line + "\n")
	table := func(title, first string, groups []ProgressGroup) {
		b.WriteString("\n## " + title + "\n\n")
		if len(groups) == 0 {
			b.WriteString("None.\n")
			return
		}
		b.WriteString("| " + first + " | Status | Tasks")
		for _, st := range TaskStatuses {
			b.WriteString(" | " + statusHeads[st])
		}
		b.WriteString(" |\n|---|---|---:")
		for range TaskStatuses {
			b.WriteString("|---:")
		}
		b.WriteString("|\n")
		for _, g := range groups {
			name := g.ID
			if g.Title != "" {
				name += " " + escapeCell(g.Title)
			}
			b.WriteString("| " + name + " | " + g.Status + " | " + strconv.Itoa(g.Total))
			for _, st := range TaskStatuses {
				b.WriteString(" | " + strconv.Itoa(g.Counts[st]))
			}
			b.WriteString(" |\n")
		}
	}
	table("Plans", "Plan", p.Plans)
	table("Phases", "Phase", p.Phases)
	table("Features", "Feature", p.Features)
	list := func(title string, l []string) {
		b.WriteString("\n## " + title + "\n\n")
		if len(l) == 0 {
			b.WriteString("None.\n")
			return
		}
		for _, x := range l {
			b.WriteString("- " + x + "\n")
		}
	}
	list("Waiting for a human", p.Pending)
	list("Blocked", p.Blocked)
	b.WriteString("\n## Recent activity\n\n")
	if len(p.Recent) == 0 {
		b.WriteString("None.\n")
	} else {
		b.WriteString("| When | Event | Subject | By |\n|---|---|---|---|\n")
		for _, a := range p.Recent {
			b.WriteString("| " + a.TS + " | " + a.Type + " | " + escapeCell(a.Subject) + " | " + escapeCell(a.By) + " |\n")
		}
	}
	return b.String()
}

func escapeCell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

// WriteProgress regenerates views/PROGRESS.md and the progress page.
func (e *Engine) WriteProgress() error {
	p, err := e.BuildProgress()
	if err != nil {
		return err
	}
	return e.WriteProgressViews(p, "")
}

// WriteProgressViews writes views/PROGRESS.md and views/PROGRESS.html from one progress. lang is the language the
// page opens in; "" keeps the one the page was last written in, or English.
func (e *Engine) WriteProgressViews(p *Progress, lang string) error {
	if err := e.V.Write("views/PROGRESS.md", []byte(RenderProgress(p))); err != nil {
		return err
	}
	if lang == "" {
		lang = e.PageLanguage()
	}
	page, err := RenderProgressPage(p, lang)
	if err != nil {
		return err
	}
	if err := e.ignorePage(); err != nil {
		return err
	}
	return e.V.Write(ProgressPage, page)
}

// ignorePage keeps the progress page out of the vault repository in a vault made before the page existed: the page
// is rebuilt from the state, and its policy hashes would read as secrets to the commit scan.
func (e *Engine) ignorePage() error {
	b, err := platform.ReadFile(e.V.Path(".gitignore"), 1<<20)
	if err != nil && platform.Exists(e.V.Path(".gitignore")) {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == ProgressPage {
			return nil
		}
	}
	text := strings.TrimRight(string(b), "\n")
	if text != "" {
		text += "\n"
	}
	return e.V.Write(".gitignore", []byte(text+ProgressPage+"\n"))
}
