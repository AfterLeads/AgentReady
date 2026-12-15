package speccheck

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/items"
)

// NearDuplicate is the token-set similarity at or above which two requirements of one area are near-duplicates.
const NearDuplicate = 0.85

// Consistency runs the consistency rules CNS-01 to CNS-09 over the selected items. The graph rules look
// at every feature and task of the vault, so that a requirement another plan builds is not reported as unbuilt.
// Duplicates, parameter conflicts, foreign criteria and cited superseded decisions are errors; the rest are
// warnings, and CNS-09 lists the contradiction candidates the plan reviewer judges.
func Consistency(s *items.Set, sel Selection) []items.Diag {
	var out []items.Diag
	add := func(rule, sev, file string, line int, item, msg string) {
		out = append(out, items.Diag{Rule: rule, Severity: sev, File: file, Line: line, Item: item, Message: msg})
	}
	reqs := sel.Requirements

	// CNS-01 and CNS-02: duplicate and near-duplicate statements.
	seen := map[string]*items.Requirement{}
	for i, r := range reqs {
		n := normStatement(r.Statement)
		if n == "" {
			continue
		}
		if prev := seen[n]; prev != nil {
			add("CNS-01", items.Error, r.File, r.Line("statement"), r.ID, "duplicate of "+prev.ID+" ("+where(prev.File, prev.Line("statement"))+"): the statements are the same")
			continue
		}
		seen[n] = r
		for _, o := range reqs[:i] {
			if o.Area != r.Area || normStatement(o.Statement) == n {
				continue
			}
			if sim := similarity(o.Statement, r.Statement); sim >= NearDuplicate {
				add("CNS-02", items.Warn, r.File, r.Line("statement"), r.ID, "near-duplicate of "+o.ID+" ("+where(o.File, o.Line("statement"))+
					"): "+strconv.Itoa(int(sim*100))+"% of their words are shared; merge them or make the difference explicit")
			}
		}
	}

	// CNS-03: a literal near a parameter's key words that differs from the registered value.
	for _, r := range reqs {
		texts := []struct{ text, item string }{{r.Statement, r.ID}}
		for _, c := range r.Acceptance {
			texts = append(texts, struct{ text, item string }{c.Text, c.ID})
		}
		for _, t := range texts {
			for _, p := range s.Parameters {
				val := scalar(p.Value)
				if val == "" {
					continue
				}
				for _, n := range numbersNear(t.text, keyWords(p.Key)) {
					if n != val {
						add("CNS-03", items.Error, r.File, r.Line("statement"), t.item, "states "+n+" where the parameter "+p.Key+" is "+val+
							" ("+where(items.RegistersDir+"/"+items.ParametersFile, p.Line)+"); write {{param:"+p.Key+"}} or change the parameter")
						break
					}
				}
			}
		}
	}

	// The graph of the whole vault.
	critReq := map[string]string{}
	for id, c := range s.Criteria {
		critReq[id] = c.Requirement
	}
	inFeature, inTask := map[string]bool{}, map[string]bool{}
	taskCrit := map[string]map[string]bool{} // feature → criteria its tasks list
	for _, f := range s.Features {
		for _, r := range f.Requirements {
			inFeature[s.Resolve(r)] = true
		}
	}
	for _, t := range s.Tasks {
		for _, c := range t.Acceptance {
			c = s.Resolve(c)
			if r := critReq[c]; r != "" {
				inTask[r] = true
			}
			if taskCrit[t.Feature] == nil {
				taskCrit[t.Feature] = map[string]bool{}
			}
			taskCrit[t.Feature][c] = true
		}
	}

	// CNS-04: requirement without criterion, feature or task.
	for _, r := range reqs {
		var miss []string
		if len(r.Acceptance) == 0 {
			miss = append(miss, "criterion")
		}
		if !inFeature[r.ID] {
			miss = append(miss, "feature")
		}
		if !inTask[r.ID] {
			miss = append(miss, "task")
		}
		if len(miss) > 0 {
			add("CNS-04", items.Warn, r.File, r.Line("id"), r.ID, "no "+strings.Join(miss, ", no ")+" builds or checks this requirement")
		}
	}

	// CNS-05 and CNS-06: features and tasks without requirement, foreign and uncovered criteria.
	for _, f := range sel.Features {
		if len(f.Requirements) == 0 {
			add("CNS-05", items.Warn, f.File, f.Line("requirements"), f.ID, "the feature names no requirement")
		}
		own := map[string]bool{}
		for _, r := range f.Requirements {
			own[s.Resolve(r)] = true
		}
		for _, c := range f.Acceptance {
			c = s.Resolve(c)
			r := critReq[c]
			if r != "" && !own[r] {
				add("CNS-06", items.Error, f.File, f.Line("acceptance"), f.ID, c+" belongs to "+r+", which the feature does not name; add "+r+" to its requirements or move the criterion")
			}
			if !taskCrit[f.ID][c] {
				add("CNS-06", items.Warn, f.File, f.Line("acceptance"), f.ID, c+" is covered by no task of the feature")
			}
		}
	}
	for _, t := range sel.Tasks {
		ok := false
		for _, c := range t.Acceptance {
			if critReq[s.Resolve(c)] != "" {
				ok = true
			}
		}
		if !ok {
			add("CNS-05", items.Warn, t.File, t.Line("acceptance"), t.ID, "no criterion of the task belongs to a requirement")
		}
	}

	// CNS-07: superseded or rejected decisions still cited.
	cite := func(file string, line int, item, adr string) {
		if a := s.ADRs[s.Resolve(adr)]; a != nil && (a.Status == "superseded" || a.Status == "rejected") {
			next := ""
			if len(a.SupersededBy) > 0 {
				next = "; cite " + strings.Join(a.SupersededBy, ", ") + " instead"
			}
			add("CNS-07", items.Error, file, line, item, "cites "+a.ID+", which is "+a.Status+next)
		}
	}
	for _, r := range reqs {
		for _, d := range r.Links.Decisions {
			cite(r.File, r.Line("links"), r.ID, d)
		}
	}
	for _, t := range sel.Tasks {
		for _, d := range t.Cites {
			cite(t.File, t.Line("cites"), t.ID, d)
		}
	}

	// CNS-08: dependency on a deprecated requirement.
	for _, r := range reqs {
		for _, d := range r.DependsOn {
			if o := s.Requirements[s.Resolve(d)]; o != nil && o.Status == "deprecated" {
				add("CNS-08", items.Warn, r.File, r.Line("depends_on"), r.ID, "depends on "+o.ID+", which is deprecated")
			}
		}
	}

	// CNS-09: contradiction candidates.
	for _, p := range Candidates(sel) {
		a, b := s.Requirements[p[0]], s.Requirements[p[1]]
		add("CNS-09", items.Warn, b.File, b.Line("subject"), p[0]+" "+p[1], "contradiction candidate: "+p[0]+" and "+p[1]+" share the area \""+
			b.Area+"\" and the subject "+strings.Join(shared(a.Subject, b.Subject), ", ")+"; the plan reviewer judges whether they agree")
	}
	return out
}

