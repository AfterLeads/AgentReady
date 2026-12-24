package items

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// Folders of the specification baseline and the plans.
const (
	RequirementsDir = "specs/requirements"
	DesignDir       = "specs/design"
	DecisionsDir    = "specs/decisions"
	RegistersDir    = "specs/registers"
	PlansDir        = "plans"
)

// Register files.
const (
	QuestionsFile   = "questions.yaml"
	AssumptionsFile = "assumptions.yaml"
	RisksFile       = "risks.yaml"
	ParametersFile  = "parameters.yaml"
	GlossaryFile    = "glossary.yaml"
	InventoryFile   = "inventory.yaml"
)

// maxItemBytes bounds the size of one authored file.
const maxItemBytes = 4 << 20

// CriterionRef places a criterion inside its requirement.
type CriterionRef struct {
	Criterion
	Requirement string `json:"requirement"`
}

// Set is every authored item of a vault, read once. Load never fails because of item content: what cannot be
// read becomes a diagnostic, so that one broken file does not hide the rest.
type Set struct {
	Requirements map[string]*Requirement
	Criteria     map[string]*CriterionRef
	Specs        map[string]*Spec
	ADRs         map[string]*ADR
	Plans        map[string]*Plan
	Features     map[string]*Feature
	Tasks        map[string]*Task
	Questions    []*Question
	Assumptions  []*Assumption
	Risks        []*Risk
	Parameters   []*Parameter
	Glossary     []*Term
	Inventory    []*Capability

	// Files maps a vault-relative path to the identifier of the item it holds ("" for registers).
	Files map[string]string
	// Hashes maps a vault-relative path to the SHA-256 of its normalised bytes.
	Hashes map[string]string
	// Aliases maps an alias to the identifier it resolves to.
	Aliases map[string]string
	// Phases and Epics map their identifiers to the plan that defines them.
	Phases map[string]string
	Epics  map[string]string
	// Defined maps every identifier defined anywhere (items, criteria, phases, epics, register entries) to the
	// file that defines it; a second definition is reported.
	Defined map[string]string

	Diags []Diag
}

func newSet() *Set {
	return &Set{
		Requirements: map[string]*Requirement{}, Criteria: map[string]*CriterionRef{}, Specs: map[string]*Spec{},
		ADRs: map[string]*ADR{}, Plans: map[string]*Plan{}, Features: map[string]*Feature{}, Tasks: map[string]*Task{},
		Files: map[string]string{}, Hashes: map[string]string{}, Aliases: map[string]string{},
		Phases: map[string]string{}, Epics: map[string]string{}, Defined: map[string]string{},
	}
}

func (s *Set) diag(rule, sev, file string, line int, item, msg string) {
	s.Diags = append(s.Diags, Diag{Rule: rule, Severity: sev, File: file, Line: line, Item: item, Message: msg})
}

// define records where an identifier is defined and reports a duplicate.
func (s *Set) define(id, file string, line int) bool {
	if id == "" {
		return false
	}
	if prev, ok := s.Defined[id]; ok {
		s.diag("ITM-DUP", Error, file, line, id, id+" is already defined in "+prev)
		return false
	}
	s.Defined[id] = file
	return true
}

// Resolve returns the identifier an alias stands for, or the argument itself.
func (s *Set) Resolve(id string) string {
	if to, ok := s.Aliases[id]; ok {
		return to
	}
	return id
}

// Exists reports whether an identifier (or an alias) is defined.
func (s *Set) Exists(id string) bool {
	_, ok := s.Defined[s.Resolve(id)]
	return ok
}

