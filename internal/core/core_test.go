package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/brand"
)

func TestAR_AC_12031_EachExitCodeBelongsToItsCategory(t *testing.T) {
	want := map[Category]int{CatOK: 0, CatBlocked: 1, CatUsage: 2, CatInvalid: 3, CatEnv: 4, CatHuman: 5,
		CatNetwork: 6, CatConflict: 7, CatCancel: 8, CatNotFound: 9, CatInternal: 10}
	for c, n := range want {
		if c.ExitCode() != n {
			t.Errorf("%s: exit %d, want %d", c, c.ExitCode(), n)
		}
	}
	if Category("bogus").ExitCode() != 10 {
		t.Error("an unknown category must map to the internal exit code")
	}
	cs := Categories()
	for i := 1; i < len(cs); i++ {
		if cs[i-1].ExitCode() >= cs[i].ExitCode() {
			t.Fatal("Categories is not in exit-code order")
		}
	}
}

func TestAR_AC_12041_EveryCatalogEntryHasWhatWhyDo(t *testing.T) {
	for _, p := range catalogProblems(Catalog()) {
		t.Error(p)
	}
}

// catalogProblems is the catalog lint: every entry needs a well-formed code, a valid category and the three
// parts What, Why and Do.
func catalogProblems(cat map[string]Msg) []string {
	var out []string
	for code, m := range cat {
		if !strings.HasPrefix(code, "AR-E") && !strings.HasPrefix(code, "AR-W") {
			out = append(out, code+": code must start with AR-E or AR-W")
		}
		if len(code) != 8 {
			out = append(out, code+": code must have four digits")
		}
		if strings.TrimSpace(m.What) == "" || strings.TrimSpace(m.Why) == "" || strings.TrimSpace(m.Do) == "" {
			out = append(out, code+": every entry needs What, Why and Do")
		}
		warning := strings.HasPrefix(code, "AR-W")
		switch {
		case warning && m.Category != CatOK:
			out = append(out, code+": a warning never changes the exit code, so its category is ok, not "+string(m.Category))
		case !warning && m.Category == CatOK, m.Category.ExitCode() == 10 && m.Category != CatInternal:
			out = append(out, code+": invalid category "+string(m.Category))
		}
	}
	return out
}

// TestTheCatalogLintTiesWarningsToCategoryOK: a warning (AR-W) has category ok, a refusal (AR-E) never has.
func TestTheCatalogLintTiesWarningsToCategoryOK(t *testing.T) {
	if p := catalogProblems(map[string]Msg{"AR-W0001": {Category: CatOK, What: "w", Why: "y", Do: "d"}}); len(p) != 0 {
		t.Fatalf("a warning with category ok was refused: %v", p)
	}
	for code, cat := range map[string]Category{"AR-W0001": CatBlocked, "AR-E0001": CatOK} {
		if p := catalogProblems(map[string]Msg{code: {Category: cat, What: "w", Why: "y", Do: "d"}}); len(p) != 1 {
			t.Errorf("%s with %s: %v", code, cat, p)
		}
	}
}

func TestAR_AC_00151_TheCatalogLintFailsForAnEntryWithoutTheThreeParts(t *testing.T) {
	good := Msg{Category: CatUsage, What: "w", Why: "y", Do: "d"}
	if p := catalogProblems(map[string]Msg{"AR-E9999": good}); len(p) != 0 {
		t.Fatalf("a complete entry was refused: %v", p)
	}
	for name, m := range map[string]Msg{
		"no what": {Category: CatUsage, Why: "y", Do: "d"},
		"no why":  {Category: CatUsage, What: "w", Do: "d"},
		"no do":   {Category: CatUsage, What: "w", Why: "y", Do: "  "},
	} {
		if p := catalogProblems(map[string]Msg{"AR-E9999": m}); len(p) != 1 || !strings.Contains(p[0], "What, Why and Do") {
			t.Errorf("%s: %v", name, p)
		}
	}
}

func TestMFillsPlaceholdersAndDetails(t *testing.T) {
	e := M("AR-E0002", "{arg}", "<task>", "{cmd}", "task done")
	if e.What != "missing argument <task>" || !strings.Contains(e.Do, "agentready task done --help") {
		t.Fatalf("unexpected texts: %+v", e)
	}
	if e.Details["arg"] != "<task>" || e.Category.ExitCode() != 2 {
		t.Fatalf("details or category wrong: %+v", e)
	}
	if u := M("AR-E0000"); u.Category != CatInternal {
		t.Fatal("an unknown code must be an internal error")
	}
}

