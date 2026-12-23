package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
)

// Adoption files: the ledger of sources and deliberate drops, and the rendered report (vault-relative).
const (
	AdoptionLedger = "analysis/adoption.json"
	AdoptionReport = "analysis/adoption.md"
)

// adoptionLedger records what adoption read and what was dropped on purpose.
type adoptionLedger struct {
	Sources []string          `json:"sources"`           // project-relative source files
	Pattern string            `json:"pattern,omitempty"` // the identifier pattern, when not the default
	Dropped map[string]string `json:"dropped"`           // source identifier → reason
}

// AdoptedItem maps a source identifier to the item that carries it as an alias.
type AdoptedItem struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Kind   string `json:"kind"` // requirement | criterion
	File   string `json:"file,omitempty"`
}

// Lost is a source identifier that no item carries and that was not dropped.
type Lost struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Line int    `json:"line"`
	Why  string `json:"why"`
}

// AdoptCounts compares the source with the vault.
type AdoptCounts struct {
	SourceRequirements int `json:"source_requirements"`
	SourceCriteria     int `json:"source_criteria"`
	Requirements       int `json:"requirements"` // items that carry a source requirement identifier
	Criteria           int `json:"criteria"`
	SourceIDs          int `json:"source_ids"`
	Mapped             int `json:"mapped"`
	Dropped            int `json:"dropped"`
}

// AdoptReport is the result of adopt import and adopt check.
type AdoptReport struct {
	Sources  []string          `json:"sources"`
	Created  []AdoptedItem     `json:"created"`
	Mapped   []AdoptedItem     `json:"mapped"`
	Unmapped []Lost            `json:"unmapped"`
	Dropped  map[string]string `json:"dropped"`
	Counts   AdoptCounts       `json:"counts"`
	Report   string            `json:"report,omitempty"`
	DryRun   bool              `json:"dry_run,omitempty"`
	// Formats names how each source was read: tables, spec-kit or openspec.
	Formats map[string]string `json:"formats,omitempty"`
	// Clarifications are questions the sources left open; under profile lazy each one is asked with 'interview ask'.
	Clarifications []string `json:"clarifications,omitempty"`
	// Removed are requirements an OpenSpec change removes, left out.
	Removed []string `json:"removed,omitempty"`
}

func (e *Engine) adoptPattern(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return items.SourceIDPattern, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, core.M("AR-E0703", "{value}", strconv.Quote(pattern), "{what}", "identifier pattern", "{allowed}", "a regular expression (RE2)")
	}
	return re, nil
}

func ownID(id string) bool { return strings.HasPrefix(id, "AR-") }

func (e *Engine) readSources(files []string, re *regexp.Regexp) ([]items.SourceDoc, []string, error) {
	var docs []items.SourceDoc
	var rels []string
	for _, f := range files {
		abs := f
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(e.Work.Dir, filepath.FromSlash(f))
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, nil, notFound(f, "source document", "name a Markdown file of the project, relative to its root")
		}
		rel := filepath.ToSlash(f)
		if r, err := filepath.Rel(e.Work.Dir, abs); err == nil && !strings.HasPrefix(r, "..") {
			rel = filepath.ToSlash(r)
		}
		rels = append(rels, rel)
		switch items.DetectFormat(b) { // Spec Kit and OpenSpec write lists, not tables
		case items.FormatSpecKit:
			docs = append(docs, items.ParseSpecKit(rel, b))
		case items.FormatOpen:
			docs = append(docs, items.ParseOpenSpec(rel, b))
		default:
			docs = append(docs, items.ParseSource(rel, b, re, ownID))
		}
	}
	return docs, rels, nil
}

func (e *Engine) readLedger() (*adoptionLedger, error) {
	l := &adoptionLedger{Sources: []string{}, Dropped: map[string]string{}}
	if _, err := e.V.ReadJSON(AdoptionLedger, l); err != nil {
		return nil, err
	}
	if l.Dropped == nil {
		l.Dropped = map[string]string{}
	}
	return l, nil
}

