package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/plan"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/trace"
)

// LoadItems reads every authored item of the vault.
// The parsed items are cached under state/cache (ignored by the vault's git) and used while no item file changed.
// Within one command the set is read once: a later call returns the same set while the files' fingerprint is
// unchanged and no file is recent enough for a change to hide in the same clock tick. Callers treat the set as
// read-only.
func (e *Engine) LoadItems() (*items.Set, error) {
	fp, newest, fpErr := items.Fingerprint(e.V.Dir)
	settled := fpErr == nil && e.Now().Sub(newest) > items.RacyWindow
	if settled && e.itemsMemo != nil && e.itemsMemoFP == fp {
		return e.itemsMemo, nil
	}
	s, err := items.LoadCached(e.V.Dir, e.V.Path(filepath.FromSlash(itemsCache)), e.Now())
	if err == nil && settled {
		e.itemsMemo, e.itemsMemoFP = s, fp
	}
	return s, err
}

// itemsCache is the vault-relative cache of the parsed items.
const itemsCache = "state/cache/items.gob"

// CheckOptions are the facts lint needs from outside the items: the configured gates and the identifiers the engine
// created.
func (e *Engine) CheckOptions() items.Options {
	gates := make([]string, 0, len(e.Cfg.Gates))
	for _, g := range e.Cfg.Gates {
		gates = append(gates, g.ID)
	}
	return items.Options{Gates: gates, Known: e.State.Items}
}

// Lint reads the items and runs the item rules and the dependency-graph rules. Paths, when given, keep only the
// diagnostics of files under them (vault-relative, or relative to the project with the vault folder in front).
func (e *Engine) Lint(paths ...string) (*items.Set, []items.Diag, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, nil, err
	}
	d := items.Check(s, e.CheckOptions())
	d = append(d, plan.NewGraph(s).Validate()...)
	sortDiags(d)
	if len(paths) > 0 {
		var keep []items.Diag
		for _, x := range d {
			for _, p := range paths {
				p = strings.TrimPrefix(strings.TrimPrefix(strings.ReplaceAll(p, "\\", "/"), "./"), e.vaultPrefix())
				p = strings.TrimSuffix(p, "/")
				if x.File == p || strings.HasPrefix(x.File, p+"/") || p == "" || p == "." {
					keep = append(keep, x)
					break
				}
			}
		}
		d = keep
	}
	return s, d, nil
}

func (e *Engine) vaultPrefix() string {
	rel := strings.TrimPrefix(strings.ReplaceAll(strings.TrimPrefix(e.V.Dir, e.V.Root), "\\", "/"), "/")
	return rel + "/"
}

func sortDiags(d []items.Diag) {
	sort.SliceStable(d, func(i, j int) bool {
		if d[i].File != d[j].File {
			return d[i].File < d[j].File
		}
		return d[i].Line < d[j].Line
	})
}

// PlanCheck runs the item errors and the plan rules over every plan or the plans named.
func (e *Engine) PlanCheck(only ...string) (*items.Set, []items.Diag, error) {
	s, d, err := e.Lint()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range only {
		if s.Plans[s.Resolve(p)] == nil {
			return nil, nil, core.M("AR-E0702", "{id}", p, "{what}", "plan", "{do}", "run 'agentready plan list'")
		}
	}
	var out []items.Diag
	for _, x := range d {
		if x.Severity == items.Error {
			out = append(out, x)
		}
	}
	seen := map[string]bool{}
	for _, x := range out {
		seen[x.Rule+x.Item+x.Message] = true
	}
	for _, x := range plan.Check(s, e.State, only...) {
		if !seen[x.Rule+x.Item+x.Message] { // graph rules are part of lint and of plan check
			out = append(out, x)
		}
	}
	return s, out, nil
}

