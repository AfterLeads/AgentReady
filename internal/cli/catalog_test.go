package cli

import (
	"strconv"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/core"
)

// entryText is one entry of the catalog — its code and its parts, as it stands under "messages:";
// a part left out of the map is left out of the entry.
func entryText(code string, parts map[string]string) string {
	var b strings.Builder
	b.WriteString("  - code: " + code + "\n")
	for _, key := range []string{"category", "what", "why", "do"} {
		if value, ok := parts[key]; ok {
			b.WriteString("    " + key + ": " + strconv.Quote(value) + "\n") // quoted, as a part may hold a colon
		}
	}
	return b.String()
}

// catalogOf is a catalog that holds these entries, in this order.
func catalogOf(entries ...string) string {
	return "messages:\n" + strings.Join(entries, "")
}

// catalogText is a catalog with one entry of code, written from its parts.
func catalogText(code string, parts map[string]string) string {
	return catalogOf(entryText(code, parts))
}

// defectEntry is a complete entry of the code of a defect; the catalog of a test holds it when a
// test asks the catalog to describe a failure that names no code.
func defectEntry() string {
	return entryText("AR-E0001", map[string]string{
		"category": "internal", "what": "A defect: {message}.", "why": "A cause.", "do": "Run `agentready version`.",
	})
}

// foldedText is a catalog whose parts are folded blocks, as the shipped catalog writes them.
func foldedText() string {
	return "messages:\n  - code: AR-E3001\n    category: invalid\n    what: >-\n      The vault cannot be used: {message}\n" +
		"    why: >-\n      A file is not in the form\n      the engine expects.\n    do: >-\n      Run `agentready init`.\n"
}

func completeParts() map[string]string {
	return map[string]string{
		"category": "usage",
		"what":     "The engine does not know this command.",
		"why":      "Its name is not one of the commands.",
		"do":       "Run `agentready --help` to see every command.",
	}
}

// AR-AC-00151: the lint of the message catalog fails for an entry without the three parts — each
// part on its own, also when a part is there with nothing in it — and passes the complete entry.
func TestAR_AC_00151_TheCatalogLintFailsForAnEntryWithoutTheThreeParts(t *testing.T) {
	if problems := lintCatalog([]byte(catalogText("AR-E2001", completeParts()))); len(problems) != 0 {
		t.Fatalf("a complete entry gives no problem, got %q", problems)
	}
	for _, part := range []string{"what", "why", "do"} {
		without := completeParts()
		delete(without, part)
		problems := lintCatalog([]byte(catalogText("AR-E2001", without)))
		if len(problems) != 1 || !strings.Contains(problems[0], "AR-E2001") || !strings.Contains(problems[0], part) {
			t.Errorf("an entry without %s gives one problem naming the entry and the part, got %q", part, problems)
		}
		empty := completeParts()
		empty[part] = ""
		if problems := lintCatalog([]byte(catalogText("AR-E2001", empty))); len(problems) != 1 || !strings.Contains(problems[0], part) {
			t.Errorf("an entry whose %s is empty gives one problem, got %q", part, problems)
		}
	}
	// A "what to do" without a command to copy is not the part the requirement asks for
	// (AR-REQ-1204): the lint says so, and the three parts are otherwise all there.
	nocommand := completeParts()
	nocommand["do"] = "Look at the list of commands and choose one."
	problems := lintCatalog([]byte(catalogText("AR-E2001", nocommand)))
	if len(problems) != 1 || !strings.Contains(problems[0], "command") {
		t.Errorf("a do part without a command to copy gives one problem, got %q", problems)
	}
	// A file that is not a catalog is a problem of the catalog, never an empty catalog that passes.
	for name, raw := range map[string]string{
		"empty":     "",
		"no entry":  "messages: []\n",
		"not yaml":  "messages: [",
		"no opener": "{braces: open",
	} {
		if problems := lintCatalog([]byte(raw)); len(problems) == 0 {
			t.Errorf("a %s catalog gives a problem", name)
		}
	}
}

