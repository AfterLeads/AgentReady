package items

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

// Options tune Check with facts from outside the items.
type Options struct {
	// Gates are the gate identifiers of the configuration; nil skips the gate check.
	Gates []string
	// Known maps identifiers the engine created (item.created) to their file; one that is gone is reported,
	// because identifiers are permanent.
	Known map[string]string
}

var paramRE = regexp.MustCompile(`\{\{\s*param:([^}\s]+)\s*\}\}`)

// ParamRefs returns the parameter keys that text references as {{param:key}}.
func ParamRefs(text string) []string {
	var out []string
	for _, m := range paramRE.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// ResolveParams replaces every {{param:key}} by the registered value. Unknown keys stay as they are and are
// returned.
func (s *Set) ResolveParams(text string) (string, []string) {
	var unknown []string
	out := paramRE.ReplaceAllStringFunc(text, func(m string) string {
		key := paramRE.FindStringSubmatch(m)[1]
		if p := s.Param(key); p != nil {
			return valueString(p.Value)
		}
		unknown = append(unknown, key)
		return m
	})
	return out, unknown
}

// Param returns the parameter with the key, or nil.
func (s *Set) Param(key string) *Parameter {
	for _, p := range s.Parameters {
		if p.Key == key {
			return p
		}
	}
	return nil
}

func valueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		b, _ := jsonCompact(x)
		return b
	}
}

// Components returns the component registry: every component of every architecture specification.
func (s *Set) Components() map[string]Component {
	out := map[string]Component{}
	for _, sp := range s.Specs {
		if sp.Type == "architecture" {
			for _, c := range sp.Registry {
				out[c.ID] = c
			}
		}
	}
	return out
}

// Check runs the schema, reference and hierarchy rules over the set and returns the loader's diagnostics plus its
// own, sorted by file and line.
func Check(s *Set, o Options) []Diag {
	c := &checker{s: s, o: o, out: append([]Diag(nil), s.Diags...)}
	for _, id := range sortedKeys(s.Requirements) {
		c.requirement(s.Requirements[id])
	}
	for _, id := range sortedKeys(s.Specs) {
		c.spec(s.Specs[id])
	}
	for _, id := range sortedKeys(s.ADRs) {
		c.adr(s.ADRs[id])
	}
	c.registers()
	for _, id := range sortedKeys(s.Plans) {
		c.plan(s.Plans[id])
	}
	branches := map[string]string{}
	for _, id := range sortedKeys(s.Features) {
		f := s.Features[id]
		c.feature(f)
		if f.Branch != "" {
			if prev, ok := branches[f.Branch]; ok {
				c.add("FEA-BRANCH", f.File, f.Line("branch"), f.ID, "branch "+f.Branch+" is also the branch of "+prev+"; a feature is exactly one branch")
			}
			branches[f.Branch] = f.ID
		}
	}
	for _, id := range sortedKeys(s.Tasks) {
		c.task(s.Tasks[id])
	}
	for id, file := range o.Known {
		if !s.Exists(id) {
			c.add("ITM-PERM", file, 0, id, id+" was created by AgentReady and its file is gone; identifiers are permanent: restore the file and set status: deprecated with a deprecated_reason")
		}
	}
	sort.SliceStable(c.out, func(i, j int) bool {
		if c.out[i].File != c.out[j].File {
			return c.out[i].File < c.out[j].File
		}
		return c.out[i].Line < c.out[j].Line
	})
	return c.out
}

// Errors counts the diagnostics of severity error.
func Errors(d []Diag) int {
	n := 0
	for _, x := range d {
		if x.Severity == Error {
			n++
		}
	}
	return n
}

type checker struct {
	s   *Set
	o   Options
	out []Diag
}

func (c *checker) add(rule, file string, line int, item, msg string) {
	c.out = append(c.out, Diag{Rule: rule, Severity: Error, File: file, Line: line, Item: item, Message: msg})
}

func (c *checker) warn(rule, file string, line int, item, msg string) {
	c.out = append(c.out, Diag{Rule: rule, Severity: Warn, File: file, Line: line, Item: item, Message: msg})
}

