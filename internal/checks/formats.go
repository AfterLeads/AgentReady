package checks

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"github.com/afterleads/agentready/internal/core"
	"sort"
	"strconv"
	"strings"
)

// Formats are the report formats Render writes.
var Formats = []string{"text", "json", "sarif", "junit", "markdown"}

// Report is one run of the checks, for rendering.
type Report struct {
	Tool    string   // the program name and version, for SARIF
	Checks  []string // the checks that ran
	Files   int      // files looked at
	Sorted  Sorted
	Version string
}

// Render writes r in format: text, json, sarif (2.1.0), junit (XML) or markdown.
func Render(format string, r Report) []byte {
	switch format {
	case "json":
		b, _ := json.MarshalIndent(map[string]any{"checks": r.Checks, "files": r.Files, "new": r.Sorted.New,
			"known": r.Sorted.Known, "excepted": r.Sorted.Excepted, "expired": r.Sorted.Expired}, "", "  ")
		return append(b, '\n')
	case "sarif":
		return sarif(r)
	case "junit":
		return junit(r)
	case "markdown":
		return markdown(r)
	}
	var b strings.Builder
	for _, f := range r.Sorted.New {
		b.WriteString(f.String() + "  [" + f.Check + "]\n")
	}
	return []byte(b.String())
}

// Summary is one line on a run: how many findings are new, known and excepted.
func Summary(r Report) string {
	s := core.Count(len(r.Checks), "check") + " over " + core.Count(r.Files, "file") + ": " + core.Count(len(r.Sorted.New), "new finding")
	if n := len(r.Sorted.Known); n > 0 {
		s += ", " + strconv.Itoa(n) + " in the baseline"
	}
	if n := len(r.Sorted.Excepted); n > 0 {
		s += ", " + strconv.Itoa(n) + " excepted"
	}
	if n := len(r.Sorted.Expired); n > 0 {
		s += ", " + core.Count(n, "expired exception")
	}
	return s
}

func ruleID(f Finding) string { return strings.TrimPrefix(f.Check, "builtin:") + "/" + f.Rule }

func sarif(r Report) []byte {
	type loc = map[string]any
	rules := map[string]bool{}
	var results []map[string]any
	add := func(f Finding, level, state string) {
		rules[ruleID(f)] = true
		region := loc{}
		if f.Line > 0 {
			region["startLine"] = f.Line
		}
		pl := loc{"artifactLocation": loc{"uri": f.File, "uriBaseId": "SRCROOT"}}
		if len(region) > 0 {
			pl["region"] = region
		}
		res := map[string]any{"ruleId": ruleID(f), "level": level, "message": loc{"text": f.Message},
			"locations": []any{loc{"physicalLocation": pl}}}
		if state != "" {
			res["baselineState"] = state
		}
		results = append(results, res)
	}
	for _, f := range r.Sorted.New {
		add(f, "error", "new")
	}
	for _, f := range r.Sorted.Known {
		add(f, "note", "unchanged")
	}
	ids := make([]string, 0, len(rules))
	for id := range rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var rs []any
	for _, id := range ids {
		rs = append(rs, loc{"id": id})
	}
	if results == nil {
		results = []map[string]any{}
	}
	if rs == nil {
		rs = []any{}
	}
	doc := loc{"version": "2.1.0", "$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"runs": []any{loc{"tool": loc{"driver": loc{"name": r.Tool, "version": r.Version, "rules": rs}}, "results": results}}}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return append(b, '\n')
}

func junit(r Report) []byte {
	type failure struct {
		Message string `xml:"message,attr"`
		Text    string `xml:",chardata"`
	}
	type testcase struct {
		Name      string   `xml:"name,attr"`
		ClassName string   `xml:"classname,attr"`
		Failure   *failure `xml:"failure,omitempty"`
	}
	type suite struct {
		Name     string     `xml:"name,attr"`
		Tests    int        `xml:"tests,attr"`
		Failures int        `xml:"failures,attr"`
		Cases    []testcase `xml:"testcase"`
	}
	type suites struct {
		XMLName xml.Name `xml:"testsuites"`
		Suites  []suite  `xml:"testsuite"`
	}
	by := map[string][]Finding{}
	for _, f := range r.Sorted.New {
		by[f.Check] = append(by[f.Check], f)
	}
	var out suites
	for _, c := range r.Checks {
		s := suite{Name: c}
		for _, f := range by[c] {
			s.Cases = append(s.Cases, testcase{Name: f.File + " " + f.Rule, ClassName: c, Failure: &failure{Message: f.Message, Text: f.String()}})
		}
		if len(s.Cases) == 0 {
			s.Cases = append(s.Cases, testcase{Name: "no new findings", ClassName: c})
		}
		s.Tests, s.Failures = len(s.Cases), len(by[c])
		out.Suites = append(out.Suites, s)
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	enc := xml.NewEncoder(&b)
	enc.Indent("", "  ")
	_ = enc.Encode(out)
	b.WriteString("\n")
	return b.Bytes()
}

func markdown(r Report) []byte {
	var b strings.Builder
	b.WriteString("## Repository checks\n\n" + Summary(r) + ".\n")
	if len(r.Sorted.New) == 0 {
		return []byte(b.String())
	}
	b.WriteString("\n| File | Rule | Problem |\n|---|---|---|\n")
	esc := strings.NewReplacer("|", `\|`, "\n", " ")
	for _, f := range r.Sorted.New {
		where := f.File
		if f.Line > 0 {
			where += ":" + strconv.Itoa(f.Line)
		}
		b.WriteString("| `" + esc.Replace(where) + "` | " + ruleID(f) + " | " + esc.Replace(f.Message) + " |\n")
	}
	return []byte(b.String())
}
