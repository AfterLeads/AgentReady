package speccheck

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
)

func good(id string) *items.Requirement {
	return &items.Requirement{ID: id, Kind: "functional", Title: "Sign in", Statement: "The system shall start a session when a user signs in.",
		Status: "approved", Source: items.Source{Type: "user"}, Meta: items.Meta{File: "specs/requirements/" + id + ".md"},
		Acceptance: []items.Criterion{{ID: id + "-AC", Text: "Given an account, when the user signs in, then a session row exists.",
			Verify: items.Verify{Method: "test", Level: "unit"}}}}
}

func set(reqs ...*items.Requirement) *items.Set {
	s := &items.Set{Requirements: map[string]*items.Requirement{}, Criteria: map[string]*items.CriterionRef{},
		Features: map[string]*items.Feature{}, Tasks: map[string]*items.Task{}, Specs: map[string]*items.Spec{}, Plans: map[string]*items.Plan{}}
	for _, r := range reqs {
		s.Requirements[r.ID] = r
		for _, c := range r.Acceptance {
			s.Criteria[c.ID] = &items.CriterionRef{Criterion: c, Requirement: r.ID}
		}
	}
	return s
}

func rules(it ItemScore) string {
	var out []string
	for _, d := range it.Defects {
		out = append(out, d.Rule)
	}
	return strings.Join(out, ",")
}

func byItem(r *Report, id string) ItemScore {
	for _, it := range r.Items {
		if it.Item == id {
			return it
		}
	}
	return ItemScore{Item: "missing " + id}
}

// Each defect class of the completeness score is found on its own fixture item and costs exactly its weight.
func TestAR_AC_03201_TheCompletenessScoreReflectsEachDefectClass(t *testing.T) {
	clean := good("R00")
	noAC := good("R01")
	noAC.Acceptance = nil
	unverified := good("R02")
	unverified.Acceptance[0].Verify = items.Verify{}
	vague := good("R03")
	vague.Statement = "The system shall be fast and user-friendly."
	compound := good("R04")
	compound.Statement = "The system shall log the event and shall notify the owner."
	undecidable := good("R05")
	undecidable.Acceptance[0].Text = "Signing in works as expected."
	placeholder := good("R06")
	placeholder.Statement = "The system shall TBD."
	noSource := good("R07")
	noSource.Source = items.Source{}
	nfr := good("R08")
	nfr.Kind, nfr.Metric = "nonfunctional", "p95 latency"
	literal := good("R09")
	literal.Statement = "The system shall allow at most 5 active sessions per user."
	s := set(clean, noAC, unverified, vague, compound, undecidable, placeholder, noSource, nfr, literal)
	s.Parameters = []*items.Parameter{{Key: "auth.max_active_sessions", Value: 5}}
	s.Features["F1"] = &items.Feature{ID: "F1", Plan: "P", Title: "Sign in"}
	s.Tasks["T1"] = &items.Task{ID: "T1", Plan: "P", Title: "Session", Acceptance: []string{"R00-AC"},
		Scope: items.TaskScope{Paths: []string{"internal/auth/**"}}, Steps: []items.Step{{ID: "S1", Text: "Write the session code."}, {ID: "S2", Text: "<implement>"}}}
	s.Specs["SP"] = &items.Spec{ID: "SP", Sections: []items.Section{{Title: "Context", Text: ""}}}

	rep := Score(s, Options{Min: 95})
	want := map[string]struct {
		rules string
		score int
	}{
		"R00": {"", 100}, "R00-AC": {"", 100},
		"R01":    {"CMP-01", 70},
		"R02-AC": {"CMP-02", 80},
		"R03":    {"CMP-03", 85},
		"R04":    {"CMP-04", 85},
		"R05-AC": {"CMP-05", 85},
		"R06":    {"CMP-06", 90},
		"R07":    {"CMP-07", 90},
		"R08":    {"CMP-08", 70},
		"R09":    {"CMP-11", 90},
		"F1":     {"CMP-09", 80},
		"T1":     {"CMP-10,CMP-06", 70},
		"SP":     {"CMP-06", 90},
	}
	for id, w := range want {
		it := byItem(rep, id)
		if rules(it) != w.rules || it.Score != w.score {
			t.Errorf("%s: rules %q score %d, want %q %d: %+v", id, rules(it), it.Score, w.rules, w.score, it.Defects)
		}
	}
	if f := byItem(rep, "F1"); !strings.Contains(f.Defects[0].Message, "no human test") || !strings.Contains(f.Defects[0].Message, "no scope") ||
		!strings.Contains(f.Defects[0].Message, "no criteria") {
		t.Errorf("a rule counts once and names every reason: %s", f.Defects[0].Message)
	}
	if m := byItem(rep, "R03").Defects[0].Message; !strings.Contains(m, `"fast"`) || !strings.Contains(m, `"user-friendly"`) {
		t.Errorf("the ambiguous terms are named: %s", m)
	}
	if m := byItem(rep, "R09").Defects[0].Message; !strings.Contains(m, "{{param:auth.max_active_sessions}}") {
		t.Errorf("the parameter to use is named: %s", m)
	}
	sum := 0
	for _, it := range rep.Items {
		sum += it.Score
	}
	if mean := float64(sum) / float64(len(rep.Items)); rep.Score > mean || rep.Score < mean-0.1 {
		t.Errorf("the plan score is the mean of the items: %v, %v", rep.Score, mean)
	}
	if rep.Pass || rep.Defects != 13 {
		t.Errorf("below the minimum with every defect counted: pass %v, %d defects, score %v", rep.Pass, rep.Defects, rep.Score)
	}
	if p := rep.Problems(); len(p) != rep.Defects || !strings.HasSuffix(p[0].Message, ")") {
		t.Errorf("problems list each defect with its weight: %v", p)
	}
	if Score(set(clean), Options{Min: 85}).Score != 100 {
		t.Error("a clean requirement scores 100")
	}
}