func (c *checker) required(m Meta, id, key, value string) bool {
	if strings.TrimSpace(value) == "" {
		c.add("ITM-REQUIRED", m.File, m.Line(key), id, "the required key "+key+" is missing or empty")
		return false
	}
	return true
}

func (c *checker) enum(m Meta, id, key, value string, allowed []string) {
	if value != "" && !in(allowed, value) {
		c.add("ITM-ENUM", m.File, m.Line(key), id, key+" is "+quote(value)+"; allowed: "+strings.Join(allowed, ", "))
	}
}

func (c *checker) refs(m Meta, id, key string, ids []string, kinds ...core.Kind) {
	for _, r := range ids {
		ref := c.s.Resolve(strings.SplitN(r, "#", 2)[0])
		k := core.KindOf(ref)
		ok := false
		for _, want := range kinds {
			ok = ok || k == want
		}
		switch {
		case !ok:
			names := make([]string, len(kinds))
			for i, kk := range kinds {
				names[i] = "AR-" + string(kk)
			}
			c.add("ITM-REF", m.File, m.Line(key), id, key+" lists "+quote(r)+", which is not an "+strings.Join(names, " or ")+" identifier")
		case !c.s.Exists(ref):
			c.add("ITM-REF", m.File, m.Line(key), id, key+" refers to "+r+", which does not exist")
		}
	}
}

func (c *checker) params(m Meta, id, key, text string) {
	for _, k := range ParamRefs(text) {
		if c.s.Param(k) == nil {
			c.add("PRM-UNKNOWN", m.File, m.Line(key), id, "{{param:"+k+"}} names no parameter of "+RegistersDir+"/"+ParametersFile)
		}
	}
}