// Trace builds the traceability result and writes views/TRACEABILITY.md.
func (e *Engine) Trace() (trace.Result, error) {
	s, err := e.LoadItems()
	if err != nil {
		return trace.Result{}, err
	}
	res := trace.Build(s, e.State)
	res.Drift = trace.Drift(s, e.State, e.baselineDrift(s), e.citingSources())
	if err := e.V.Write("views/TRACEABILITY.md", []byte(trace.Matrix(res))); err != nil {
		return res, err
	}
	return res, nil
}

// Impact lists what changing the given items would affect.
func (e *Engine) Impact(ids []string) (trace.Impact, error) {
	s, err := e.LoadItems()
	if err != nil {
		return trace.Impact{}, err
	}
	im := trace.ImpactOf(s, e.State, ids)
	if len(im.Unknown) > 0 {
		return im, core.M("AR-E0712", "{ids}", strings.Join(im.Unknown, ", "))
	}
	return im, nil
}

// baselineDrift lists, per plan with an approved baseline, the plan files that differ from it.
func (e *Engine) baselineDrift(s *items.Set) map[string][]string {
	out := map[string][]string{}
	for id, p := range s.Plans {
		if e.openChange(id) != nil {
			continue // under change, not drift
		}
		if b := e.baselineOf(p); b != nil {
			out[id] = plan.Compare(b.Items, plan.ManifestItems(s, p)).Files()
		} else if broken := e.brokenBaseline(p); broken != "" {
			out[id] = []string{broken}
		}
	}
	return out
}

// maxCitingSource bounds the size of a file read for the identifiers it cites; larger files are generated or data.
const maxCitingSource = 1 << 20

// citingSources reads the tracked files outside the vault that may cite plan identifiers: text files up to 1 MiB.
func (e *Engine) citingSources() []trace.Source {
	files, err := e.Repo.LsFiles()
	if err != nil {
		return nil
	}
	var out []trace.Source
	for _, f := range files {
		if f == brand.VaultDir || strings.HasPrefix(f, brand.VaultDir+"/") {
			continue
		}
		path := filepath.Join(e.Repo.Dir, filepath.FromSlash(f))
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxCitingSource {
			continue
		}
		data, err := os.ReadFile(path) //nolint:gosec // a tracked file of the project, listed by git
		if err != nil || bytes.IndexByte(data, 0) >= 0 || !bytes.Contains(data, []byte(core.IDPrefix+"-")) {
			continue
		}
		out = append(out, trace.Source{Path: f, Data: data})
	}
	return out
}

// Next computes ready work for the session in use.
func (e *Engine) Next(parallel int) (plan.NextResult, error) {
	s, err := e.LoadItems()
	if err != nil {
		return plan.NextResult{}, err
	}
	return plan.NextWith(s, e.State, e.ReadyEnv(s), parallel), nil
}

// ---- scaffolding ----

// NewItem is what `new` is asked to create.
type NewItem struct {
	Kind        string // req, nfr, spec, adr, plan, phase, epic, feature, task
	Title       string
	Statement   string
	Priority    string
	Area        string
	Source      string
	Criteria    []string
	Level       string // test level of the criteria
	Category    string
	Metric      string
	Target      string
	Measurement string
	Type        string // specification type
	Goal        string
	Mode        string
	PlanOrder   int
	// Workflow and WorkflowReason: the shape the planning agent chose for a new plan, and why (new plan).
	Workflow       string
	WorkflowReason string
	Plan           string
	Phase          string
	Epic           string
	Feature        string
	FeatureKind    string
	Branch         string
	Exit           []string
	// Adoption: the source identifiers kept as aliases, one list per criterion, and the source file.
	Aliases          []string
	CriterionAliases [][]string
	SourceRef        string
}

// Created reports a scaffolded item.
type Created struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	File     string   `json:"file"`
	Also     []string `json:"also,omitempty"` // identifiers created with it (criteria, a first phase and epic)
	Template string   `json:"template,omitempty"`
}

// Kinds that `new` scaffolds.
var NewKinds = []string{"req", "nfr", "spec", "adr", "plan", "phase", "epic", "feature", "task"}