// IDs returns every identifier defined in the set, sorted.
func (s *Set) IDs() []string {
	out := make([]string, 0, len(s.Defined))
	for id := range s.Defined {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Load reads every authored item under the vault directory dir.
func Load(dir string) (*Set, error) {
	s := newSet()
	read := func(rel string) ([]byte, bool) {
		b, err := platform.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)), maxItemBytes)
		if err != nil {
			s.diag("ITM-READ", Error, rel, 0, "", "cannot be read: "+err.Error())
			return nil, false
		}
		for _, p := range FormatProblems(b) {
			s.diag("FMT-01", Error, rel, 0, "", "the file "+p+" (UTF-8 without BOM, LF endings and a final newline are required)")
		}
		sum := sha256.Sum256(platform.Normalise(b))
		s.Hashes[rel] = "sha256:" + hex.EncodeToString(sum[:])
		return b, true
	}
	list := func(rel, suffix string) []string {
		var out []string
		ents, err := platform.ListDir(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return nil
		}
		for _, e := range ents {
			switch {
			case !e.IsDir() && strings.HasSuffix(e.Name(), suffix):
				out = append(out, path.Join(rel, e.Name()))
			case e.IsDir() && holdsItemFiles(filepath.Join(dir, filepath.FromSlash(rel), e.Name()), suffix),
				!e.IsDir() && strings.HasPrefix(e.Name(), core.IDPrefix+"-"):
				// an item in a subfolder or with another extension would otherwise vanish from every check
				s.diag("ITM-FILE", Warn, path.Join(rel, e.Name()), 0, "", "is not read: items are "+suffix+" files directly in "+rel+"/")
			}
		}
		sort.Strings(out)
		return out
	}

	for _, f := range list(RequirementsDir, ".md") {
		if b, ok := read(f); ok {
			s.loadRequirement(f, b)
		}
	}
	for _, f := range list(DesignDir, ".md") {
		if b, ok := read(f); ok {
			s.loadSpec(f, b)
		}
	}
	for _, f := range list(DecisionsDir, ".md") {
		if b, ok := read(f); ok {
			s.loadADR(f, b)
		}
	}
	s.loadRegisters(dir, read)
	ents, _ := platform.ListDir(filepath.Join(dir, PlansDir))
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		pdir := path.Join(PlansDir, e.Name())
		if !platform.Exists(filepath.Join(dir, filepath.FromSlash(pdir), "plan.yaml")) {
			s.diag("PLN-FILE", Error, pdir, 0, "", "the plan folder has no plan.yaml")
			continue
		}
		b, ok := read(pdir + "/plan.yaml")
		if !ok {
			continue
		}
		p := s.loadPlan(pdir, b)
		for _, f := range list(pdir+"/features", ".md") {
			if b, ok := read(f); ok {
				s.loadFeature(f, b, p)
			}
		}
		for _, f := range list(pdir+"/tasks", ".md") {
			if b, ok := read(f); ok {
				s.loadTask(f, b, p)
			}
		}
	}
	for alias, to := range s.Aliases {
		if prev, ok := s.Defined[alias]; ok {
			s.diag("ITM-ALIAS", Error, s.Defined[to], 0, to, "alias "+alias+" is also an identifier defined in "+prev)
		}
	}
	s.placeFeatures()
	sort.SliceStable(s.Diags, func(i, j int) bool {
		if s.Diags[i].File != s.Diags[j].File {
			return s.Diags[i].File < s.Diags[j].File
		}
		return s.Diags[i].Line < s.Diags[j].Line
	})
	return s, nil
}

// holdsItemFiles reports whether a folder holds, at any depth, a file that looks like an item.
func holdsItemFiles(folder, suffix string) bool {
	found := false
	_ = platform.Walk(folder, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), suffix) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// fileID checks that the item's identifier is well formed, of the expected kind, and equals the file-name prefix.