func (c *checker) requirement(r *Requirement) {
	m := r.Meta
	nfr := core.KindOf(r.ID) == core.KindNFR
	c.required(m, r.ID, "title", r.Title)
	c.required(m, r.ID, "statement", r.Statement)
	c.params(m, r.ID, "statement", r.Statement)
	if nfr {
		if r.Kind != "nonfunctional" {
			c.add("ITM-ENUM", m.File, m.Line("kind"), r.ID, "a non-functional requirement has kind: nonfunctional")
		}
		c.required(m, r.ID, "category", r.Category)
		c.enum(m, r.ID, "category", r.Category, NFRCategories)
		for _, k := range []struct{ key, v string }{{"metric", r.Metric}, {"target", r.Target}, {"measurement", r.Measurement}} {
			if strings.TrimSpace(k.v) == "" {
				c.add("NFR-MEASURE", m.File, m.Line(k.key), r.ID, "a non-functional requirement must be measurable: "+k.key+" is missing")
			}
		}
		c.params(m, r.ID, "target", r.Target)
	} else {
		if c.required(m, r.ID, "kind", r.Kind) {
			c.enum(m, r.ID, "kind", r.Kind, ReqKinds)
		}
		if r.Category != "" || r.Metric != "" || r.Target != "" || r.Measurement != "" {
			c.add("ITM-SCHEMA", m.File, m.Line("metric"), r.ID, "category, metric, target and measurement belong to non-functional requirements (AR-NFR)")
		}
	}
	if c.required(m, r.ID, "priority", r.Priority) {
		c.enum(m, r.ID, "priority", r.Priority, Priorities)
	}
	if in(DerivedStatuses, r.Status) {
		c.add("REQ-DERIVED", m.File, m.Line("status"), r.ID, "status "+r.Status+" is derived by AgentReady from merged features and evidence and is never written by hand")
	} else if c.required(m, r.ID, "status", r.Status) {
		c.enum(m, r.ID, "status", r.Status, ItemStatuses)
	}
	if r.Status == "deprecated" && strings.TrimSpace(r.DeprecatedReason) == "" {
		c.add("REQ-DEPRECATED", m.File, m.Line("status"), r.ID, "a deprecated requirement needs deprecated_reason")
	}
	if c.required(m, r.ID, "source", r.Source.Type) {
		c.enum(m, r.ID, "source", r.Source.Type, SourceTypes)
	}
	c.enum(m, r.ID, "baseline", r.Baseline, Baselines)
	if (r.Priority == "must" || r.Priority == "should") && len(r.Acceptance) == 0 && r.Status != "deprecated" {
		c.add("REQ-AC", m.File, m.Line("priority"), r.ID, "a "+r.Priority+" requirement needs at least one acceptance criterion")
	}
	seen := map[string]bool{}
	for _, a := range r.Acceptance {
		if a.ID == "" {
			c.add("REQ-AC", m.File, m.Line("acceptance"), r.ID, "an acceptance criterion has no id")
			continue
		}
		if seen[a.ID] {
			continue // reported by the loader as a duplicate definition
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Text) == "" {
			c.add("REQ-AC", m.File, m.Line("acceptance"), a.ID, a.ID+" has no text")
		}
		if a.Verify.Method == "" || a.Verify.Level == "" {
			c.add("REQ-VERIFY", m.File, m.Line("acceptance"), a.ID, a.ID+" needs a verification method and a test level (verify: {method: test, level: unit})")
		}
		c.enum(m, a.ID, "verify.method", a.Verify.Method, VerifyMethods)
		c.enum(m, a.ID, "verify.level", a.Verify.Level, TestLevels)
		c.params(m, a.ID, "acceptance", a.Text)
	}
	c.refs(m, r.ID, "depends_on", r.DependsOn, core.KindREQ, core.KindNFR)
	c.refs(m, r.ID, "links", r.Links.Specs, core.KindSPEC)
	c.refs(m, r.ID, "links", r.Links.Decisions, core.KindADR)
	for _, d := range r.Links.Decisions {
		if a, ok := c.s.ADRs[c.s.Resolve(d)]; ok && (a.Status == "superseded" || a.Status == "rejected") {
			c.warn("CNS-07", m.File, m.Line("links"), r.ID, "cites "+a.ID+", which is "+a.Status)
		}
	}
	for _, d := range r.DependsOn {
		if dep, ok := c.s.Requirements[c.s.Resolve(d)]; ok && dep.Status == "deprecated" && r.Status != "deprecated" {
			c.warn("CNS-08", m.File, m.Line("depends_on"), r.ID, "depends on "+dep.ID+", which is deprecated")
		}
	}
}

// SectionByTitle finds a section by its title, ignoring case.
func SectionByTitle(secs []Section, title string) (Section, bool) {
	for _, s := range secs {
		if strings.EqualFold(s.Title, title) {
			return s, true
		}
	}
	return Section{}, false
}

func (c *checker) spec(sp *Spec) {
	m := sp.Meta
	c.required(m, sp.ID, "title", sp.Title)
	if c.required(m, sp.ID, "type", sp.Type) {
		c.enum(m, sp.ID, "type", sp.Type, SpecTypes)
	}
	if !in(DerivedStatuses, sp.Status) && c.required(m, sp.ID, "status", sp.Status) {
		c.enum(m, sp.ID, "status", sp.Status, ItemStatuses)
	}
	c.refs(m, sp.ID, "satisfies", sp.Satisfies, core.KindREQ, core.KindNFR)
	for _, want := range SpecSections[sp.Type] {
		sec, ok := SectionByTitle(sp.Sections, want)
		switch {
		case !ok:
			c.add("SPC-SECTION", m.File, 0, sp.ID, "a "+sp.Type+" specification needs the section '## "+want+"'")
		case Placeholder(sec.Text):
			c.add("SPC-SECTION", m.File, 0, sp.ID, "the section '"+want+"' is empty or only a placeholder")
		}
	}
	if sp.Type == "architecture" {
		if len(sp.Uses) > 0 {
			c.add("SPC-COMP", m.File, m.Line("components"), sp.ID, "the architecture specification lists components as entries with id and responsibility")
		}
		ids := map[string]bool{}
		for _, comp := range sp.Registry {
			if comp.ID == "" || strings.TrimSpace(comp.Responsibility) == "" {
				c.add("SPC-COMP", m.File, m.Line("components"), sp.ID, "every component needs an id and a responsibility")
				continue
			}
			if ids[comp.ID] {
				c.add("SPC-COMP", m.File, m.Line("components"), sp.ID, "component "+comp.ID+" is listed twice")
			}
			ids[comp.ID] = true
		}
		reg := c.s.Components()
		for _, comp := range sp.Registry {
			for _, d := range comp.DependsOn {
				if _, ok := reg[d]; !ok {
					c.add("SPC-COMP", m.File, m.Line("components"), sp.ID, "component "+comp.ID+" depends on unknown component "+d)
				}
			}
		}
	} else {
		c.components(m, sp.ID, "components", sp.Uses)
		if len(sp.Registry) > 0 {
			c.add("SPC-COMP", m.File, m.Line("components"), sp.ID, "only the architecture specification defines components; refer to them by identifier")
		}
	}
}

