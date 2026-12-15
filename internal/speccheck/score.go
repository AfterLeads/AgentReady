// Package speccheck scores and checks the authored specification: the completeness rules CMP-01 to CMP-11
// , the requirement syntax lint for the EARS and RFC 2119 styles and the glossary rule
// CNS-11. It reads items only and changes nothing.
package speccheck

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/items"
)

// Item kinds of a score.
const (
	KindRequirement = "requirement"
	KindNFR         = "nfr"
	KindCriterion   = "criterion"
	KindFeature     = "feature"
	KindTask        = "task"
	KindSpec        = "spec"
)

// Weights of the completeness rules.
var Weights = map[string]int{
	"CMP-01": 30, "CMP-02": 20, "CMP-03": 15, "CMP-04": 15, "CMP-05": 15, "CMP-06": 10,
	"CMP-07": 10, "CMP-08": 30, "CMP-09": 20, "CMP-10": 20, "CMP-11": 10,
}

// Defect is one violated completeness rule of one item.
type Defect struct {
	items.Diag
	Weight int `json:"weight"`
}

// ItemScore is the completeness of one item: 100 minus the weights of its violated rules, never below 0.
type ItemScore struct {
	Item    string   `json:"item"`
	Kind    string   `json:"kind"`
	File    string   `json:"file"`
	Score   int      `json:"score"`
	Defects []Defect `json:"defects,omitempty"`
}

// Report is the completeness of a plan, or of the whole vault: the mean of its item scores.
type Report struct {
	Plan    string      `json:"plan,omitempty"`
	Score   float64     `json:"score"`
	Min     int         `json:"min"`
	Pass    bool        `json:"pass"`
	Defects int         `json:"defects"`
	Items   []ItemScore `json:"items"`
}

// Options say which items count and how they are read.
type Options struct {
	Plan  *items.Plan // nil: every item of the vault
	Style string      // rfc2119 (default) | ears
	Min   int         // the passing score; 0 passes everything
	Terms []string    // ambiguous terms added to the default list
}

// Selection is the items a plan rests on: its features and tasks, the requirements of its project and those its
// features name, their criteria, and the specifications of its project. Deprecated requirements do not count.
type Selection struct {
	Requirements []*items.Requirement
	Features     []*items.Feature
	Tasks        []*items.Task
	Specs        []*items.Spec
}

func project(p string) string {
	if p == "" {
		return "main"
	}
	return p
}