func TestTheScoreReadsPreciseFormsAndTheExtraTerms(t *testing.T) {
	for st, amb := range map[string]bool{
		"The system shall be secure.":                                   true,
		"The system shall store tokens secure against replay by nonce.": false,
		"The importer shall support CSV and JSON files.":                false,
		"The importer shall support.":                                   true,
		"The client shall handle errors gracefully.":                    true,
		"The client shall handle a timeout by retrying once.":           false,
		"The report shall list something per row.":                      false,
	} {
		r := good("R1")
		r.Statement = st
		got := strings.Contains(rules(byItem(Score(set(r), Options{}), "R1")), "CMP-03")
		if got != amb {
			t.Errorf("%q ambiguous: got %v want %v", st, got, amb)
		}
	}
	r := good("R1")
	r.Statement = "The system shall respond promptly."
	if !strings.Contains(rules(byItem(Score(set(r), Options{Terms: []string{"promptly"}}), "R1")), "CMP-03") {
		t.Error("planning.ambiguous_terms extends the list")
	}
}

func TestPlaceholders(t *testing.T) {
	for text, want := range map[string]string{"x TODO y": "TODO", "what ???": "???", "{{title}}": "{{title}}", "<implement>": "<implement>",
		"limit {{param:a.b}}": "", "a <b> c": "", "fine": ""} {
		if got := Placeholder(text); got != want {
			t.Errorf("%q: %q want %q", text, got, want)
		}
	}
}

// A statement with no normative keyword, or with two, is reported in both styles.
func TestAR_AC_03231_TheSyntaxLintFindsMissingAndDoubleKeywordsInBothStyles(t *testing.T) {
	none, two, one := good("R1"), good("R2"), good("R3")
	none.Statement = "The system starts a session on sign-in."
	two.Statement = "The system shall start a session and MUST NOT keep the password."
	sel := Select(set(none, two, one), nil)
	for _, style := range []string{StyleRFC2119, StyleEARS} {
		got := map[string]string{}
		for _, d := range Syntax(sel, style) {
			got[d.Item] += d.Rule
			if d.File == "" || d.Line == 0 {
				t.Errorf("%s: a finding has its place: %+v", style, d)
			}
		}
		if got["R1"] != "SYN-01" || !strings.HasPrefix(got["R2"], "SYN-02") || got["R3"] != "" {
			t.Errorf("%s: %v", style, got)
		}
	}
	ears := good("R4")
	ears.Statement = "If the token is expired the service MUST refuse the call."
	d := Syntax(Select(set(ears), nil), StyleEARS)
	if len(d) != 1 || d[0].Rule != "SYN-03" || !strings.Contains(d[0].Message, "EARS uses shall") || !strings.Contains(d[0].Message, "then") {
		t.Errorf("EARS asks for shall and the then of an If: %v", d)
	}
	if d := Syntax(Select(set(ears), nil), StyleRFC2119); len(d) != 0 {
		t.Errorf("one keyword is enough in RFC 2119 style: %v", d)
	}
	if kw := Keywords("The `MAY` flag is REQUIRED; the required field {{param:x.y}} SHALL NOT change.", StyleRFC2119); strings.Join(kw, ",") != "REQUIRED,SHALL NOT" {
		t.Errorf("code, parameters and lower-case adjectives do not count: %v", kw)
	}
}