func (c *checker) components(m Meta, id, key string, ids []string) {
	if len(ids) == 0 {
		return
	}
	reg := c.s.Components()
	for _, x := range ids {
		if _, ok := reg[x]; !ok {
			if len(reg) == 0 {
				c.add("CMP-UNKNOWN", m.File, m.Line(key), id, "component "+x+" is unknown: no architecture specification defines a component registry")
			} else {
				c.add("CMP-UNKNOWN", m.File, m.Line(key), id, "component "+x+" is not in the architecture specification's registry")
			}
		}
	}
}

func (c *checker) adr(a *ADR) {
	m := a.Meta
	c.required(m, a.ID, "title", a.Title)
	if c.required(m, a.ID, "status", a.Status) {
		c.enum(m, a.ID, "status", a.Status, ADRStatuses)
	}
	for _, want := range ADRSections {
		sec, ok := SectionByTitle(a.Sections, want)
		switch {
		case !ok:
			c.add("ADR-SECTION", m.File, 0, a.ID, "a decision record needs the section '## "+want+"'")
		case Placeholder(sec.Text):
			c.add("ADR-SECTION", m.File, 0, a.ID, "the section '"+want+"' is empty or only a placeholder")
		case want == "Alternatives" && !hasListItem(sec.Text):
			c.add("ADR-ALT", m.File, 0, a.ID, "Alternatives needs at least one rejected alternative as a list item with the reason it was rejected")
		}
	}
	c.refs(m, a.ID, "supersedes", a.Supersedes, core.KindADR)
	c.refs(m, a.ID, "superseded_by", a.SupersededBy, core.KindADR)
	c.refs(m, a.ID, "relates", a.Relates, core.KindADR, core.KindREQ, core.KindNFR, core.KindSPEC)
	for _, o := range a.Supersedes {
		if other, ok := c.s.ADRs[c.s.Resolve(o)]; ok && !in(other.SupersededBy, a.ID) {
			c.add("ADR-LINK", m.File, m.Line("supersedes"), a.ID, a.ID+" supersedes "+other.ID+", but "+other.ID+" does not name "+a.ID+" in superseded_by")
		}
	}
	for _, o := range a.SupersededBy {
		if other, ok := c.s.ADRs[c.s.Resolve(o)]; ok && !in(other.Supersedes, a.ID) {
			c.add("ADR-LINK", m.File, m.Line("superseded_by"), a.ID, a.ID+" is superseded by "+other.ID+", but "+other.ID+" does not name "+a.ID+" in supersedes")
		}
	}
	if len(a.SupersededBy) > 0 && a.Status != "superseded" {
		c.add("ADR-LINK", m.File, m.Line("status"), a.ID, "a decision with superseded_by has status: superseded")
	}
}

func hasListItem(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if (strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || (len(t) > 2 && t[0] >= '0' && t[0] <= '9' && strings.Contains(t[:3], "."))) && !Placeholder(t) {
			return true
		}
	}
	return false
}

