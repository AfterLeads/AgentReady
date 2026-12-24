package engine

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/memory"
	"github.com/afterleads/agentready/internal/platform"
)

// ContextInput names what the reading list is for. Task or Feature may be combined with Role and
// Activity; with none of them only the "always" rules of the loading map apply.
type ContextInput struct {
	Task, Feature, Role, Activity string
}

// ContextRead is one place on the reading list with its size after expired entries are dropped.
type ContextRead struct {
	File    string `json:"file"`
	Section string `json:"section,omitempty"`
	Why     string `json:"why"`
	Lines   int    `json:"lines"`
	Missing bool   `json:"missing,omitempty"` // the map names a file or section that does not exist (yet)
	Text    string `json:"-"`
}

// ContextReport is the reading list within the budget.
type ContextReport struct {
	Subject    ContextSubject `json:"subject"`
	Reads      []ContextRead  `json:"reads"`
	Related    []memory.Entry `json:"related"`
	OverBudget []string       `json:"over_budget,omitempty"` // places left out because the budget was spent
	Expired    []string       `json:"expired,omitempty"`     // entries dropped because they expired
	Lines      int            `json:"lines"`
	Budget     int            `json:"budget"`
}

// ContextSubject is what the map was evaluated against.
type ContextSubject struct {
	Task       string   `json:"task,omitempty"`
	Feature    string   `json:"feature,omitempty"`
	Role       string   `json:"role,omitempty"`
	Activity   string   `json:"activity,omitempty"`
	Components []string `json:"components"`
	Tags       []string `json:"tags"`
}

// defaultMap is used when memory/INDEX.md has no loading map (an index written by hand or by an older version).
var defaultMap = []memory.MapRule{{When: "always", Read: []string{"PROJECT.md#essentials", "CONVENTIONS.md", "ACTIVE.md"}}}

// Context evaluates the loading map for a task, feature, role or activity and returns the reading list, in map
// order, stopping at memory.context_budget_lines.
func (e *Engine) Context(in ContextInput) (*ContextReport, error) {
	sub := ContextSubject{Task: in.Task, Feature: in.Feature, Role: in.Role, Activity: in.Activity}
	if in.Task != "" || in.Feature != "" {
		s, err := e.LoadItems()
		if err != nil {
			return nil, err
		}
		comps, tags := map[string]bool{}, map[string]bool{}
		addAll := func(m map[string]bool, xs []string) {
			for _, x := range xs {
				if x = strings.TrimSpace(x); x != "" {
					m[x] = true
				}
			}
		}
		if in.Task != "" {
			t := s.Tasks[s.Resolve(in.Task)]
			if t == nil {
				return nil, core.M("AR-E0702", "{id}", in.Task, "{what}", "task", "{do}", "agentready list --kind task")
			}
			sub.Task, sub.Feature = t.ID, t.Feature
			addAll(comps, t.Components)
			addAll(tags, t.Tags)
			if f := s.Features[t.Feature]; f != nil {
				addAll(tags, f.Tags)
			}
		} else {
			f := s.Features[s.Resolve(in.Feature)]
			if f == nil {
				return nil, core.M("AR-E0702", "{id}", in.Feature, "{what}", "feature", "{do}", "agentready list --kind feature")
			}
			sub.Feature = f.ID
			addAll(tags, f.Tags)
			for _, t := range s.Tasks {
				if t.Feature == f.ID {
					addAll(comps, t.Components)
					addAll(tags, t.Tags)
				}
			}
		}
		sub.Components, sub.Tags = sortedKeys(comps), sortedKeys(tags)
	}
	if sub.Components == nil {
		sub.Components = []string{}
	}
	if sub.Tags == nil {
		sub.Tags = []string{}
	}

	rules := defaultMap
	if ix, err := os.ReadFile(e.V.Path("memory", "INDEX.md")); err == nil {
		if x := memory.ParseIndex(ix); x.HasMap {
			rules = x.Map
		}
	}
	today := e.Now().UTC().Format("2006-01-02")
	r := &ContextReport{Subject: sub, Reads: []ContextRead{}, Related: []memory.Entry{}, Budget: e.Cfg.Memory.ContextBudgetLines}
	listed := map[string]bool{}
	for _, rd := range memory.Resolve(rules, memory.Subject{Role: sub.Role, Activity: sub.Activity, Components: sub.Components, Tags: sub.Tags}) {
		cr := ContextRead{File: rd.File, Section: rd.Section, Why: rd.Why}
		listed[rd.File] = true
		// The map and the component names that fill it are text an agent may write: a place outside memory/ (an
		// absolute path, "..", a link that leads out) is never read, so the reading list cannot print a file the guard
		// keeps from the agent.
		p := filepath.Join(e.memoryDir(), filepath.FromSlash(rd.File))
		var data []byte
		err := errOutsideMemory
		if !filepath.IsAbs(filepath.FromSlash(rd.File)) && filepath.VolumeName(rd.File) == "" && platform.Within(e.memoryDir(), p) {
			data, err = os.ReadFile(p)
		}
		if err == nil {
			data = e.dropExpired(rd.File, data, today, r)
			text, ok := memory.Section(data, rd.Section)
			if ok {
				cr.Text = text
				cr.Lines = strings.Count(text, "\n")
			} else {
				cr.Missing = true
			}
		} else {
			cr.Missing = true
		}
		if cr.Missing {
			r.Reads = append(r.Reads, cr)
			continue
		}
		if r.Lines+cr.Lines > r.Budget {
			r.OverBudget = append(r.OverBudget, rd.File+sectionSuffix(rd.Section))
			continue
		}
		r.Lines += cr.Lines
		r.Reads = append(r.Reads, cr)
	}
	if len(sub.Components)+len(sub.Tags) > 0 {
		v, err := e.LoadMemory()
		if err != nil {
			return nil, err
		}
		for _, en := range memory.Related(v.Entries, memory.Subject{Components: sub.Components, Tags: sub.Tags}, listed, today) {
			n := strings.Count(memory.Format(en), "\n")
			if r.Lines+n > r.Budget {
				r.OverBudget = append(r.OverBudget, en.ID)
				continue
			}
			r.Lines += n
			r.Related = append(r.Related, en)
		}
	}
	sort.Strings(r.Expired)
	return r, nil
}