// Select returns the items of a plan, or every item when the plan is nil, in identifier order.
func Select(s *items.Set, p *items.Plan) Selection {
	var sel Selection
	want := map[string]bool{}
	for _, id := range sortedKeys(s.Features) {
		f := s.Features[id]
		if p != nil && f.Plan != p.ID {
			continue
		}
		sel.Features = append(sel.Features, f)
		for _, r := range f.Requirements {
			want[r] = true
		}
	}
	for _, id := range sortedKeys(s.Tasks) {
		t := s.Tasks[id]
		if f := s.Features[t.Feature]; p == nil || t.Plan == p.ID || (t.Plan == "" && f != nil && f.Plan == p.ID) {
			sel.Tasks = append(sel.Tasks, t)
		}
	}
	for _, id := range sortedKeys(s.Requirements) {
		r := s.Requirements[id]
		if r.Status == "deprecated" {
			continue
		}
		if p == nil || want[id] || project(r.Project) == project(p.Project) {
			sel.Requirements = append(sel.Requirements, r)
		}
	}
	for _, id := range sortedKeys(s.Specs) {
		if sp := s.Specs[id]; p == nil || project(sp.Project) == project(p.Project) {
			sel.Specs = append(sel.Specs, sp)
		}
	}
	return sel
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Score evaluates the completeness rules over the selected items.
func Score(s *items.Set, o Options) *Report {
	sel := Select(s, o.Plan)
	sc := &scorer{s: s, style: o.Style, amb: ambiguous(o.Terms)}
	rep := &Report{Min: o.Min, Items: []ItemScore{}}
	if o.Plan != nil {
		rep.Plan = o.Plan.ID
	}
	for _, r := range sel.Requirements {
		rep.Items = append(rep.Items, sc.requirement(r))
		for i := range r.Acceptance {
			rep.Items = append(rep.Items, sc.criterion(r, &r.Acceptance[i]))
		}
	}
	for _, f := range sel.Features {
		rep.Items = append(rep.Items, sc.feature(f))
	}
	for _, t := range sel.Tasks {
		rep.Items = append(rep.Items, sc.task(t))
	}
	for _, sp := range sel.Specs {
		rep.Items = append(rep.Items, sc.spec(sp))
	}
	sum := 0
	for i := range rep.Items {
		it := &rep.Items[i]
		it.Score = 100
		for _, d := range it.Defects {
			it.Score -= d.Weight
		}
		if it.Score < 0 {
			it.Score = 0
		}
		sum += it.Score
		rep.Defects += len(it.Defects)
	}
	rep.Score = 100
	if n := len(rep.Items); n > 0 {
		rep.Score = math.Floor(float64(sum)/float64(n)*10) / 10
	}
	rep.Pass = rep.Score >= float64(o.Min)
	return rep
}

// FormatScore writes a score with at most one decimal: 85, 92.5.
func FormatScore(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Problems returns every defect as a diagnostic, worst item first.
func (r *Report) Problems() []items.Diag {
	its := append([]ItemScore(nil), r.Items...)
	sort.SliceStable(its, func(i, j int) bool { return its[i].Score < its[j].Score })
	var out []items.Diag
	for _, it := range its {
		for _, d := range it.Defects {
			x := d.Diag
			x.Message += " (−" + strconv.Itoa(d.Weight) + ")"
			out = append(out, x)
		}
	}
	return out
}

type scorer struct {
	s     *items.Set
	style string
	amb   []*regexp.Regexp
}

// add records a rule once per item; further reasons join its message.
func add(it *ItemScore, rule, file string, line int, msg string) {
	for i := range it.Defects {
		if it.Defects[i].Rule == rule {
			it.Defects[i].Message += "; " + msg
			return
		}
	}
	it.Defects = append(it.Defects, Defect{Diag: items.Diag{Rule: rule, Severity: items.Warn, File: file, Line: line, Item: it.Item, Message: msg},
		Weight: Weights[rule]})
}

func (sc *scorer) requirement(r *items.Requirement) ItemScore {
	it := ItemScore{Item: r.ID, Kind: KindRequirement, File: r.File}
	if r.Kind == "nonfunctional" {
		it.Kind = KindNFR
	}
	st := r.Statement
	line := r.Line("statement")
	if len(r.Acceptance) == 0 {
		add(&it, "CMP-01", r.File, r.Line("acceptance"), "no acceptance criterion")
	}
	if terms := sc.ambiguousIn(st); len(terms) > 0 {
		add(&it, "CMP-03", r.File, line, "ambiguous term in the statement: "+strings.Join(terms, ", "))
	}
	if n := len(Keywords(st, sc.style)); n > 1 {
		add(&it, "CMP-04", r.File, line, "compound statement: "+strconv.Itoa(n)+" normative keywords")
	} else if joinedObligation.MatchString(st) {
		add(&it, "CMP-04", r.File, line, "compound statement: \"and\" joins two obligations")
	}
	if strings.TrimSpace(st) == "" {
		add(&it, "CMP-06", r.File, line, "the statement is empty")
	}
	for key, v := range map[string]string{"title": r.Title, "statement": st, "rationale": r.Rationale} {
		if p := Placeholder(v); p != "" {
			add(&it, "CMP-06", r.File, r.Line(key), "placeholder "+p+" in "+key)
		}
	}
	if p := Placeholder(r.Body); p != "" {
		add(&it, "CMP-06", r.File, 0, "placeholder "+p+" in the body")
	}
	if r.Source.Type == "" {
		add(&it, "CMP-07", r.File, r.Line("source"), "no source")
	} else if r.Source.Type == "inferred" && strings.TrimSpace(r.Rationale) == "" {
		add(&it, "CMP-07", r.File, r.Line("rationale"), "an inferred requirement needs a rationale")
	}
	if it.Kind == KindNFR {
		var miss []string
		for k, v := range map[string]string{"metric": r.Metric, "target": r.Target, "measurement": r.Measurement} {
			if strings.TrimSpace(v) == "" {
				miss = append(miss, k)
			}
		}
		if len(miss) > 0 {
			sort.Strings(miss)
			add(&it, "CMP-08", r.File, line, "no "+strings.Join(miss, ", "))
		}
	}
	for _, p := range sc.s.Parameters {
		if lit := literalFor(st, p); lit != "" {
			add(&it, "CMP-11", r.File, line, "the literal "+lit+" restates the parameter "+p.Key+"; write {{param:"+p.Key+"}}")
		}
	}
	return it
}

var undecidable = regexp.MustCompile(`(?i)\b(works|correctly|as expected)\b`)

func (sc *scorer) criterion(r *items.Requirement, c *items.Criterion) ItemScore {
	it := ItemScore{Item: c.ID, Kind: KindCriterion, File: r.File}
	line := r.Line("acceptance")
	var miss []string
	if c.Verify.Method == "" {
		miss = append(miss, "method")
	}
	if c.Verify.Level == "" {
		miss = append(miss, "level")
	}
	if len(miss) > 0 {
		add(&it, "CMP-02", r.File, line, "no verification "+strings.Join(miss, " or "))
	}
	if m := undecidable.FindString(c.Text); m != "" {
		add(&it, "CMP-05", r.File, line, "not decidable: \""+m+"\" says no observable outcome")
	}
	if strings.TrimSpace(c.Text) == "" {
		add(&it, "CMP-06", r.File, line, "the criterion text is empty")
	} else if p := Placeholder(c.Text); p != "" {
		add(&it, "CMP-06", r.File, line, "placeholder "+p+" in the criterion")
	}
	return it
}

func (sc *scorer) feature(f *items.Feature) ItemScore {
	it := ItemScore{Item: f.ID, Kind: KindFeature, File: f.File}
	switch {
	case f.HumanTest == nil || (len(f.HumanTest.Steps) == 0 && strings.TrimSpace(f.HumanTest.None) == ""):
		add(&it, "CMP-09", f.File, f.Line("human_test"), "no human test and no reason for none")
	}
	if len(f.Scope) == 0 {
		add(&it, "CMP-09", f.File, f.Line("scope"), "no scope")
	}
	if len(f.Acceptance) == 0 {
		add(&it, "CMP-09", f.File, f.Line("acceptance"), "no criteria")
	}
	texts := map[string]string{"title": f.Title, "body": f.Body}
	if f.HumanTest != nil {
		for _, s := range f.HumanTest.Steps {
			texts["human_test"] += s.Do + "\n" + s.Expect + "\n"
		}
	}
	for _, k := range []string{"title", "human_test", "body"} {
		if p := Placeholder(texts[k]); p != "" {
			add(&it, "CMP-06", f.File, f.Line(k), "placeholder "+p+" in "+k)
		}
	}
	return it
}

var testStep = regexp.MustCompile(`(?i)\b(tests?|failing|red)\b`)

func (sc *scorer) task(t *items.Task) ItemScore {
	it := ItemScore{Item: t.ID, Kind: KindTask, File: t.File}
	if len(t.Scope.Paths) == 0 {
		add(&it, "CMP-10", t.File, t.Line("scope"), "no scope")
	}
	if len(t.Steps) == 0 {
		add(&it, "CMP-10", t.File, t.Line("steps"), "no steps")
	}
	if len(t.Acceptance) == 0 {
		add(&it, "CMP-10", t.File, t.Line("acceptance"), "no criteria")
	}
	tested := false
	for _, id := range t.Acceptance {
		if c := sc.s.Criteria[id]; c != nil && c.Verify.Method == "test" {
			tested = true
		}
	}
	if tested && len(t.Steps) > 0 && !testStep.MatchString(t.Steps[0].Text) {
		add(&it, "CMP-10", t.File, t.Line("steps"), "the first step is not a test step, yet a criterion is verified by test")
	}
	texts := map[string]string{"title": t.Title, "body": t.Body}
	for _, s := range t.Steps {
		texts["steps"] += s.Text + "\n"
	}
	for _, k := range []string{"title", "steps", "body"} {
		if p := Placeholder(texts[k]); p != "" {
			add(&it, "CMP-06", t.File, t.Line(k), "placeholder "+p+" in "+k)
		}
	}
	return it
}

func (sc *scorer) spec(sp *items.Spec) ItemScore {
	it := ItemScore{Item: sp.ID, Kind: KindSpec, File: sp.File}
	for _, sec := range sp.Sections {
		if strings.TrimSpace(sec.Text) == "" {
			add(&it, "CMP-06", sp.File, 0, "the section \""+sec.Title+"\" is empty")
		} else if p := Placeholder(sec.Text); p != "" {
			add(&it, "CMP-06", sp.File, 0, "placeholder "+p+" in \""+sec.Title+"\"")
		}
	}
	return it
}

// placeholders: TBD, TODO, FIXME, ???, an unresolved template token, or a value that is only "<…>".
var (
	placeholderWord = regexp.MustCompile(`\b(TBD|TODO|FIXME|XXX)\b|\?\?\?`)
	templateToken   = regexp.MustCompile(`\{\{\s*([^}]*?)\s*\}\}`)
	angleOnly       = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?<[^<>\n]{1,80}>\s*$`)
	angleValue      = regexp.MustCompile(`^\s*<[^<>]{1,80}>\s*$`)
)

// Placeholder returns the first placeholder in a text, or "".
func Placeholder(text string) string {
	if m := placeholderWord.FindString(text); m != "" {
		return m
	}
	for _, m := range templateToken.FindAllStringSubmatch(text, -1) {
		if !strings.HasPrefix(m[1], "param:") {
			return m[0]
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if angleValue.MatchString(line) || angleOnly.MatchString(line) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// joinedObligation finds "and" followed by a second obligation verb: "… shall log the event and shall notify …".
var joinedObligation = regexp.MustCompile(`(?i)\b(shall|must|should|will)\b[^.;]*\band\s+(?:\w+\s+){0,3}?(shall|must|should|will)\b`)

// DefaultAmbiguous is the default ambiguous-term list. Three terms count only without what makes them
// precise: "secure" without a control, "support" without an object and "handle" without an outcome.
var DefaultAmbiguous = []string{"fast", "quick", "slow", "easy", "simple", "user-friendly", "intuitive", "flexible",
	"robust", "efficient", "scalable", "appropriate", "adequate", "reasonable", "as needed", "if possible", "etc.",
	"and/or", "some", "several", "many", "few", "often", "usually", "normally", "minimal", "maximal", "state of the art"}

func ambiguous(extra []string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, t := range append(append([]string(nil), DefaultAmbiguous...), extra...) {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		q := regexp.QuoteMeta(t)
		end := `\b`
		if !isWordChar(t[len(t)-1]) {
			end = ``
		}
		out = append(out, regexp.MustCompile(`(?i)(^|[^\w-])(`+q+`)`+end))
	}
	// Precise forms escape: "secure by|with|using|against|via …", "support for|of <object>" or a direct object,
	// "handle … by|with|so that|returning".
	out = append(out,
		regexp.MustCompile(`(?i)(^|\W)(secure)\b(?:\s*[.,;:)]|\s*$|\s+(?:and|or|but)\b)`),
		regexp.MustCompile(`(?i)(^|\W)(support)\b(?:\s*[.,;:)]|\s*$|\s+(?:properly|well|correctly|gracefully|appropriately)\b)`),
		regexp.MustCompile(`(?i)(^|\W)(handles?|handling)\b(?:\s+(?:it|them|this|errors?|failures?|exceptions?))?(?:\s*[.,;:)]|\s*$|\s+(?:properly|well|correctly|gracefully|appropriately)\b)`),
	)
	return out
}

func isWordChar(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func (sc *scorer) ambiguousIn(text string) []string {
	text = templateToken.ReplaceAllString(text, " ")
	seen := map[string]bool{}
	var out []string
	for _, re := range sc.amb {
		if m := re.FindStringSubmatch(text); m != nil {
			t := strings.ToLower(m[2])
			if !seen[t] {
				seen[t] = true
				out = append(out, "\""+t+"\"")
			}
		}
	}
	return out
}

var numberRE = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)

// literalFor returns the literal of a parameter's value when the text states it within three words of one of the
// words of the parameter's key ("at most 5 active sessions" for auth.max_active_sessions = 5), or "".
func literalFor(text string, p *items.Parameter) string {
	val := scalar(p.Value)
	if val == "" {
		return ""
	}
	for _, n := range numbersNear(text, keyWords(p.Key)) {
		if n == val {
			return val
		}
	}
	return ""
}

func scalar(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

var genericKeyWords = map[string]bool{"max": true, "min": true, "maximum": true, "minimum": true, "limit": true,
	"count": true, "number": true, "size": true, "default": true, "value": true, "per": true, "total": true}

func keyWords(key string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(key), func(r rune) bool { return r == '.' || r == '_' || r == '-' }) {
		w = strings.TrimSuffix(w, "s")
		if len(w) >= 3 && !genericKeyWords[w] {
			out = append(out, w)
		}
	}
	return out
}
