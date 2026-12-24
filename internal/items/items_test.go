package items

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// fixture copies testdata/clean into a temporary vault directory and applies the given file changes ("" deletes).
func fixture(t *testing.T, changes map[string]string) string {
	t.Helper()
	dst := t.TempDir()
	src := filepath.Join("testdata", "clean")
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return write(filepath.Join(dst, rel), b)
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range changes {
		p := filepath.Join(dst, filepath.FromSlash(rel))
		if content == "" {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := write(p, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func write(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

func lint(t *testing.T, dir string, o Options) []Diag {
	t.Helper()
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Check(s, o)
}

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "clean", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// expect asserts that a diagnostic with the rule exists whose message contains every fragment.
func expect(t *testing.T, d []Diag, rule string, fragments ...string) Diag {
	t.Helper()
next:
	for _, x := range d {
		if x.Rule != rule {
			continue
		}
		for _, f := range fragments {
			if !strings.Contains(x.Message+" "+x.Item+" "+x.File, f) {
				continue next
			}
		}
		return x
	}
	t.Fatalf("no %s diagnostic with %q in:\n%s", rule, fragments, dump(d))
	return Diag{}
}

func dump(d []Diag) string {
	var b strings.Builder
	for _, x := range d {
		b.WriteString(x.Rule + " " + x.File + ":" + itoa(x.Line) + " " + x.Item + " " + x.Message + "\n")
	}
	return b.String()
}

func TestCleanFixtureLintsClean(t *testing.T) {
	d := lint(t, fixture(t, nil), Options{Gates: []string{"build", "unit"}})
	if Errors(d) != 0 {
		t.Fatalf("expected a clean fixture:\n%s", dump(d))
	}
	s, _ := Load(fixture(t, nil))
	if len(s.Requirements) != 2 || len(s.Criteria) != 2 || len(s.Features) != 1 || len(s.Tasks) != 1 || s.Features["AR-FEAT-0001"].Epic != "AR-EPIC-0001" {
		t.Fatalf("unexpected set: %d %d %d %d", len(s.Requirements), len(s.Criteria), len(s.Features), len(s.Tasks))
	}
}

func TestAR_AC_03011_RequirementSchemaWithFileAndLine(t *testing.T) {
	req := read(t, "specs/requirements/AR-REQ-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-REQ-0001.md": strings.Replace(req, "area: auth\n", "area: auth\ncolour: blue\n", 1),
	}), Options{})
	x := expect(t, d, "ITM-SCHEMA", "unknown key \"colour\"")
	if x.File != "specs/requirements/AR-REQ-0001.md" || x.Line != 9 {
		t.Fatalf("position %s:%d", x.File, x.Line)
	}
	d = lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-REQ-0001.md": strings.Replace(req, "statement:", "x_statement:", 1),
	}), Options{})
	expect(t, d, "ITM-REQUIRED", "statement")
}

func TestAR_AC_01102_FileFormatIsLinted(t *testing.T) {
	adr := read(t, "specs/decisions/AR-ADR-0001-session-store.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/decisions/AR-ADR-0001-session-store.md": "\uFEFF" + strings.ReplaceAll(strings.TrimSuffix(adr, "\n"), "\n", "\r\n"),
	}), Options{})
	expect(t, d, "FMT-01", "byte-order mark")
	expect(t, d, "FMT-01", "CRLF")
	expect(t, d, "FMT-01", "final newline")
}

func TestAR_AC_01092_HandWrittenIdentifierAndDuplicates(t *testing.T) {
	adr := read(t, "specs/decisions/AR-ADR-0001-session-store.md")
	dir := fixture(t, map[string]string{
		"specs/decisions/AR-ADR-0042-by-hand.md": strings.Replace(adr, "AR-ADR-0001", "AR-ADR-0042", 1),
	})
	if d := lint(t, dir, Options{}); Errors(d) != 0 {
		t.Fatalf("a well-formed unused identifier written by hand is accepted:\n%s", dump(d))
	}
	d := lint(t, fixture(t, map[string]string{
		"specs/decisions/AR-ADR-0001-copy.md": adr,
	}), Options{})
	expect(t, d, "ITM-DUP", "AR-ADR-0001 is already defined")
}