var errOutsideMemory = errors.New("the place is outside memory/")

func sectionSuffix(s string) string {
	if s == "" {
		return ""
	}
	return "#" + s
}

// dropExpired removes the entries of a memory file whose expiry date has passed, noting each in the report.
func (e *Engine) dropExpired(file string, data []byte, today string, r *ContextReport) []byte {
	es, _ := memory.Parse(file, data)
	for _, en := range es {
		if memory.Live(en, today) {
			continue
		}
		if out, _, ok := memory.Remove(data, file, en.ID); ok {
			data = out
			if !contains(r.Expired, en.ID) {
				r.Expired = append(r.Expired, en.ID)
			}
		}
	}
	return data
}

// OrientReport is the read-only orientation for a newcomer: where everything is and what to do next.
type OrientReport struct {
	Project  string             `json:"project"`
	Profile  string             `json:"profile"`
	Mode     string             `json:"mode"`
	Plans    []OrientPlan       `json:"plans"`
	Active   []OrientTask       `json:"active"`
	Next     []string           `json:"next"`
	Awaiting []string           `json:"awaiting"`
	Memory   []OrientMemoryFile `json:"memory"`
	Inbox    int                `json:"inbox"`
}

// OrientPlan is one plan and its state.
type OrientPlan struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// OrientTask is one task in progress.
type OrientTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Cursor string `json:"cursor,omitempty"`
}

// OrientMemoryFile is one row of the memory index.
type OrientMemoryFile struct {
	File  string `json:"file"`
	Holds string `json:"holds"`
}

// Orient gathers the orientation. It changes nothing: no session, lease or event is recorded.
func (e *Engine) Orient() (*OrientReport, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	r := &OrientReport{Project: e.Cfg.Project.Name, Profile: e.Cfg.Profile, Mode: e.State.Mode, Plans: []OrientPlan{},
		Active: []OrientTask{}, Next: []string{}, Awaiting: []string{}, Memory: []OrientMemoryFile{}, Inbox: len(e.UntriagedNotes())}
	for _, id := range sortedKeys(s.Plans) {
		st := "draft"
		if ps := e.State.Plans[id]; ps != nil && ps.Status != "" {
			st = ps.Status
		}
		r.Plans = append(r.Plans, OrientPlan{ID: id, Title: s.Plans[id].Title, Status: st})
	}
	for _, id := range sortedKeys(e.State.Tasks) {
		if t := e.State.Tasks[id]; t.Work == "active" {
			title := ""
			if it := s.Tasks[id]; it != nil {
				title = it.Title
			}
			r.Active = append(r.Active, OrientTask{ID: id, Title: title, Cursor: t.Cursor})
		}
	}
	if n, err := e.Next(0); err == nil {
		for _, u := range n.Ready {
			r.Next = append(r.Next, u.Task+" "+u.Title)
		}
		r.Awaiting = append(r.Awaiting, n.Awaiting...)
	}
	if ix, err := os.ReadFile(e.V.Path("memory", "INDEX.md")); err == nil {
		for _, l := range strings.Split(strings.ReplaceAll(string(ix), "\r\n", "\n"), "\n") {
			cells := strings.Split(strings.Trim(strings.TrimSpace(l), "|"), "|")
			if !strings.HasPrefix(l, "|") || len(cells) < 2 {
				continue
			}
			f, h := strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1])
			if f == "File" || strings.HasPrefix(f, "---") || f == "" {
				continue
			}
			r.Memory = append(r.Memory, OrientMemoryFile{File: strings.Trim(f, "`"), Holds: h})
		}
	}
	return r, nil
}

// MemorySearch ranks the live entries for a query: BM25 over title, body, tags and identifier, with
// every given tag required and any given confidence class accepted.
func (e *Engine) MemorySearch(query string, tags, confs []string, limit int) ([]memory.Hit, error) {
	for _, c := range confs {
		if !contains(memory.Confidences, c) {
			return nil, core.M("AR-E0703", "{value}", c, "{what}", "confidence class", "{allowed}", strings.Join(memory.Confidences, ", "))
		}
	}
	if len(memory.Tokens(query)) == 0 {
		return nil, core.M("AR-E0709", "{what}", "search words", "{need}", "at least one word that is not a stop word",
			"{why}", "the ranking needs terms to match", "{do}", "agentready memory search \"release checklist\"")
	}
	v, err := e.LoadMemory()
	if err != nil {
		return nil, err
	}
	hits := memory.Search(v.Entries, query, memory.SearchFilter{Tags: tags, Confs: confs, Today: e.Now().UTC().Format("2006-01-02"), Limit: limit})
	if hits == nil {
		hits = []memory.Hit{}
	}
	return hits, nil
}