func (e *Engine) projectTypes() []string {
	var out []string
	for _, p := range e.Cfg.Project.Projects {
		out = append(out, p.Types...)
	}
	return out
}

func slugOr(title, kind string) string {
	if s := items.Slug(title); s != "" {
		return s
	}
	return kind
}

func badValue(value, what string, allowed []string) error {
	return core.M("AR-E0703", "{value}", strconv.Quote(value), "{what}", what, "{allowed}", strings.Join(allowed, ", "))
}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if a == v {
			return true
		}
	}
	return false
}

// Create allocates the identifier, writes the item, records item.created and commits the vault.
func (e *Engine) Create(n NewItem) (*Created, error) {
	if strings.TrimSpace(n.Title) == "" {
		return nil, core.M("AR-E0709", "{what}", "new "+n.Kind, "{need}", "--title", "{why}", "every item has a title", "{do}", "pass --title \"…\"")
	}
	var out *Created
	err := e.Mutate("new "+n.Kind, func(t *Tx) error {
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		ids := s.IDs()
		for id := range e.State.Items {
			ids = append(ids, id)
		}
		if err := e.V.Reserve(ids); err != nil {
			return err
		}
		c, err := e.create(s, n)
		if err != nil {
			return err
		}
		created := append([]string{c.ID}, c.Also...)
		for _, id := range created {
			if err := t.Emit(eventlog.Event{Type: "item.created", Subject: map[string]string{"item": id}, Data: map[string]any{"kind": strings.ToLower(string(core.KindOf(id))), "file": c.File}}); err != nil {
				return err
			}
		}
		t.Commit("new " + c.ID + ": " + n.Title)
		out = c
		return nil
	})
	return out, err
}

func (e *Engine) alloc(k core.Kind) (string, error) { return e.V.Allocate(k) }

func (e *Engine) write(rel string, data string) error {
	if platform.Exists(e.V.Path(rel)) {
		return core.M("AR-E0704", "{file}", rel)
	}
	return e.V.Write(rel, []byte(data))
}

func (e *Engine) template(name string) (string, string, error) {
	return items.Template(e.V.Dir, e.projectTypes(), name)
}

func (e *Engine) create(s *items.Set, n NewItem) (*Created, error) {
	q := items.Q
	switch n.Kind {
	case "req", "nfr":
		return e.createRequirement(n)
	case "spec":
		if !oneOf(n.Type, items.SpecTypes) {
			return nil, badValue(n.Type, "specification type", items.SpecTypes)
		}
		id, err := e.alloc(core.KindSPEC)
		if err != nil {
			return nil, err
		}
		tpl, src, err := e.template("spec-" + n.Type + ".md")
		if err != nil {
			return nil, core.Internal(err)
		}
		rel := items.DesignDir + "/" + id + "-" + slugOr(n.Title, "spec") + ".md"
		if err := e.write(rel, items.Render(tpl, map[string]string{"id": id, "title": q(n.Title)})); err != nil {
			return nil, err
		}
		return &Created{ID: id, Kind: "spec", File: rel, Template: src}, nil
	case "adr":
		id, err := e.alloc(core.KindADR)
		if err != nil {
			return nil, err
		}
		tpl, src, err := e.template("adr.md")
		if err != nil {
			return nil, core.Internal(err)
		}
		rel := items.DecisionsDir + "/" + id + "-" + slugOr(n.Title, "decision") + ".md"
		date := e.Now().UTC().Format("2006-01-02")
		if err := e.write(rel, items.Render(tpl, map[string]string{"id": id, "title": q(n.Title), "date": q(date)})); err != nil {
			return nil, err
		}
		return &Created{ID: id, Kind: "adr", File: rel, Template: src}, nil
	case "plan":
		return e.createPlan(s, n)
	case "phase":
		return e.createPhase(s, n)
	case "epic":
		return e.createEpic(s, n)
	case "feature":
		return e.createFeature(s, n)
	case "task":
		return e.createTask(s, n)
	}
	return nil, badValue(n.Kind, "item kind", NewKinds)
}