func (s *Set) fileID(file, id string, line int, kinds ...core.Kind) bool {
	if id == "" {
		s.diag("ITM-ID", Error, file, line, "", "the required key id is missing")
		return false
	}
	pid, ok := core.ParseID(id)
	if !ok {
		s.diag("ITM-ID", Error, file, line, id, id+" is not a well-formed identifier (AR-<KIND>-<number>)")
		return false
	}
	match := false
	for _, k := range kinds {
		match = match || pid.Kind == k
	}
	if !match {
		s.diag("ITM-ID", Error, file, line, id, id+" has the wrong kind for this folder")
		return false
	}
	base := path.Base(file)
	if base != "plan.yaml" && base != id+".md" && !strings.HasPrefix(base, id+"-") {
		s.diag("ITM-ID", Error, file, line, id, "the file name must start with the identifier "+id)
	}
	return true
}

func (s *Set) aliases(file, id string, aliases []string) {
	for _, a := range aliases {
		if prev, ok := s.Aliases[a]; ok && prev != id {
			s.diag("ITM-ALIAS", Error, file, 0, id, "alias "+a+" already resolves to "+prev)
			continue
		}
		s.Aliases[a] = id
	}
}

func (s *Set) frontmatter(file string, data []byte, out any) (meta Meta, body string, ok bool) {
	front, start, body, found := Split(data)
	if !found {
		s.diag("ITM-FRONT", Error, file, 1, "", "the file has no YAML frontmatter between two '---' lines")
		return Meta{File: file}, body, false
	}
	meta = Meta{File: file, Hash: s.Hashes[file], Lines: keyLines(front, start)}
	for _, m := range decode(front, out, start) {
		s.diag("ITM-SCHEMA", Error, file, m.line, "", m.msg)
	}
	return meta, body, true
}

func (s *Set) loadRequirement(file string, data []byte) {
	r := &Requirement{}
	meta, body, ok := s.frontmatter(file, data, r)
	if !ok {
		return
	}
	r.Meta, r.Body = meta, body
	if !s.fileID(file, r.ID, meta.Line("id"), core.KindREQ, core.KindNFR) || !s.define(r.ID, file, meta.Line("id")) {
		return
	}
	s.Files[file] = r.ID
	s.Requirements[r.ID] = r
	s.aliases(file, r.ID, r.Aliases)
	for _, c := range r.Acceptance {
		if c.ID == "" {
			continue
		}
		if _, ok := core.ParseID(c.ID); !ok || core.KindOf(c.ID) != core.KindAC {
			s.diag("REQ-AC", Error, file, meta.Line("acceptance"), r.ID, c.ID+" is not an acceptance criterion identifier (AR-AC-<number>)")
			continue
		}
		if s.define(c.ID, file, meta.Line("acceptance")) {
			s.Criteria[c.ID] = &CriterionRef{Criterion: c, Requirement: r.ID}
			s.aliases(file, c.ID, c.Aliases)
		}
	}
}

func (s *Set) loadSpec(file string, data []byte) {
	sp := &Spec{}
	meta, body, ok := s.frontmatter(file, data, sp)
	if !ok {
		return
	}
	sp.Meta, sp.Body, sp.Sections = meta, body, Sections(body)
	if !s.fileID(file, sp.ID, meta.Line("id"), core.KindSPEC) || !s.define(sp.ID, file, meta.Line("id")) {
		return
	}
	for _, c := range sp.Components {
		switch v := c.(type) {
		case string:
			sp.Uses = append(sp.Uses, v)
		case map[string]any:
			comp := Component{}
			comp.ID, _ = v["id"].(string)
			comp.Responsibility, _ = v["responsibility"].(string)
			comp.DependsOn = stringList(v["depends_on"])
			comp.Paths = stringList(v["paths"])
			for k := range v {
				if k != "id" && k != "responsibility" && k != "depends_on" && k != "paths" {
					s.diag("SPC-COMP", Error, file, meta.Line("components"), sp.ID, "component entries know id, responsibility, depends_on and paths, not "+k)
				}
			}
			sp.Registry = append(sp.Registry, comp)
		default:
			s.diag("SPC-COMP", Error, file, meta.Line("components"), sp.ID, "a component is an identifier or an entry with id, responsibility, depends_on and paths")
		}
	}
	s.Files[file] = sp.ID
	s.Specs[sp.ID] = sp
	s.aliases(file, sp.ID, sp.Aliases)
}