func TestErrorWrapAsAndWith(t *testing.T) {
	base := errors.New("disk full")
	e := M("AR-E0106", "{path}", "x", "{reason}", "r").Wrap(base)
	if !errors.Is(e, base) {
		t.Fatal("Wrap must keep the cause")
	}
	wrapped := fmt.Errorf("context: %w", e)
	if got := As(wrapped); got.Code != "AR-E0106" {
		t.Fatalf("As lost the code: %v", got)
	}
	if As(nil) != nil || Internal(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	in := As(errors.New("boom"))
	if in.Category != CatInternal || !strings.Contains(in.Why, "boom") {
		t.Fatalf("plain errors become internal: %+v", in)
	}
	w := e.With("k", 1)
	if w.Details["k"] != 1 || e.Details["k"] != nil {
		t.Fatal("With must copy, not mutate")
	}
	if !strings.Contains(e.Error(), "AR-E0106") {
		t.Fatal("Error() must carry the code")
	}
}

func TestIdentifiers(t *testing.T) {
	if IDPrefix != brand.IDPrefix {
		t.Fatal("core.IDPrefix must equal brand.IDPrefix")
	}
	id, ok := ParseID("AR-FEAT-0021")
	if !ok || id.Kind != KindFEAT || id.N != 21 || id.String() != "AR-FEAT-0021" {
		t.Fatalf("parse: %+v %v", id, ok)
	}
	if FormatID(KindTASK, 123456) != "AR-TASK-123456" {
		t.Fatal("wide numbers keep their digits")
	}
	for _, bad := range []string{"AR-FOO-0001", "AR-FEAT-001", "AR-FEAT-0000", "ar-feat-0001", "AR-FEAT-0001x", ""} {
		if _, ok := ParseID(bad); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
	if !IsKind("AR-REQ-0001", KindREQ) || IsKind("AR-REQ-0001", KindNFR) || KindOf("x") != "" {
		t.Fatal("IsKind/KindOf")
	}
	got := IDsIn("see AR-REQ-0001 and AR-AC-0002, again AR-REQ-0001, not AR-ZZZ-0001")
	if strings.Join(got, ",") != "AR-REQ-0001,AR-AC-0002" {
		t.Fatalf("IDsIn: %v", got)
	}
	for _, k := range Kinds {
		if !KnownKind(k) {
			t.Fatal(k)
		}
	}
}

func TestClockAndTime(t *testing.T) {
	c := &FixedClock{T: time.Date(2026, 11, 11, 9, 15, 2, 123e6, time.UTC)}
	if FormatTime(c.Now()) != "2026-11-11T09:15:02.123Z" {
		t.Fatal(FormatTime(c.Now()))
	}
	c.Advance(time.Second)
	p, err := ParseTime(FormatTime(c.Now()))
	if err != nil || !p.Equal(c.Now()) {
		t.Fatal("round trip", err)
	}
	if _, err := ParseTime("2026-11-11T09:15:02+02:00"); err != nil {
		t.Fatal("RFC 3339 must parse")
	}
	h, err := RandomHex(SystemRandom{}, 8)
	if err != nil || len(h) != 16 {
		t.Fatal(h, err)
	}
	if (SystemClock{}).Now().Location() != time.UTC {
		t.Fatal("system clock must be UTC")
	}
}

func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		ok            bool
	}{
		{"**/*_test.go", "a_test.go", true}, {"**/*_test.go", "x/y/a_test.go", true}, {"**/*_test.go", "x/a.go", false},
		{"internal/auth/**", "internal/auth/a/b.go", true}, {"internal/auth/**", "internal/authz/b.go", false},
		{"docs/", "docs/a/b.md", true}, {"README.md", "README.md", true}, {"./src/*.ts", "src/a.ts", true},
		{"src/*.ts", "src/x/a.ts", false}, {"**", "anything/at/all", true}, {"a/**/b", "a/b", true}, {"[", "[", false},
	} {
		if got := GlobMatch(c.pattern, c.name); got != c.ok {
			t.Errorf("%q %q: %v", c.pattern, c.name, got)
		}
	}
	if !GlobAny([]string{"x", "docs/**"}, "docs/a.md") || GlobAny(nil, "a") {
		t.Fatal("GlobAny")
	}
}

func TestCountWritesTheRightForm(t *testing.T) {
	for _, c := range []struct {
		n    int
		noun string
		want string
	}{{0, "error", "0 errors"}, {1, "error", "1 error"}, {2, "entry", "2 entries"}, {3, "day", "3 days"}, {2, "match", "2 matches"}, {1, "entry", "1 entry"}} {
		if got := Count(c.n, c.noun); got != c.want {
			t.Errorf("Count(%d, %q) = %q, want %q", c.n, c.noun, got, c.want)
		}
	}
	if got := Count(2, "person", "people"); got != "2 people" {
		t.Errorf("irregular: %q", got)
	}
}