// The lint proves what 02 §9 asks of the whole catalog: every code is well formed, unique and in
// order, its category is the one its first digit names, every brace is a placeholder, and every
// code the engine uses is in the catalog and every catalog code is used.
func TestCatalogLintChecksCodesCategoriesPlaceholdersAndUse(t *testing.T) {
	entry := func(code, category string) string {
		return entryText(code, map[string]string{
			"category": category, "what": "A failure.", "why": "A cause.", "do": "Run `agentready --help`.",
		})
	}
	one := func(code, category string) string { return catalogOf(entry(code, category)) }
	for name, raw := range map[string]string{
		"blocked":  one("AR-E1001", "blocked"),
		"usage":    one("AR-E2001", "usage"),
		"invalid":  one("AR-E3001", "invalid"),
		"internal": one("AR-E0001", "internal"),
		"folded":   foldedText(),
	} {
		if problems := lintCatalog([]byte(raw)); len(problems) != 0 {
			t.Errorf("%s: a well-formed entry gives no problem, got %q", name, problems)
		}
	}
	// The shipped catalog writes its parts as folded blocks, so that they may wrap and hold a
	// colon; such a part is read as one line.
	folded, problems := readCatalog([]byte(foldedText()))
	if len(problems) != 0 || folded["AR-E3001"].Why != "A file is not in the form the engine expects." ||
		folded["AR-E3001"].Todo != "Run `agentready init`." {
		t.Errorf("a folded part is read as one line, got %q and %q", problems, folded["AR-E3001"])
	}
	bad := map[string]struct{ raw, want string }{
		"short":       {one("AR-E201", "usage"), "four digits"},
		"prefix":      {one("AR-X2001", "usage"), "four digits"},
		"category":    {one("AR-E2001", "invalid"), "category"},
		"unknown":     {one("AR-E2001", "strange"), "category"},
		"duplicated":  {catalogOf(entry("AR-E2001", "usage"), entry("AR-E2001", "usage")), "twice"},
		"unsorted":    {catalogOf(entry("AR-E3001", "invalid"), entry("AR-E2001", "usage")), "order"},
		"brace open":  {strings.Replace(one("AR-E2001", "usage"), "A failure.", "A failure of {thing.", 1), "placeholder"},
		"brace bare":  {strings.Replace(one("AR-E2001", "usage"), "A failure.", "A failure of }.", 1), "placeholder"},
		"unknown key": {"messages: []\nextra: 1\n", "field"},
	}
	for name, tc := range bad {
		problems := lintCatalog([]byte(tc.raw))
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), tc.want) {
			t.Errorf("%s: the lint says %q, got %q", name, tc.want, problems)
		}
	}
	named := strings.Replace(one("AR-E2001", "usage"), "A failure.", "A failure of {thing}.", 1)
	if problems := lintCatalog([]byte(named)); len(problems) != 0 {
		t.Errorf("a named placeholder is well formed, got %q", problems)
	}
}

// The catalog the engine ships with is linted where it lies: the check of the development tool
// runs this over the embedded file and the engine's sources.
func TestTheShippedCatalogPassesItsLint(t *testing.T) {
	problems, err := LintCatalog()
	if err != nil {
		t.Fatalf("the lint reads the catalog and the sources: %v", err)
	}
	if len(problems) != 0 {
		t.Fatalf("the shipped catalog has problems:\n  - %s", strings.Join(problems, "\n  - "))
	}
}

// A failure is described from the catalog: the three parts are written from the details, the
// message of the operation is a detail every part can name, and a placeholder nothing fills stays
// visible — never a command with a hole in it.
func TestAFailureIsDescribedFromTheCatalog(t *testing.T) {
	cat, problems := readCatalog([]byte(catalogOf(defectEntry(), entryText("AR-E2001", map[string]string{
		"category": "usage",
		"what":     "The engine does not know the command {command} ({message}).",
		"why":      "A cause.",
		"do":       "Run `agentready session show {session}` for {count} of them.",
	}))))
	if len(problems) != 0 {
		t.Fatalf("the catalog reads, got %q", problems)
	}
	err := core.Fail(core.ExitUsage, "AR-E2001", "run a command", "unknown command",
		map[string]any{"command": "foo", "count": 3})
	cat.describe(err)
	if err.What != "The engine does not know the command foo (unknown command)." {
		t.Errorf("what is written from the details and the message, got %q", err.What)
	}
	if err.Why != "A cause." || err.Todo != "Run `agentready session show {session}` for 3 of them." {
		t.Errorf("why %q, do %q", err.Why, err.Todo)
	}
	// A failure that names no code of the catalog takes the one of its category.
	plain := core.Fail(core.ExitInternal, "", "run a command", "something broke", nil)
	cat.describe(plain)
	if plain.ID != codeInternal || plain.What != "A defect: something broke." || plain.Why != "A cause." {
		t.Errorf("a failure without a code is described with the code of its category, got %q %q %q %q",
			plain.ID, plain.What, plain.Why, plain.Todo)
	}
	// A failure of a category the catalog has no code for is a defect: it takes the code and the
	// exit code of one, and its own message is not lost.
	unnamed := core.Fail(core.ExitEnvironment, "", "run git", "git is missing", nil)
	cat.describe(unnamed)
	if unnamed.ID != codeInternal || unnamed.Code != core.ExitInternal ||
		unnamed.What != "A defect: the engine could not name this failure (run git: git is missing)." {
		t.Errorf("a failure of a category without a code is a defect, got %q %d %q", unnamed.ID, unnamed.Code, unnamed.What)
	}
	// A failure with a file location names the location in its message.
	located := core.Fail(core.ExitConfigInvalid, codeInvalid, "decode config.yaml", "unknown key", nil)
	located.File, located.Line, located.Col = "config.yaml", 7, 3
	cat2, _ := readCatalog([]byte(catalogOf(defectEntry(), entryText(codeInvalid, map[string]string{
		"category": "invalid", "what": "Not valid: {message}.", "why": "A cause.", "do": "Run `agentready --help`.",
	}))))
	cat2.describe(located)
	if located.What != "Not valid: config.yaml:7:3: decode config.yaml: unknown key." {
		t.Errorf("the message carries the location of a diagnostic, got %q", located.What)
	}
}