func TestAR_AC_03021_IdentifiersArePermanent(t *testing.T) {
	d := lint(t, fixture(t, map[string]string{"specs/decisions/AR-ADR-0001-session-store.md": ""}),
		Options{Known: map[string]string{"AR-ADR-0001": "specs/decisions/AR-ADR-0001-session-store.md"}})
	expect(t, d, "ITM-PERM", "AR-ADR-0001", "deprecated")
	req := read(t, "specs/requirements/AR-REQ-0001.md")
	d = lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-REQ-0001.md": strings.Replace(req, "status: approved", "status: deprecated", 1),
	}), Options{})
	expect(t, d, "REQ-DEPRECATED", "deprecated_reason")
}

func TestAR_AC_03031_CriteriaOfMustAndShouldRequirements(t *testing.T) {
	req := read(t, "specs/requirements/AR-REQ-0001.md")
	noAC := req[:strings.Index(req, "acceptance:")] + "links: {specs: [AR-SPEC-0001], decisions: [AR-ADR-0001]}\n---\n"
	d := lint(t, fixture(t, map[string]string{"specs/requirements/AR-REQ-0001.md": noAC}), Options{})
	expect(t, d, "REQ-AC", "must requirement needs at least one acceptance criterion")
	d = lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-REQ-0001.md": strings.Replace(req, ", verify: {method: test, level: integration}", "", 1),
	}), Options{})
	expect(t, d, "REQ-VERIFY", "AR-AC-0001")
	nfr := read(t, "specs/requirements/AR-NFR-0001.md")
	d = lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-NFR-0001.md": strings.Replace(nfr, "AR-AC-0002", "AR-AC-0001", 1),
	}), Options{})
	expect(t, d, "ITM-DUP", "AR-AC-0001")
}

func TestAR_AC_03081_NonFunctionalRequirementsAreMeasurable(t *testing.T) {
	nfr := read(t, "specs/requirements/AR-NFR-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-NFR-0001.md": strings.Replace(nfr, "measurement: \"load test with 100 virtual users for 5 minutes\"\n", "", 1),
	}), Options{})
	expect(t, d, "NFR-MEASURE", "measurement")
}

func TestAR_AC_03221_ParametersResolve(t *testing.T) {
	s, _ := Load(fixture(t, nil))
	out, unknown := s.ResolveParams(s.Requirements["AR-REQ-0001"].Statement)
	if !strings.Contains(out, "When a user with 5 active sessions") || len(unknown) != 0 {
		t.Fatalf("resolved %q unknown %v", out, unknown)
	}
	req := read(t, "specs/requirements/AR-REQ-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/requirements/AR-REQ-0001.md": strings.Replace(req, "auth.max_active_sessions", "auth.max_sessions", 1),
	}), Options{})
	expect(t, d, "PRM-UNKNOWN", "auth.max_sessions")
}

func TestAR_AC_03061_SpecificationSections(t *testing.T) {
	tpl, _, err := Template(t.TempDir(), nil, "spec-api.md")
	if err != nil {
		t.Fatal(err)
	}
	api := Render(tpl, map[string]string{"id": "AR-SPEC-0002", "title": Q("API")})
	for _, sec := range SpecSections["api"] {
		api = strings.Replace(api, "<"+strings.ToLower(sec)+">", "Filled in for "+sec+".", 1)
	}
	if d := lint(t, fixture(t, map[string]string{"specs/design/AR-SPEC-0002-api.md": api}), Options{}); Errors(d) != 0 {
		t.Fatalf("filled api specification:\n%s", dump(d))
	}
	noErrors := strings.Replace(api, "## Errors\n\nFilled in for Errors.\n", "", 1)
	d := lint(t, fixture(t, map[string]string{"specs/design/AR-SPEC-0002-api.md": noErrors}), Options{})
	expect(t, d, "SPC-SECTION", "'## Errors'")
	empty := strings.Replace(api, "Filled in for Examples.", "TBD", 1)
	d = lint(t, fixture(t, map[string]string{"specs/design/AR-SPEC-0002-api.md": empty}), Options{})
	expect(t, d, "SPC-SECTION", "'Examples' is empty")
}