func (e *Engine) createRequirement(n NewItem) (*Created, error) {
	q := items.Q
	nfr := n.Kind == "nfr"
	if n.Priority == "" {
		n.Priority = "should"
	}
	if !oneOf(n.Priority, items.Priorities) {
		return nil, badValue(n.Priority, "priority", items.Priorities)
	}
	if n.Source == "" {
		n.Source = "user"
	}
	if !oneOf(n.Source, items.SourceTypes) {
		return nil, badValue(n.Source, "source", items.SourceTypes)
	}
	if n.Level == "" {
		n.Level = "unit"
	}
	if !oneOf(n.Level, items.TestLevels) {
		return nil, badValue(n.Level, "test level", items.TestLevels)
	}
	if nfr && n.Category != "" && !oneOf(n.Category, items.NFRCategories) {
		return nil, badValue(n.Category, "category", items.NFRCategories)
	}
	kind, k, name := "functional", core.KindREQ, "requirement.md"
	if nfr {
		kind, k, name = "nonfunctional", core.KindNFR, "nfr.md"
	}
	id, err := e.alloc(k)
	if err != nil {
		return nil, err
	}
	var also []string
	acc := " []"
	if len(n.Criteria) > 0 {
		var b strings.Builder
		for i, text := range n.Criteria {
			ac, err := e.alloc(core.KindAC)
			if err != nil {
				return nil, err
			}
			also = append(also, ac)
			aliases := ""
			if i < len(n.CriterionAliases) && len(n.CriterionAliases[i]) > 0 {
				aliases = ", aliases: [" + strings.Join(n.CriterionAliases[i], ", ") + "]"
			}
			b.WriteString("\n  - {id: " + ac + ", text: " + q(text) + aliases + ", verify: {method: test, level: " + n.Level + "}}")
		}
		acc = b.String()
	}
	statement := n.Statement
	if statement == "" {
		statement = "<the system shall …>"
	}
	tpl, src, err := e.template(name)
	if err != nil {
		return nil, core.Internal(err)
	}
	vals := map[string]string{"id": id, "kind": kind, "title": q(n.Title), "statement": q(statement), "priority": n.Priority,
		"area": q(n.Area), "source": n.Source, "acceptance": acc, "category": q(n.Category), "metric": q(n.Metric),
		"target": q(n.Target), "measurement": q(n.Measurement)}
	rel := items.RequirementsDir + "/" + id + "-" + slugOr(n.Title, "requirement") + ".md"
	text := items.Render(tpl, vals)
	if len(n.Aliases) > 0 {
		text = strings.Replace(text, "\nstatement:", "\naliases: ["+strings.Join(n.Aliases, ", ")+"]\nstatement:", 1)
	}
	if n.SourceRef != "" {
		text = strings.Replace(text, `ref: ""`, "ref: "+q(n.SourceRef), 1)
	}
	if err := e.write(rel, text); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: n.Kind, File: rel, Also: also, Template: src}, nil
}