// AdoptImport imports the requirement and criteria tables of existing plan documents as draft requirements whose
// aliases are the source identifiers. A source identifier already carried by an item is not imported
// again, so the command can be repeated. The loss check runs at the end and the report is written.
func (e *Engine) AdoptImport(files []string, pattern string, dry bool) (*AdoptReport, error) {
	if len(files) == 0 {
		return nil, core.M("AR-E0709", "{what}", "adopt import", "{need}", "at least one file", "{why}", "adoption reads the tables of existing documents", "{do}", "run 'agentready adopt import docs/requirements.md'")
	}
	re, err := e.adoptPattern(pattern)
	if err != nil {
		return nil, err
	}
	docs, rels, err := e.readSources(files, re)
	if err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	// Plan the new requirements, each with the criteria whose parent it is.
	type plannedReq struct {
		row  items.SourceRow
		file string
		acs  []items.SourceRow
	}
	var plan []*plannedReq
	bySource := map[string]*plannedReq{}
	for _, d := range docs {
		for _, r := range d.Rows {
			if r.Kind != "requirement" || s.Resolve(r.ID) != r.ID || bySource[r.ID] != nil {
				continue // already adopted, or twice in the sources
			}
			p := &plannedReq{row: r, file: d.File}
			plan = append(plan, p)
			bySource[r.ID] = p
		}
	}
	for _, d := range docs {
		for _, r := range d.Rows {
			if r.Kind == "criterion" && s.Resolve(r.ID) == r.ID {
				if p := bySource[r.Parent]; p != nil {
					p.acs = append(p.acs, r)
				}
			}
		}
	}
	rep := &AdoptReport{Created: []AdoptedItem{}, DryRun: dry}
	if !dry && len(plan) > 0 {
		err = e.Mutate("adopt import", func(t *Tx) error {
			ids := s.IDs()
			for id := range e.State.Items {
				ids = append(ids, id)
			}
			if err := e.V.Reserve(ids); err != nil {
				return err
			}
			for _, p := range plan {
				title := p.row.Title
				if title == "" {
					title = items.AdoptTitle(p.row.Text)
				}
				n := NewItem{Kind: "req", Title: title, Statement: p.row.Text, Priority: items.AdoptPriority(p.row.Priority), Source: "doc",
					Aliases: []string{p.row.ID}, SourceRef: p.file + ":" + strconv.Itoa(p.row.Line)}
				for _, ac := range p.acs {
					n.Criteria = append(n.Criteria, ac.Text)
					n.CriterionAliases = append(n.CriterionAliases, []string{ac.ID})
				}
				c, err := e.createRequirement(n)
				if err != nil {
					return err
				}
				rep.Created = append(rep.Created, AdoptedItem{Source: p.row.ID, ID: c.ID, Kind: "requirement", File: c.File})
				for i, ac := range c.Also {
					rep.Created = append(rep.Created, AdoptedItem{Source: p.acs[i].ID, ID: ac, Kind: "criterion", File: c.File})
				}
				for _, id := range append([]string{c.ID}, c.Also...) {
					if err := t.Emit(eventlog.Event{Type: "item.created", Subject: map[string]string{"item": id},
						Data: map[string]any{"kind": strings.ToLower(string(core.KindOf(id))), "file": c.File}}); err != nil {
						return err
					}
				}
			}
			l, err := e.readLedger()
			if err != nil {
				return err
			}
			for _, r := range rels {
				if !contains(l.Sources, r) {
					l.Sources = append(l.Sources, r)
				}
			}
			sort.Strings(l.Sources)
			if pattern != "" {
				l.Pattern = pattern
			}
			if err := e.V.WriteJSON(AdoptionLedger, l); err != nil {
				return err
			}
			t.Commit("adopt import " + strings.Join(rels, ", ") + ": " + strconv.Itoa(len(plan)) + " requirements")
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else if dry {
		for _, p := range plan {
			rep.Created = append(rep.Created, AdoptedItem{Source: p.row.ID, Kind: "requirement"})
			for _, ac := range p.acs {
				rep.Created = append(rep.Created, AdoptedItem{Source: ac.ID, Kind: "criterion"})
			}
		}
	}
	chk, err := e.adoptCheck(docs, rels, !dry)
	if chk == nil {
		return nil, err
	}
	chk.Created, chk.DryRun = rep.Created, dry
	return chk, err // err is the loss check's AR-E0851 when identifiers are unmapped
}

// AdoptCheck is the loss check: every source identifier of the documents (by default those adoption read) is
// carried by an item as an alias or dropped with a reason. It writes the adoption report.
func (e *Engine) AdoptCheck(files []string, pattern string) (*AdoptReport, error) {
	l, err := e.readLedger()
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		files = l.Sources
	}
	if pattern == "" {
		pattern = l.Pattern
	}
	if len(files) == 0 {
		return nil, core.M("AR-E0709", "{what}", "adopt check", "{need}", "a source document", "{why}", "nothing was adopted yet", "{do}", "run 'agentready adopt import <file…>' first, or name the files")
	}
	re, err := e.adoptPattern(pattern)
	if err != nil {
		return nil, err
	}
	docs, rels, err := e.readSources(files, re)
	if err != nil {
		return nil, err
	}
	return e.adoptCheck(docs, rels, true)
}

func (e *Engine) adoptCheck(docs []items.SourceDoc, rels []string, write bool) (*AdoptReport, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	l, err := e.readLedger()
	if err != nil {
		return nil, err
	}
	rep := &AdoptReport{Sources: rels, Created: []AdoptedItem{}, Mapped: []AdoptedItem{}, Unmapped: []Lost{}, Dropped: map[string]string{},
		Formats: map[string]string{}}
	for _, d := range docs {
		if d.Format != "" {
			rep.Formats[d.File] = d.Format
		}
		for _, c := range d.Clarifications {
			rep.Clarifications = append(rep.Clarifications, d.File+": "+c)
		}
		for _, r := range d.Removed {
			rep.Removed = append(rep.Removed, d.File+": "+r)
		}
	}
	parentOf := map[string]string{}
	rowOf := map[string]items.SourceRow{}
	for _, d := range docs {
		for _, r := range d.Rows {
			rowOf[r.ID] = r
			if r.Kind == "requirement" {
				rep.Counts.SourceRequirements++
			} else {
				rep.Counts.SourceCriteria++
				parentOf[r.ID] = r.Parent
			}
		}
	}
	seen := map[string]bool{}
	for _, d := range docs {
		for _, ref := range d.IDs {
			if seen[ref.ID] {
				continue
			}
			seen[ref.ID] = true
			rep.Counts.SourceIDs++
			if to := s.Resolve(ref.ID); to != ref.ID {
				kind := "requirement"
				if core.KindOf(to) == core.KindAC {
					kind = "criterion"
					rep.Counts.Criteria++
				} else if core.KindOf(to) == core.KindREQ || core.KindOf(to) == core.KindNFR {
					rep.Counts.Requirements++
				} else {
					kind = strings.ToLower(string(core.KindOf(to)))
				}
				rep.Mapped = append(rep.Mapped, AdoptedItem{Source: ref.ID, ID: to, Kind: kind, File: s.Defined[to]})
				rep.Counts.Mapped++
				continue
			}
			if why, ok := l.Dropped[ref.ID]; ok {
				rep.Dropped[ref.ID] = why
				rep.Counts.Dropped++
				continue
			}
			why := "mentioned in the text; no table row defines it"
			if r, ok := rowOf[ref.ID]; ok {
				switch {
				case r.Kind == "criterion" && s.Resolve(r.Parent) == r.Parent:
					why = "a criterion of " + r.Parent + ", which is not adopted"
				case r.Kind == "criterion":
					why = "a criterion of " + r.Parent + ", which was adopted before it; add it to " + s.Resolve(r.Parent) + " by hand with aliases: [" + ref.ID + "]"
				default:
					why = "a requirement row that is not imported yet"
				}
			}
			rep.Unmapped = append(rep.Unmapped, Lost{ID: ref.ID, File: d.File, Line: ref.Line, Why: why})
		}
	}
	if write {
		rep.Report = AdoptionReport
		if err := e.V.Write(AdoptionReport, []byte(renderAdoption(rep))); err != nil {
			return nil, err
		}
		if _, err := e.V.Commit("adopt check: " + strconv.Itoa(rep.Counts.Mapped) + " mapped, " + strconv.Itoa(len(rep.Unmapped)) + " unmapped"); err != nil {
			return nil, err
		}
	}
	if len(rep.Unmapped) > 0 {
		return rep, core.M("AR-E0851", "{n}", strconv.Itoa(len(rep.Unmapped)), "{report}", AdoptionReport)
	}
	return rep, nil
}

// AdoptDrop records that a source identifier is left out on purpose, with the reason.
func (e *Engine) AdoptDrop(id, reason string) (*AdoptReport, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0709", "{what}", "adopt drop", "{need}", "--reason", "{why}", "the loss check accepts a dropped identifier only with the reason", "{do}", "pass --reason \"<why it is not adopted>\"")
	}
	err := e.Mutate("adopt drop", func(t *Tx) error {
		l, err := e.readLedger()
		if err != nil {
			return err
		}
		l.Dropped[id] = reason
		if err := e.V.WriteJSON(AdoptionLedger, l); err != nil {
			return err
		}
		t.Commit("adopt drop " + id + ": " + reason)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.AdoptCheck(nil, "")
}

func renderAdoption(r *AdoptReport) string {
	var b strings.Builder
	b.WriteString("# Adoption report\n\nSources: " + strings.Join(r.Sources, ", ") + "\n\n")
	c := r.Counts
	b.WriteString("| | Source | Vault |\n|---|---|---|\n")
	b.WriteString("| Requirements | " + strconv.Itoa(c.SourceRequirements) + " | " + strconv.Itoa(c.Requirements) + " |\n")
	b.WriteString("| Criteria | " + strconv.Itoa(c.SourceCriteria) + " | " + strconv.Itoa(c.Criteria) + " |\n")
	b.WriteString("| Identifiers | " + strconv.Itoa(c.SourceIDs) + " | " + strconv.Itoa(c.Mapped) + " mapped, " + strconv.Itoa(c.Dropped) + " dropped |\n\n")
	b.WriteString("## Unmapped\n\n")
	if len(r.Unmapped) == 0 {
		b.WriteString("None: every source identifier is mapped or dropped with a reason.\n")
	}
	for _, x := range r.Unmapped {
		b.WriteString("- " + x.ID + " (" + x.File + ":" + strconv.Itoa(x.Line) + "): " + x.Why + "\n")
	}
	if len(r.Dropped) > 0 {
		b.WriteString("\n## Dropped\n\n")
		for _, id := range sortedKeys(r.Dropped) {
			b.WriteString("- " + id + ": " + r.Dropped[id] + "\n")
		}
	}
	b.WriteString("\n## Mapped\n\n| Source | Item | Kind |\n|---|---|---|\n")
	for _, m := range r.Mapped {
		b.WriteString("| " + m.Source + " | " + m.ID + " | " + m.Kind + " |\n")
	}
	return b.String()
}