// An undefined capitalised term and two conflicting glossary definitions are reported.
func TestAR_AC_03251_TheGlossaryLintFindsUndefinedTermsAndConflicts(t *testing.T) {
	r := good("R1")
	r.Statement = "When a Plan Reviewer approves, the Vault shall record the Revision. Sessions end at midnight."
	r.Acceptance[0].Text = "Given a Workspace, when it closes, then the Vault keeps it."
	s := set(r)
	s.Glossary = []*items.Term{
		{Term: "Vault", Definition: "The repository that holds the items.", Line: 1},
		{Term: "Revision", Definition: "A numbered manifest of a plan.", Aliases: []string{"rev"}, Line: 4},
		{Term: "vault", Definition: "The folder of item files.", Line: 7},
		{Term: "Rev", Definition: "A numbered manifest of a plan.", Line: 10},
	}
	d := Glossary(s, Select(s, nil))
	var conflict, dup, undefined []string
	for _, x := range d {
		switch {
		case x.Severity == items.Error:
			conflict = append(conflict, x.Message)
		case strings.Contains(x.Message, "defined twice"):
			dup = append(dup, x.Item)
		default:
			undefined = append(undefined, x.Message)
		}
		if x.Rule != "CNS-11" || x.File == "" || x.Line == 0 {
			t.Errorf("a finding has rule and place: %+v", x)
		}
	}
	if len(conflict) != 1 || !strings.Contains(conflict[0], `"vault"`) || !strings.Contains(conflict[0], "line 1") || !strings.Contains(conflict[0], "line 7") {
		t.Errorf("the conflict names both definitions: %v", conflict)
	}
	if strings.Join(dup, ",") != "Rev" {
		t.Errorf("a repeated identical definition is a warning: %v", dup)
	}
	all := strings.Join(undefined, "\n")
	if len(undefined) != 2 || !strings.Contains(all, `"Plan Reviewer"`) || !strings.Contains(all, `"Workspace"`) {
		t.Errorf("undefined capitalised terms, not sentence starts or defined terms: %v", undefined)
	}
}

// A requirement that states 3 active sessions while auth.max_active_sessions is 5 is flagged with both locations.
func TestAR_AC_03222_ALiteralThatContradictsAParameterIsFlaggedWithBothLocations(t *testing.T) {
	r := good("R1")
	r.Statement = "The system shall allow at most 3 active sessions per user within 10 minutes."
	r.Lines = map[string]int{"statement": 5}
	ok := good("R2")
	ok.Statement = "The system shall allow at most {{param:auth.max_active_sessions}} active sessions per user."
	same := good("R3")
	same.Statement = "The system shall allow 5 active sessions."
	s := set(r, ok, same)
	s.Parameters = []*items.Parameter{{Key: "auth.max_active_sessions", Value: 5, Line: 3}}
	var hits []items.Diag
	for _, d := range Consistency(s, Select(s, nil)) {
		if d.Rule == "CNS-03" {
			hits = append(hits, d)
		}
	}
	if len(hits) != 1 || hits[0].Item != "R1" || hits[0].Severity != items.Error || hits[0].File != "specs/requirements/R1.md" || hits[0].Line != 5 ||
		!strings.Contains(hits[0].Message, "states 3 where the parameter auth.max_active_sessions is 5 (specs/registers/parameters.yaml:3)") {
		t.Fatalf("one conflict with both places: %+v", hits)
	}
	if it := byItem(Score(s, Options{}), "R3"); rules(it) != "CMP-11" {
		t.Errorf("restating the value costs CMP-11: %+v", it)
	}
}

func TestNearDuplicatesAndCandidatesStayWithinAnArea(t *testing.T) {
	a, b, c := good("R1"), good("R2"), good("R3")
	a.Statement, b.Statement = "The system shall let a user sign in.", "The system shall let a user sign in now."
	c.Statement = b.Statement
	a.Area, b.Area, c.Area = "auth", "auth", "billing"
	a.Subject, b.Subject, c.Subject = []string{"Session"}, []string{"session", "limit"}, []string{"session"}
	s := set(a, b, c)
	got := map[string]string{}
	for _, d := range Consistency(s, Select(s, nil)) {
		got[d.Rule] += d.Item + ";"
	}
	if got["CNS-02"] != "R2;" || got["CNS-01"] != "R3;" || got["CNS-09"] != "R1 R2;" {
		t.Fatalf("%v", got)
	}
	if PairKey("R9", "R1") != "R1|R9" {
		t.Fatal("pairs are ordered")
	}
}