func (e *Engine) createPlan(s *items.Set, n NewItem) (*Created, error) {
	q := items.Q
	if n.Mode == "" {
		n.Mode = e.State.Mode
		if n.Mode == "" {
			n.Mode = "new"
		}
	}
	if !oneOf(n.Mode, items.PlanModes) {
		return nil, badValue(n.Mode, "plan mode", items.PlanModes)
	}
	if n.PlanOrder <= 0 {
		n.PlanOrder = len(s.Plans) + 1
	}
	if n.Workflow != "" || n.WorkflowReason != "" {
		if err := checkWorkflow(n.Workflow, n.WorkflowReason); err != nil {
			return nil, err
		}
	}
	id, err := e.alloc(core.KindPLAN)
	if err != nil {
		return nil, err
	}
	phase, err := e.alloc(core.KindPHASE)
	if err != nil {
		return nil, err
	}
	epic, err := e.alloc(core.KindEPIC)
	if err != nil {
		return nil, err
	}
	goal := n.Goal
	if goal == "" {
		goal = "<the outcome this plan delivers>"
	}
	dir := items.PlansDir + "/" + id + "-" + slugOr(n.Title, "plan")
	if platform.Exists(e.V.Path(dir)) {
		return nil, core.M("AR-E0704", "{file}", dir)
	}
	// The Bootstrap phase of plan-new sets up an empty repository: a new product's first plan. Any other workflow, or
	// a later plan, starts from the open roadmap of plan-existing, keeping the plan's mode.
	shape := n.Mode
	if n.Mode == "new" && n.Workflow != "" && (n.Workflow != "product" || e.anyApprovedPlan()) {
		shape = "existing"
	}
	tpl, src, err := e.template("plan-" + shape + ".yaml")
	if err != nil {
		return nil, core.Internal(err)
	}
	vals := map[string]string{"id": id, "title": q(n.Title), "goal": q(goal), "priority": strconv.Itoa(n.PlanOrder), "phase": phase, "epic": epic}
	text := items.Render(tpl, vals)
	if shape != n.Mode {
		text = strings.Replace(text, "\nmode: "+shape+"\n", "\nmode: "+n.Mode+"\n", 1)
	}
	if n.Workflow != "" {
		b, err := items.SetWorkflow([]byte(text), n.Workflow, strings.TrimSpace(n.WorkflowReason))
		if err != nil {
			return nil, core.Internal(err)
		}
		text = string(b)
	}
	if err := e.write(dir+"/plan.yaml", text); err != nil {
		return nil, err
	}
	md, _, err := e.template("PLAN.md")
	if err != nil {
		return nil, core.Internal(err)
	}
	if err := e.write(dir+"/PLAN.md", items.Render(md, map[string]string{"title": n.Title})); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: "plan", File: dir + "/plan.yaml", Also: []string{phase, epic}, Template: src}, nil
}

// editPlan applies an edit to a plan's plan.yaml.
func (e *Engine) editPlan(p *items.Plan, edit func([]byte) ([]byte, error)) error {
	rel := p.Dir + "/plan.yaml"
	b, err := platform.ReadFile(e.V.Path(rel), 4<<20)
	if err != nil {
		return core.M("AR-E0707", "{file}", rel, "{reason}", err.Error())
	}
	out, err := edit(b)
	if err != nil {
		if errors.Is(err, items.ErrNotFound) {
			return core.Internal(err)
		}
		return core.M("AR-E0707", "{file}", rel, "{reason}", err.Error())
	}
	return e.V.Write(rel, out)
}

func (e *Engine) findPlan(s *items.Set, id string) (*items.Plan, error) {
	if p := s.Plans[s.Resolve(id)]; p != nil {
		return p, nil
	}
	if id == "" && len(s.Plans) == 1 {
		for _, p := range s.Plans {
			return p, nil
		}
	}
	if id == "" {
		return nil, core.M("AR-E0709", "{what}", "this item", "{need}", "--plan", "{why}", "the vault has "+strconv.Itoa(len(s.Plans))+" plans", "{do}", "pass --plan <plan>; 'agentready plan list' shows them")
	}
	return nil, core.M("AR-E0702", "{id}", id, "{what}", "plan", "{do}", "run 'agentready plan list'")
}

func (e *Engine) createPhase(s *items.Set, n NewItem) (*Created, error) {
	p, err := e.findPlan(s, n.Plan)
	if err != nil {
		return nil, err
	}
	id, err := e.alloc(core.KindPHASE)
	if err != nil {
		return nil, err
	}
	ph := items.Phase{Phase: id, Title: n.Title, Goal: n.Goal, ExitCriteria: n.Exit}
	if err := e.editPlan(p, func(b []byte) ([]byte, error) { return items.AddPhase(b, ph) }); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: "phase", File: p.Dir + "/plan.yaml"}, nil
}

