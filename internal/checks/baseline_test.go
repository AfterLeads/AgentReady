package checks

import (
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

// TestAR_AC_01331_BaselineExceptionsAndFormats: findings are new unless an active exception covers them or the
// baseline holds them (each entry at most its count); an exception stops at the end of its day; every report format
// is well formed and names the new findings.
func TestAR_AC_01331_BaselineExceptionsAndFormats(t *testing.T) {
	big := Finding{Check: Files, Rule: "size", File: "assets/a.bin", Message: "too large"}
	tab := Finding{Check: Text, Rule: "trailing-space", File: "src/x.py", Line: 3, Message: "trailing space"}
	tab2 := Finding{Check: Text, Rule: "trailing-space", File: "src/x.py", Line: 9, Message: "trailing space"}
	env := Finding{Check: Files, Rule: "forbidden", File: "config/.env", Message: "a forbidden file"}
	found := []Finding{big, tab, tab2, env}

	b := Baseline{Version: 1, Entries: Entries([]Finding{tab})}
	if len(b.Entries) != 1 || b.Entries[0].Count != 1 {
		t.Fatalf("entries %+v", b.Entries)
	}
	if e := Entries([]Finding{tab, tab2, big}); len(e) != 2 || e[0].Check != Files || e[1].Count != 2 {
		t.Fatalf("entries are counted and sorted: %+v", e)
	}
	day := time.Date(2026, 12, 16, 23, 59, 0, 0, time.UTC)
	xs := []Exception{
		{Check: Files, Rule: "size", Paths: []string{"assets/**"}, Until: "2026-12-16", Reason: "moving to LFS"},
		{Check: Files, Paths: []string{"config/**"}, Until: "2026-12-15", Reason: "old"},
	}
	s := Apply(found, b, xs, day)
	if len(s.Excepted) != 1 || s.Excepted[0] != big || len(s.Known) != 1 || s.Known[0] != tab ||
		len(s.New) != 2 || s.New[0] != tab2 || s.New[1] != env || len(s.Expired) != 1 || s.Expired[0].Until != "2026-12-15" {
		t.Fatalf("sorted %+v", s)
	}
	if s := Apply(found, b, xs, day.Add(time.Hour)); len(s.Excepted) != 0 || len(s.Expired) != 2 {
		t.Fatalf("the next day: %+v", s)
	}
	if (Exception{Until: "soon"}).Active(day) {
		t.Fatal("a date that does not parse is active")
	}

	r := Report{Tool: "agentready", Version: "1.0.0", Checks: []string{Files, Text}, Files: 7, Sorted: s}
	if !strings.Contains(Summary(r), "2 new findings, 1 in the baseline, 1 excepted, 1 expired exception") {
		t.Errorf("summary %q", Summary(r))
	}
	if got := string(Render("text", r)); !strings.Contains(got, "src/x.py:9: trailing-space") || strings.Contains(got, "src/x.py:3") {
		t.Errorf("text %q", got)
	}
	var j map[string]any
	if err := json.Unmarshal(Render("json", r), &j); err != nil || len(j["new"].([]any)) != 2 {
		t.Errorf("json %v %v", j, err)
	}
	var sa struct {
		Version string `json:"version"`
		Runs    []struct {
			Results []struct {
				RuleID    string `json:"ruleId"`
				State     string `json:"baselineState"`
				Locations []struct {
					Physical struct {
						Artifact struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(Render("sarif", r), &sa); err != nil || sa.Version != "2.1.0" || len(sa.Runs) != 1 ||
		len(sa.Runs[0].Results) != 3 || sa.Runs[0].Results[0].RuleID != "text/trailing-space" ||
		sa.Runs[0].Results[1].Locations[0].Physical.Artifact.URI != "config/.env" || sa.Runs[0].Results[2].State != "unchanged" {
		t.Errorf("sarif %+v %v", sa, err)
	}
	var ju struct {
		Suites []struct {
			Name     string `xml:"name,attr"`
			Failures int    `xml:"failures,attr"`
		} `xml:"testsuite"`
	}
	if err := xml.Unmarshal(Render("junit", r), &ju); err != nil || len(ju.Suites) == 0 {
		t.Errorf("junit %+v %v\n%s", ju, err, Render("junit", r))
	}
	fails := 0
	for _, su := range ju.Suites {
		fails += su.Failures
	}
	if fails != 2 {
		t.Errorf("junit failures %d\n%s", fails, Render("junit", r))
	}
	if md := string(Render("markdown", r)); !strings.Contains(md, "config/.env") || !strings.Contains(md, "|") {
		t.Errorf("markdown %q", md)
	}
	clean := Report{Checks: []string{Files}, Files: 1, Sorted: Apply(nil, Baseline{}, nil, day)}
	if string(Render("text", clean)) != "" || !strings.Contains(string(Render("markdown", clean)), "0 new findings") {
		t.Errorf("a clean report: %q / %q", Render("text", clean), Render("markdown", clean))
	}
}