func TestAR_AC_03091_03101_03111_ScaffoldsCarryTheRequiredSections(t *testing.T) {
	for _, typ := range []string{"data", "api", "ui"} {
		tpl, _, err := Template(t.TempDir(), nil, "spec-"+typ+".md")
		if err != nil {
			t.Fatal(err)
		}
		secs := Sections(tpl[strings.Index(tpl, "\n---\n")+5:])
		for _, want := range SpecSections[typ] {
			if _, ok := SectionByTitle(secs, want); !ok {
				t.Fatalf("%s template lacks %s", typ, want)
			}
		}
		// The unfilled scaffold is enforced: every section is still a placeholder.
		spec := Render(tpl, map[string]string{"id": "AR-SPEC-0009", "title": Q(typ)})
		d := lint(t, fixture(t, map[string]string{"specs/design/AR-SPEC-0009-x.md": spec}), Options{})
		if n := len(filter(d, "SPC-SECTION")); n != len(SpecSections[typ]) {
			t.Fatalf("%s: %d section diagnostics, want %d", typ, n, len(SpecSections[typ]))
		}
	}
}

func filter(d []Diag, rule string) []Diag {
	var out []Diag
	for _, x := range d {
		if x.Rule == rule {
			out = append(out, x)
		}
	}
	return out
}

func TestAR_AC_03241_ProjectOverrideTemplates(t *testing.T) {
	dir := t.TempDir()
	_, src, _ := Template(dir, []string{"cli"}, "spec-api.md")
	if src != "built-in cli/spec-api.md" {
		t.Fatalf("project type template: %s", src)
	}
	_, src, _ = Template(dir, []string{"website"}, "spec-api.md")
	if src != "built-in spec-api.md" {
		t.Fatalf("general template: %s", src)
	}
	if err := write(filepath.Join(dir, OverrideDir, "spec-api.md"), []byte("override\n")); err != nil {
		t.Fatal(err)
	}
	text, src, _ := Template(dir, []string{"cli"}, "spec-api.md")
	if text != "override\n" || src != OverrideDir+"/spec-api.md" {
		t.Fatalf("override: %q %s", text, src)
	}
}

func TestAR_AC_03071_ComponentRegistry(t *testing.T) {
	s, _ := Load(fixture(t, nil))
	if c := s.Components()["auth"]; c.Responsibility == "" || len(c.Paths) != 1 {
		t.Fatalf("registry %+v", c)
	}
	task := read(t, "plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md": strings.Replace(task, "components: [auth]", "components: [billing]", 1),
	}), Options{})
	expect(t, d, "CMP-UNKNOWN", "billing")
}

func TestAR_AC_03131_DecisionRecords(t *testing.T) {
	adr := read(t, "specs/decisions/AR-ADR-0001-session-store.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/decisions/AR-ADR-0001-session-store.md": strings.Replace(adr, "- In-memory store: lost on restart.", "We considered nothing else.", 1),
	}), Options{})
	expect(t, d, "ADR-ALT")
	second := strings.Replace(strings.Replace(adr, "AR-ADR-0001", "AR-ADR-0002", 1), "date: \"2026-12-01\"", "date: \"2026-12-02\"\nsupersedes: [AR-ADR-0001]", 1)
	d = lint(t, fixture(t, map[string]string{"specs/decisions/AR-ADR-0002-cache.md": second}), Options{})
	expect(t, d, "ADR-LINK", "does not name AR-ADR-0002 in superseded_by")
}

func TestAR_AC_03141_03161_Registers(t *testing.T) {
	d := lint(t, fixture(t, map[string]string{
		"specs/registers/assumptions.yaml": "- {id: AR-ASM-0001, text: \"Users sign in at most ten times a day\", status: open}\n",
		"specs/registers/risks.yaml":       "- {id: AR-RISK-0001, description: \"Session table grows\", category: technical, status: open}\n",
	}), Options{})
	expect(t, d, "ASM-BASIS", "AR-ASM-0001")
	expect(t, d, "ASM-RISK", "AR-ASM-0001")
	expect(t, d, "RSK-FIELDS", "likelihood")
	expect(t, d, "RSK-FIELDS", "impact")
	expect(t, d, "RSK-FIELDS", "mitigation")
}

func TestAR_AC_02011_Hierarchy(t *testing.T) {
	task := read(t, "plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md")
	feat := read(t, "plans/AR-PLAN-0001-core/features/AR-FEAT-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md":    strings.Replace(task, "feature: AR-FEAT-0001\n", "", 1),
		"plans/AR-PLAN-0001-core/features/AR-FEAT-0002.md": strings.Replace(feat, "AR-FEAT-0001", "AR-FEAT-0002", 1),
	}), Options{})
	expect(t, d, "ITM-REQUIRED", "feature", "AR-TASK-0001")
	expect(t, d, "PLN-HIERARCHY", "AR-FEAT-0002 is not listed under any epic")
	expect(t, d, "FEA-BRANCH", "exactly one branch")
}