func (c *checker) registers() {
	reg := func(name string) Meta { return Meta{File: RegistersDir + "/" + name} }
	for _, q := range c.s.Questions {
		m := reg(QuestionsFile)
		at := func(rule, msg string) { c.add(rule, m.File, q.Line, q.ID, msg) }
		if strings.TrimSpace(q.Question) == "" {
			at("REG-REQUIRED", q.ID+" has no question")
		}
		if !in(QStatuses, q.Status) {
			at("ITM-ENUM", q.ID+" has status "+quote(q.Status)+"; allowed: "+strings.Join(QStatuses, ", "))
		}
		if q.Status == "answered" && (q.Answer == "" || q.AnsweredBy == "" || q.AnsweredAt == "") {
			at("REG-ANSWER", q.ID+" is answered but lacks answer, answered_by or answered_at")
		}
		for _, b := range q.Blocks {
			if !c.s.Exists(b) {
				at("ITM-REF", q.ID+" blocks "+b+", which does not exist")
			}
		}
	}
	for _, a := range c.s.Assumptions {
		m := reg(AssumptionsFile)
		at := func(rule, msg string) { c.add(rule, m.File, a.Line, a.ID, msg) }
		if strings.TrimSpace(a.Text) == "" {
			at("REG-REQUIRED", a.ID+" has no text")
		}
		if strings.TrimSpace(a.Basis) == "" {
			at("ASM-BASIS", a.ID+" needs a basis: why it is believed")
		}
		if strings.TrimSpace(a.RiskIfFalse) == "" {
			at("ASM-RISK", a.ID+" needs risk_if_false: what happens if it is wrong")
		}
		if !in(ASMStatuses, a.Status) {
			at("ITM-ENUM", a.ID+" has status "+quote(a.Status)+"; allowed: "+strings.Join(ASMStatuses, ", "))
		}
		if a.Status != "open" && a.Status != "" && (a.ValidatedBy == "" || a.ValidatedAt == "") {
			at("REG-ANSWER", a.ID+" is "+a.Status+" but lacks validated_by or validated_at")
		}
	}
	for _, r := range c.s.Risks {
		m := reg(RisksFile)
		at := func(rule, msg string) { c.add(rule, m.File, r.Line, r.ID, msg) }
		if strings.TrimSpace(r.Description) == "" {
			at("REG-REQUIRED", r.ID+" has no description")
		}
		if !in(RiskCategories, r.Category) {
			at("ITM-ENUM", r.ID+" has category "+quote(r.Category)+"; allowed: "+strings.Join(RiskCategories, ", "))
		}
		if !in(Risks3, r.Likelihood) {
			at("RSK-FIELDS", r.ID+" needs a likelihood: low, medium or high")
		}
		if !in(Risks3, r.Impact) {
			at("RSK-FIELDS", r.ID+" needs an impact: low, medium or high")
		}
		if strings.TrimSpace(r.Mitigation) == "" {
			at("RSK-FIELDS", r.ID+" needs a mitigation")
		}
		if !in(RiskStatuses, r.Status) {
			at("ITM-ENUM", r.ID+" has status "+quote(r.Status)+"; allowed: "+strings.Join(RiskStatuses, ", "))
		}
	}
	for _, p := range c.s.Parameters {
		file := RegistersDir + "/" + ParametersFile
		if p.Key == "" {
			c.add("REG-REQUIRED", file, p.Line, "", "a parameter has no key")
		}
		if p.Value == nil {
			c.add("REG-REQUIRED", file, p.Line, "", "parameter "+p.Key+" has no value")
		}
	}
	defs := map[string]*Term{}
	for _, t := range c.s.Glossary {
		file := RegistersDir + "/" + GlossaryFile
		if t.Term == "" || strings.TrimSpace(t.Definition) == "" {
			c.add("REG-REQUIRED", file, t.Line, "", "a glossary entry needs a term and a definition")
			continue
		}
		for _, name := range append([]string{t.Term}, t.Aliases...) {
			key := strings.ToLower(name)
			if prev, ok := defs[key]; ok && prev != t && !strings.EqualFold(strings.TrimSpace(prev.Definition), strings.TrimSpace(t.Definition)) {
				c.add("CNS-11", file, t.Line, "", "the term "+quote(name)+" has two different definitions (also on line "+itoa(prev.Line)+")")
			}
			defs[key] = t
		}
	}
	for _, cap := range c.s.Inventory {
		file := RegistersDir + "/" + InventoryFile
		if strings.TrimSpace(cap.Capability) == "" {
			c.add("REG-REQUIRED", file, cap.Line, cap.ID, "an inventory entry needs a capability")
		}
		if !in(Classes, cap.Classification) {
			c.add("ITM-ENUM", file, cap.Line, cap.ID, "classification is "+quote(cap.Classification)+"; allowed: "+strings.Join(Classes, ", "))
		}
		if (cap.Classification == "existing" || cap.Classification == "partial") && len(cap.Evidence) == 0 {
			c.add("INV-EVIDENCE", file, cap.Line, cap.ID, "an "+cap.Classification+" capability needs evidence paths")
		}
	}
}