func (e *Engine) createEpic(s *items.Set, n NewItem) (*Created, error) {
	phase := s.Resolve(n.Phase)
	planID, ok := s.Phases[phase]
	if !ok {
		return nil, core.M("AR-E0702", "{id}", n.Phase, "{what}", "phase", "{do}", "run 'agentready plan show <plan>' to see the phases")
	}
	p := s.Plans[planID]
	id, err := e.alloc(core.KindEPIC)
	if err != nil {
		return nil, err
	}
	ep := items.Epic{Epic: id, Title: n.Title, Features: []string{}}
	if err := e.editPlan(p, func(b []byte) ([]byte, error) { return items.AddEpic(b, phase, ep) }); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: "epic", File: p.Dir + "/plan.yaml"}, nil
}

func (e *Engine) createFeature(s *items.Set, n NewItem) (*Created, error) {
	q := items.Q
	epic := s.Resolve(n.Epic)
	planID, ok := s.Epics[epic]
	if !ok {
		return nil, core.M("AR-E0702", "{id}", n.Epic, "{what}", "epic", "{do}", "run 'agentready plan show <plan>' to see the epics")
	}
	p := s.Plans[planID]
	if n.FeatureKind == "" {
		n.FeatureKind = "feat"
	}
	if !oneOf(n.FeatureKind, items.FeatureKinds) {
		return nil, badValue(n.FeatureKind, "feature kind", items.FeatureKinds)
	}
	id, err := e.alloc(core.KindFEAT)
	if err != nil {
		return nil, err
	}
	slug := slugOr(n.Title, "feature")
	branch := n.Branch
	if branch == "" {
		branch = n.FeatureKind + "/p" + phaseNumber(p, epic) + "-" + slug
	}
	if re, err := regexp.Compile(e.Cfg.Git.BranchPattern); err == nil && e.Cfg.Git.BranchPattern != "" && !re.MatchString(branch) {
		return nil, badValue(branch, "branch name", []string{"names matching git.branch_pattern " + e.Cfg.Git.BranchPattern})
	}
	tpl, src, err := e.template("feature.md")
	if err != nil {
		return nil, core.Internal(err)
	}
	rel := p.Dir + "/features/" + id + "-" + slug + ".md"
	if err := e.write(rel, items.Render(tpl, map[string]string{"id": id, "title": q(n.Title), "kind": n.FeatureKind, "branch": q(branch)})); err != nil {
		return nil, err
	}
	if err := e.editPlan(p, func(b []byte) ([]byte, error) { return items.AddFeature(b, epic, id) }); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: "feature", File: rel, Template: src}, nil
}