func itoa(n int) string { return strconv.Itoa(n) }

func stringList(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		if str, ok := x.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

func (s *Set) loadADR(file string, data []byte) {
	a := &ADR{}
	meta, body, ok := s.frontmatter(file, data, a)
	if !ok {
		return
	}
	a.Meta, a.Sections = meta, Sections(body)
	if !s.fileID(file, a.ID, meta.Line("id"), core.KindADR) || !s.define(a.ID, file, meta.Line("id")) {
		return
	}
	s.Files[file] = a.ID
	s.ADRs[a.ID] = a
	s.aliases(file, a.ID, a.Aliases)
}

func (s *Set) loadPlan(dir string, data []byte) *Plan {
	file := dir + "/plan.yaml"
	p := &Plan{Dir: dir}
	p.Meta = Meta{File: file, Hash: s.Hashes[file], Lines: keyLines(data, 1)}
	for _, m := range decode(data, p, 1) {
		s.diag("ITM-SCHEMA", Error, file, m.line, "", m.msg)
	}
	if !s.fileID(file, p.ID, p.Line("id"), core.KindPLAN) {
		return p
	}
	if base := path.Base(dir); base != p.ID && !strings.HasPrefix(base, p.ID+"-") {
		s.diag("ITM-ID", Error, file, p.Line("id"), p.ID, "the plan folder name must start with the identifier "+p.ID)
	}
	if !s.define(p.ID, file, p.Line("id")) {
		return p
	}
	s.Files[file] = p.ID
	s.Plans[p.ID] = p
	s.aliases(file, p.ID, p.Aliases)
	for _, ph := range p.Roadmap {
		if ph.Phase != "" && s.define(ph.Phase, file, p.Line("roadmap")) {
			s.Phases[ph.Phase] = p.ID
		}
		for _, ep := range ph.Epics {
			if ep.Epic != "" && s.define(ep.Epic, file, p.Line("roadmap")) {
				s.Epics[ep.Epic] = p.ID
			}
		}
	}
	return p
}

func (s *Set) loadFeature(file string, data []byte, p *Plan) {
	f := &Feature{Plan: p.ID}
	meta, body, ok := s.frontmatter(file, data, f)
	if !ok {
		return
	}
	f.Meta, f.Body = meta, body
	if !s.fileID(file, f.ID, meta.Line("id"), core.KindFEAT) || !s.define(f.ID, file, meta.Line("id")) {
		return
	}
	s.Files[file] = f.ID
	s.Features[f.ID] = f
	s.aliases(file, f.ID, f.Aliases)
}

func (s *Set) loadTask(file string, data []byte, p *Plan) {
	t := &Task{Plan: p.ID}
	meta, body, ok := s.frontmatter(file, data, t)
	if !ok {
		return
	}
	t.Meta, t.Body = meta, body
	if !s.fileID(file, t.ID, meta.Line("id"), core.KindTASK) || !s.define(t.ID, file, meta.Line("id")) {
		return
	}
	s.Files[file] = t.ID
	s.Tasks[t.ID] = t
	s.aliases(file, t.ID, t.Aliases)
}

// placeFeatures sets each feature's phase and epic from its plan's roadmap. A feature that the roadmap lists twice
// or not at all is reported by Check.
func (s *Set) placeFeatures() {
	for _, p := range s.Plans {
		for _, ph := range p.Roadmap {
			for _, ep := range ph.Epics {
				for _, fid := range ep.Features {
					if f, ok := s.Features[s.Resolve(fid)]; ok && f.Plan == p.ID && f.Epic == "" {
						f.Phase, f.Epic = ph.Phase, ep.Epic
					}
				}
			}
		}
	}
}

// registerLines returns the file line of each entry of a YAML sequence.
func registerLines(data []byte) []int {
	var n yaml.Node
	if yaml.Load(data, &n) != nil || len(n.Content) == 0 || n.Content[0].Kind != yaml.SequenceNode {
		return nil
	}
	var out []int
	for _, c := range n.Content[0].Content {
		out = append(out, c.Line)
	}
	return out
}

func (s *Set) loadRegisters(dir string, read func(string) ([]byte, bool)) {
	load := func(name string, out any) []int {
		file := RegistersDir + "/" + name
		b, ok := read(file)
		if !ok {
			return nil
		}
		if strings.TrimSpace(string(b)) == "" || strings.TrimSpace(string(b)) == "[]" {
			return nil
		}
		for _, m := range decode(b, out, 1) {
			s.diag("REG-SCHEMA", Error, file, m.line, "", m.msg)
		}
		s.Files[file] = ""
		return registerLines(b)
	}
	has := func(name string) bool {
		return platform.Exists(filepath.Join(dir, filepath.FromSlash(RegistersDir), name))
	}
	known := map[string]bool{QuestionsFile: true, AssumptionsFile: true, RisksFile: true, ParametersFile: true, GlossaryFile: true, InventoryFile: true}
	ents, _ := platform.ListDir(filepath.Join(dir, filepath.FromSlash(RegistersDir)))
	for _, e := range ents {
		if !known[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			s.diag("ITM-FILE", Warn, RegistersDir+"/"+e.Name(), 0, "", "is not read: the registers are "+
				QuestionsFile+", "+AssumptionsFile+", "+RisksFile+", "+ParametersFile+", "+GlossaryFile+" and "+InventoryFile)
		}
	}
	line := func(lines []int, i int) int {
		if i < len(lines) {
			return lines[i]
		}
		return 1
	}
	if has(QuestionsFile) {
		lines := load(QuestionsFile, &s.Questions)
		for i, q := range s.Questions {
			q.Line = line(lines, i)
			s.registerID(QuestionsFile, q.ID, q.Line, core.KindQ)
		}
	}
	if has(AssumptionsFile) {
		lines := load(AssumptionsFile, &s.Assumptions)
		for i, a := range s.Assumptions {
			a.Line = line(lines, i)
			s.registerID(AssumptionsFile, a.ID, a.Line, core.KindASM)
		}
	}
	if has(RisksFile) {
		lines := load(RisksFile, &s.Risks)
		for i, r := range s.Risks {
			r.Line = line(lines, i)
			s.registerID(RisksFile, r.ID, r.Line, core.KindRISK)
		}
	}
	if has(ParametersFile) {
		lines := load(ParametersFile, &s.Parameters)
		seen := map[string]int{}
		for i, p := range s.Parameters {
			p.Line = line(lines, i)
			if prev, ok := seen[p.Key]; ok {
				s.diag("CNS-03", Error, RegistersDir+"/"+ParametersFile, p.Line, "", "parameter "+p.Key+" is declared twice (first on line "+itoa(prev)+")")
			}
			seen[p.Key] = p.Line
		}
	}
	if has(GlossaryFile) {
		lines := load(GlossaryFile, &s.Glossary)
		for i, t := range s.Glossary {
			t.Line = line(lines, i)
		}
	}
	if has(InventoryFile) {
		lines := load(InventoryFile, &s.Inventory)
		for i, c := range s.Inventory {
			c.Line = line(lines, i)
			s.define(c.ID, RegistersDir+"/"+InventoryFile, c.Line)
		}
	}
}

func (s *Set) registerID(name, id string, line int, kind core.Kind) {
	file := RegistersDir + "/" + name
	if id == "" {
		s.diag("REG-ID", Error, file, line, "", "the entry has no id")
		return
	}
	if p, ok := core.ParseID(id); !ok || p.Kind != kind {
		s.diag("REG-ID", Error, file, line, id, id+" is not an "+string(kind)+" identifier (AR-"+string(kind)+"-<number>)")
		return
	}
	s.define(id, file, line)
}