func (c *checker) plan(p *Plan) {
	m := p.Meta
	c.required(m, p.ID, "title", p.Title)
	c.required(m, p.ID, "goal", p.Goal)
	if c.required(m, p.ID, "mode", p.Mode) {
		c.enum(m, p.ID, "mode", p.Mode, PlanModes)
	}
	if p.Workflow != "" {
		c.enum(m, p.ID, "workflow", p.Workflow, PlanWorkflows())
		switch r := strings.TrimSpace(p.WorkflowReason); {
		case r == "":
			c.add("ITM-REQUIRED", m.File, m.Line("workflow"), p.ID, "workflow_reason is required with workflow: say in one line why this workflow fits the request")
		case !workflowReasonOK(r):
			c.add("PLN-WORKFLOW", m.File, m.Line("workflow_reason"), p.ID, "workflow_reason is printed on the approval card: keep it to one line of at most "+strconv.Itoa(MaxWorkflowReason)+" characters")
		}
	} else if strings.TrimSpace(p.WorkflowReason) != "" {
		c.add("PLN-WORKFLOW", m.File, m.Line("workflow_reason"), p.ID, "workflow_reason without workflow: name the workflow ("+strings.Join(PlanWorkflows(), ", ")+")")
	}
	if p.Priority < 1 {
		c.add("ITM-REQUIRED", m.File, m.Line("priority"), p.ID, "priority is a whole number from 1 (first)")
	}
	c.refs(m, p.ID, "depends_on", p.DependsOn, core.KindPLAN)
	if len(p.Roadmap) == 0 {
		c.add("PLN-ROADMAP", m.File, m.Line("roadmap"), p.ID, "the roadmap has no phase")
	}
	listed := map[string]string{}
	for _, ph := range p.Roadmap {
		if !core.IsKind(ph.Phase, core.KindPHASE) {
			c.add("PLN-ROADMAP", m.File, m.Line("roadmap"), p.ID, "every roadmap entry needs phase: AR-PHASE-<number>, not "+quote(ph.Phase))
		}
		if strings.TrimSpace(ph.Title) == "" {
			c.add("PLN-ROADMAP", m.File, m.Line("roadmap"), ph.Phase, ph.Phase+" has no title")
		}
		if len(ph.ExitCriteria) == 0 {
			c.add("PLN-EXIT", m.File, m.Line("roadmap"), ph.Phase, ph.Phase+" needs exit criteria")
		}
		for _, ep := range ph.Epics {
			if !core.IsKind(ep.Epic, core.KindEPIC) {
				c.add("PLN-ROADMAP", m.File, m.Line("roadmap"), ph.Phase, "every epic needs epic: AR-EPIC-<number>, not "+quote(ep.Epic))
			}
			for _, fid := range ep.Features {
				f := c.s.Resolve(fid)
				if prev, ok := listed[f]; ok {
					c.add("PLN-HIERARCHY", m.File, m.Line("roadmap"), f, f+" is listed in "+prev+" and in "+ep.Epic+"; a feature belongs to exactly one epic")
					continue
				}
				listed[f] = ep.Epic
				ft, ok := c.s.Features[f]
				switch {
				case !ok:
					c.add("ITM-REF", m.File, m.Line("roadmap"), ep.Epic, ep.Epic+" lists "+fid+", which has no file in "+p.Dir+"/features/")
				case ft.Plan != p.ID:
					c.add("PLN-HIERARCHY", m.File, m.Line("roadmap"), ep.Epic, ep.Epic+" lists "+fid+", which belongs to "+ft.Plan)
				}
			}
		}
	}
}