// phaseNumber is the two-digit position of the epic's phase in the roadmap, for branch names (feat/p03-…).
func phaseNumber(p *items.Plan, epic string) string {
	for i, ph := range p.Roadmap {
		for _, ep := range ph.Epics {
			if ep.Epic == epic {
				return pad2(i + 1)
			}
		}
	}
	return pad2(len(p.Roadmap))
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func (e *Engine) createTask(s *items.Set, n NewItem) (*Created, error) {
	q := items.Q
	fid := s.Resolve(n.Feature)
	f := s.Features[fid]
	if f == nil {
		return nil, core.M("AR-E0702", "{id}", n.Feature, "{what}", "feature", "{do}", "run 'agentready plan show <plan>' to see the features")
	}
	p := s.Plans[f.Plan]
	id, err := e.alloc(core.KindTASK)
	if err != nil {
		return nil, err
	}
	gates := e.Cfg.GateProfiles.Task
	tpl, src, err := e.template("task.md")
	if err != nil {
		return nil, core.Internal(err)
	}
	rel := p.Dir + "/tasks/" + id + "-" + slugOr(n.Title, "task") + ".md"
	if err := e.write(rel, items.Render(tpl, map[string]string{"id": id, "title": q(n.Title), "feature": fid, "gates": items.QList(gates)})); err != nil {
		return nil, err
	}
	return &Created{ID: id, Kind: "task", File: rel, Template: src}, nil
}

// ---- registers ----

// RegisterChange is the outcome of a register command.
type RegisterChange struct {
	ID     string `json:"id"`
	File   string `json:"file"`
	Action string `json:"action"`
	Status string `json:"status"`
}

func registerFile(name string) string { return items.RegistersDir + "/" + name }

func (e *Engine) readRegister(rel string) ([]byte, error) {
	p := e.V.Path(rel)
	if !platform.Exists(p) {
		return nil, nil
	}
	b, err := platform.ReadFile(p, 4<<20)
	if err != nil {
		return nil, core.M("AR-E0707", "{file}", rel, "{reason}", err.Error())
	}
	return b, nil
}

// AddEntry appends a register entry with a fresh identifier; fill receives the identifier and returns the entry.
func (e *Engine) AddEntry(name string, kind core.Kind, fill func(id string) any) (*RegisterChange, error) {
	var out *RegisterChange
	rel := registerFile(name)
	err := e.Mutate(kindCommand(kind)+" add", func(t *Tx) error {
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		if err := e.V.Reserve(s.IDs()); err != nil {
			return err
		}
		b, err := e.readRegister(rel)
		if err != nil {
			return err
		}
		id, err := e.alloc(kind)
		if err != nil {
			return err
		}
		updated, err := items.AppendEntry(b, fill(id))
		if err != nil {
			return core.M("AR-E0707", "{file}", rel, "{reason}", err.Error())
		}
		if err := e.V.Write(rel, updated); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "item.created", Subject: map[string]string{"item": id}, Data: map[string]any{"kind": strings.ToLower(string(kind)), "file": rel}}); err != nil {
			return err
		}
		t.Commit("add " + id)
		out = &RegisterChange{ID: id, File: rel, Action: "added", Status: "open"}
		return nil
	})
	return out, err
}

func kindCommand(k core.Kind) string {
	switch k {
	case core.KindQ:
		return "question"
	case core.KindASM:
		return "assumption"
	}
	return "risk"
}

// UpdateEntry changes fields of a register entry. check sees the current set and may refuse.
func (e *Engine) UpdateEntry(name, id, action, status string, check func(s *items.Set, id string) error, fields map[string]any) (*RegisterChange, error) {
	var out *RegisterChange
	rel := registerFile(name)
	err := e.Mutate(action, func(t *Tx) error {
		s, err := e.LoadItems()
		if err != nil {
			return err
		}
		rid := s.Resolve(id)
		if check != nil {
			if err := check(s, rid); err != nil {
				return err
			}
		}
		b, err := e.readRegister(rel)
		if err != nil {
			return err
		}
		updated, err := items.UpdateEntry(b, rid, fields)
		if errors.Is(err, items.ErrNotFound) {
			return core.M("AR-E0702", "{id}", id, "{what}", "entry", "{do}", "check the identifier in "+rel)
		}
		if err != nil {
			return core.M("AR-E0707", "{file}", rel, "{reason}", err.Error())
		}
		if err := e.V.Write(rel, updated); err != nil {
			return err
		}
		reg := strings.TrimSuffix(name, ".yaml")
		if err := t.Emit(eventlog.Event{Type: "register.updated", Subject: map[string]string{"item": rid}, Data: map[string]any{"register": reg, "action": action, "status": status}}); err != nil {
			return err
		}
		t.Commit(action + " " + rid)
		out = &RegisterChange{ID: rid, File: rel, Action: action, Status: status}
		return nil
	})
	return out, err
}

// ActorName names the person or session that answers or validates a register entry.
func (e *Engine) ActorName() string {
	a := e.Actor()
	if a.Session != "" {
		return a.Session
	}
	if a.OSUser != "" {
		return "human:" + a.OSUser
	}
	return "human"
}

// Stamp is the current time in the worklog's format.
func (e *Engine) Stamp() string { return core.FormatTime(e.Now()) }