func TestAR_AC_02151_FeatureFields(t *testing.T) {
	feat := read(t, "plans/AR-PLAN-0001-core/features/AR-FEAT-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"plans/AR-PLAN-0001-core/features/AR-FEAT-0001.md": strings.Replace(strings.Replace(feat, "risk: medium\n", "", 1),
			`{none: "covered by the integration test"}`, `{none: ""}`, 1),
	}), Options{})
	expect(t, d, "ITM-REQUIRED", "risk")
	expect(t, d, "FEA-HUMAN", "reason")
}

func TestAR_AC_02161_TaskFields(t *testing.T) {
	bare := "---\nid: AR-TASK-0001\nfeature: AR-FEAT-0001\ntitle: Bare\n---\n"
	d := lint(t, fixture(t, map[string]string{"plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md": bare}), Options{})
	for _, f := range []string{"scope.paths", "steps", "acceptance", "gates"} {
		expect(t, d, "ITM-REQUIRED", f)
	}
	task := read(t, "plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md")
	d = lint(t, fixture(t, map[string]string{"plans/AR-PLAN-0001-core/tasks/AR-TASK-0001.md": task}), Options{Gates: []string{"build"}})
	expect(t, d, "TSK-GATE", "unit")
}

func TestSplitAndSections(t *testing.T) {
	front, line, body, ok := Split([]byte("---\nid: x\n---\n## A\n\ntext\n```\n## not a heading\n```\n## B\n"))
	if !ok || line != 2 || string(front) != "id: x\n" {
		t.Fatalf("split %q %d %v", front, line, ok)
	}
	secs := Sections(body)
	if len(secs) != 2 || secs[0].Title != "A" || !strings.Contains(secs[0].Text, "## not a heading") || secs[1].Text != "" {
		t.Fatalf("sections %+v", secs)
	}
	if !Placeholder("<describe>") || !Placeholder(" TBD ") || Placeholder("Real text <with> brackets") {
		t.Fatal("placeholder detection")
	}
	if Slug("Inputs and outputs!") != "inputs-and-outputs" {
		t.Fatal(Slug("Inputs and outputs!"))
	}
}

// Q writes text as a YAML double-quoted scalar that reads back unchanged, and keeps <, > and & readable in the file.
func TestQKeepsAngleBracketsReadable(t *testing.T) {
	for _, in := range []string{"<the system shall …>", "a < b && c > d", "say \"hi\"\nthen\tgo", "back\\slash", ""} {
		q := Q(in)
		if strings.Contains(q, `\u003c`) || strings.Contains(q, `\u0026`) {
			t.Errorf("%q written as %s", in, q)
		}
		var out string
		if err := yaml.Unmarshal([]byte(q), &out); err != nil || out != in {
			t.Errorf("%q reads back as %q (%v)", in, out, err)
		}
	}
}

// An item file in a subfolder, one named like an item with another extension, or a register with an unknown name is
// not read; lint says so instead of letting it vanish from every check. Other files, such as a diagram, are left
// alone.
func TestAnItemOutsideItsFolderIsReported(t *testing.T) {
	req := read(t, "specs/requirements/AR-REQ-0001.md")
	d := lint(t, fixture(t, map[string]string{
		"specs/requirements/auth/AR-REQ-0077-sign-out.md": strings.ReplaceAll(req, "AR-REQ-0001", "AR-REQ-0077"),
		"specs/requirements/AR-REQ-0078-notes.txt":        "notes\n",
		"specs/design/diagrams/flow.png":                  "png\n",
		"specs/design/.gitkeep":                           "\n",
		"specs/registers/risk.yaml":                       "[]\n",
	}), Options{})
	var got []string
	for _, x := range d {
		if x.Rule == "ITM-FILE" {
			if x.Severity != Warn {
				t.Errorf("%s is %s", x.File, x.Severity)
			}
			got = append(got, x.File)
		}
	}
	if strings.Join(got, " ") != "specs/registers/risk.yaml specs/requirements/AR-REQ-0078-notes.txt specs/requirements/auth" {
		t.Fatalf("reported: %v\n%v", got, d)
	}
}