func (c *checker) feature(f *Feature) {
	m := f.Meta
	c.required(m, f.ID, "title", f.Title)
	if c.required(m, f.ID, "kind", f.Kind) {
		c.enum(m, f.ID, "kind", f.Kind, FeatureKinds)
	}
	c.required(m, f.ID, "branch", f.Branch)
	if f.Epic == "" {
		c.add("PLN-HIERARCHY", m.File, m.Line("id"), f.ID, f.ID+" is not listed under any epic of "+f.Plan+"'s roadmap")
	}
	if len(f.Requirements) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("requirements"), f.ID, "the required key requirements is missing or empty: list the requirements this feature closes")
	}
	if len(f.Acceptance) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("acceptance"), f.ID, "the required key acceptance is missing or empty: list the criteria this feature verifies")
	}
	if c.required(m, f.ID, "risk", f.Risk) {
		c.enum(m, f.ID, "risk", f.Risk, Risks3)
	}
	if len(f.Scope) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("scope"), f.ID, "the required key scope is missing or empty: list the paths this feature may change")
	}
	switch {
	case f.HumanTest == nil:
		c.add("ITM-REQUIRED", m.File, m.Line("human_test"), f.ID, "the required key human_test is missing: give steps, or {none: \"reason\"}")
	case len(f.HumanTest.Steps) == 0 && strings.TrimSpace(f.HumanTest.None) == "":
		c.add("FEA-HUMAN", m.File, m.Line("human_test"), f.ID, "human_test needs steps, or none with the reason there is no human test")
	case len(f.HumanTest.Steps) > 0 && f.HumanTest.None != "":
		c.add("FEA-HUMAN", m.File, m.Line("human_test"), f.ID, "human_test has steps and a reason for none; keep one")
	default:
		for _, st := range f.HumanTest.Steps {
			if strings.TrimSpace(st.Do) == "" || strings.TrimSpace(st.Expect) == "" {
				c.add("FEA-HUMAN", m.File, m.Line("human_test"), f.ID, "every human test step needs do and expect")
			}
		}
	}
	for _, l := range f.Lenses {
		if !in(FeatureLenses, l) {
			c.add("ITM-ENUM", m.File, m.Line("lenses"), f.ID, "lens "+quote(l)+" is unknown; allowed: "+strings.Join(FeatureLenses, ", "))
		}
	}
	c.refs(m, f.ID, "depends_on", f.DependsOn, core.KindFEAT, core.KindPHASE)
	c.refs(m, f.ID, "requirements", f.Requirements, core.KindREQ, core.KindNFR)
	c.refs(m, f.ID, "acceptance", f.Acceptance, core.KindAC)
	for _, d := range f.DependsOn {
		if d == f.ID {
			c.add("GRF-CYCLE", m.File, m.Line("depends_on"), f.ID, f.ID+" depends on itself")
		}
	}
}