// Candidates lists the requirement pairs that share an area and at least one subject tag, each pair
// in identifier order.
func Candidates(sel Selection) [][2]string {
	var out [][2]string
	reqs := append([]*items.Requirement(nil), sel.Requirements...)
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].ID < reqs[j].ID })
	for i, a := range reqs {
		for _, b := range reqs[i+1:] {
			if a.Area == b.Area && len(shared(a.Subject, b.Subject)) > 0 {
				out = append(out, [2]string{a.ID, b.ID})
			}
		}
	}
	return out
}

// PairKey writes a pair as "A|B" in identifier order.
func PairKey(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return a + "|" + b
}

func shared(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range a {
		in[strings.ToLower(strings.TrimSpace(x))] = true
	}
	var out []string
	for _, x := range b {
		if k := strings.ToLower(strings.TrimSpace(x)); k != "" && in[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func where(file string, line int) string {
	if line > 0 {
		return file + ":" + strconv.Itoa(line)
	}
	return file
}

var nonWord = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func normStatement(s string) string {
	s = templateToken.ReplaceAllStringFunc(s, func(m string) string { return strings.ReplaceAll(strings.ToLower(m), ".", "_") })
	return strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " "))
}

// similarity is the Jaccard index of the two statements' word sets.
func similarity(a, b string) float64 {
	sa, sb := wordSet(a), wordSet(b)
	if len(sa) == 0 || len(sb) == 0 {
		return 0
	}
	inter := 0
	for w := range sa {
		if sb[w] {
			inter++
		}
	}
	return float64(inter) / float64(len(sa)+len(sb)-inter)
}

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(normStatement(s)) {
		out[w] = true
	}
	return out
}

// numbersNear returns the numbers of a text that stand within three words of one of the given words.
func numbersNear(text string, words []string) []string {
	if len(words) == 0 {
		return nil
	}
	text = templateToken.ReplaceAllString(text, " ")
	toks := strings.Fields(strings.ToLower(regexp.MustCompile(`[^\p{L}\p{N}.]+`).ReplaceAllString(text, " ")))
	var out []string
	for i, t := range toks {
		t = strings.TrimRight(t, ".")
		if !numberRE.MatchString(t) || numberRE.FindString(t) != t {
			continue
		}
		for j := max(0, i-3); j <= min(len(toks)-1, i+3); j++ {
			if j != i && matchesWord(strings.TrimRight(toks[j], "."), words) {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

func matchesWord(tok string, words []string) bool {
	for _, w := range words {
		if tok == w || tok == w+"s" || tok == w+"es" {
			return true
		}
	}
	return false
}