func (c *checker) task(t *Task) {
	m := t.Meta
	c.required(m, t.ID, "title", t.Title)
	if c.required(m, t.ID, "feature", t.Feature) {
		if f, ok := c.s.Features[c.s.Resolve(t.Feature)]; !ok {
			c.add("ITM-REF", m.File, m.Line("feature"), t.ID, "feature refers to "+t.Feature+", which does not exist")
		} else if f.Plan != t.Plan {
			c.add("PLN-HIERARCHY", m.File, m.Line("feature"), t.ID, t.ID+" is in "+t.Plan+" but its feature "+f.ID+" is in "+f.Plan)
		}
	}
	if len(t.Acceptance) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("acceptance"), t.ID, "the required key acceptance is missing or empty")
	}
	if len(t.Scope.Paths) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("scope"), t.ID, "the required key scope.paths is missing or empty")
	}
	if len(t.Steps) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("steps"), t.ID, "the required key steps is missing or empty")
	}
	if len(t.Gates) == 0 {
		c.add("ITM-REQUIRED", m.File, m.Line("gates"), t.ID, "the required key gates is missing or empty")
	}
	if t.Scope.MaxFiles < 0 || t.Scope.MaxLines < 0 || t.Budget.Attempts < 0 || t.Budget.Minutes < 0 {
		c.add("ITM-SCHEMA", m.File, m.Line("scope"), t.ID, "limits and budgets are positive numbers")
	}
	ids := map[string]bool{}
	for _, st := range t.Steps {
		if st.ID == "" || strings.TrimSpace(st.Text) == "" {
			c.add("TSK-STEP", m.File, m.Line("steps"), t.ID, "every step needs an id and a text")
			continue
		}
		if ids[st.ID] {
			c.add("TSK-STEP", m.File, m.Line("steps"), t.ID, "step "+st.ID+" is listed twice")
		}
		ids[st.ID] = true
	}
	if c.o.Gates != nil {
		for _, g := range t.Gates {
			if !in(c.o.Gates, g) {
				c.add("TSK-GATE", m.File, m.Line("gates"), t.ID, "gate "+quote(g)+" is not defined in config.yaml")
			}
		}
	}
	switch d := t.Docs.(type) {
	case nil:
	case string:
		if d != "required" {
			c.add("ITM-ENUM", m.File, m.Line("docs"), t.ID, "docs is required, or {none: \"reason\"}")
		}
	default:
		if t.DocsWaiver() == "" {
			c.add("ITM-ENUM", m.File, m.Line("docs"), t.ID, "docs is required, or {none: \"reason\"}")
		}
	}
	c.refs(m, t.ID, "depends_on", t.DependsOn, core.KindTASK)
	c.refs(m, t.ID, "acceptance", t.Acceptance, core.KindAC)
	c.components(m, t.ID, "components", t.Components)
	for _, cite := range t.Cites {
		id, anchor, _ := strings.Cut(cite, "#")
		id = c.s.Resolve(id)
		if _, ok := core.ParseID(id); !ok || !c.s.Exists(id) {
			c.add("ITM-REF", m.File, m.Line("cites"), t.ID, "cites "+quote(cite)+", which does not exist")
			continue
		}
		if anchor != "" && !c.anchorExists(id, anchor) {
			c.add("ITM-REF", m.File, m.Line("cites"), t.ID, "cites "+quote(cite)+", but "+id+" has no section "+quote(anchor))
		}
	}
	if f, ok := c.s.Features[c.s.Resolve(t.Feature)]; ok {
		for _, a := range t.Acceptance {
			if !in(f.Acceptance, a) && !in(f.Acceptance, c.s.Resolve(a)) {
				c.add("CNS-06", m.File, m.Line("acceptance"), t.ID, a+" is not a criterion of its feature "+f.ID)
			}
		}
	}
}

// anchorExists reports whether item id has a section whose title or slug equals anchor.
func (c *checker) anchorExists(id, anchor string) bool {
	var secs []Section
	switch {
	case c.s.Specs[id] != nil:
		secs = c.s.Specs[id].Sections
	case c.s.ADRs[id] != nil:
		secs = c.s.ADRs[id].Sections
	case c.s.Criteria[id] != nil:
		return false
	default:
		return true // items without sections: the identifier is enough
	}
	for _, s := range secs {
		if strings.EqualFold(s.Title, anchor) || Slug(s.Title) == strings.ToLower(anchor) {
			return true
		}
	}
	return false
}

// Slug turns a title into the lower-case, dash-separated form used in file names and anchors.
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if len(out) > 48 {
		out = strings.TrimSuffix(out[:48], "-")
	}
	return out
}

func quote(s string) string { return "\"" + s + "\"" }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
