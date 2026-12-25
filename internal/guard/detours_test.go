package guard_test

import (
	"bufio"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/guard"
)

// detourContext is the context testdata/detours.txt and testdata/ordinary.txt name.
func detourContext() *guard.Context {
	c := baseContext()
	c.Home, c.Temp = "/home/me", []string{"/tmp"}
	c.AdapterFiles = []string{".opencode/plugins/agentready.ts", ".claude/settings.local.json"}
	c.EngineFiles = []string{"", "/usr/local/bin/agentready"}
	return c
}

// eachCase calls f for every line of a case file: its line number, its dialect, the first words and the command.
func eachCase(t *testing.T, file string, words int, f func(line int, d guard.Dialect, want []string, cmd string)) {
	t.Helper()
	b, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	d, n := guard.POSIX, 0
	sc := bufio.NewScanner(b)
	for sc.Scan() {
		n++
		l := sc.Text()
		if h, ok := strings.CutPrefix(l, "## "); ok {
			d = guard.Dialect(h)
			continue
		}
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		var want []string
		for range words {
			w, rest, _ := strings.Cut(l, " ")
			want, l = append(want, w), strings.TrimLeft(rest, " ")
		}
		if d == guard.POSIX {
			l = strings.ReplaceAll(l, `\n`, "\n")
		}
		f(n, d, want, l)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
}

// TestDetours replays testdata/detours.txt: a command that another program runs, that a variable, a pattern or another
// name hides, or that an agent tool passes on, is judged as if it ran directly, and one the guard cannot read is asked
// about; the harmless neighbours of each pass.
func TestDetours(t *testing.T) {
	g := newGuard(t)
	stopped, asked, passed := 0, 0, 0
	eachCase(t, "testdata/detours.txt", 2, func(line int, dialect guard.Dialect, want []string, cmd string) {
		d := g.Decide(detourContext(), shell(cmd, dialect))
		rule := d.Rule
		if rule == "" {
			rule = "-"
		}
		if d.Decision != want[0] || rule != want[1] {
			t.Errorf("line %d (%s) %q: got %s %s (%s), want %s %s", line, dialect, cmd, d.Decision, rule, d.Reason, want[0], want[1])
		}
		switch want[0] {
		case guard.Deny:
			stopped++
		case guard.Ask:
			asked++
		default:
			passed++
		}
	})
	if stopped < 400 || asked < 60 || passed < 150 {
		t.Errorf("%d denied, %d asked, %d allowed: cases are missing", stopped, asked, passed)
	}
}

// TestOrdinaryCommandsAreLeftAlone replays testdata/ordinary.txt: everyday development work, none of it denied but a
// new dependency.
func TestOrdinaryCommandsAreLeftAlone(t *testing.T) {
	g := newGuard(t)
	n := 0
	eachCase(t, "testdata/ordinary.txt", 1, func(line int, dialect guard.Dialect, want []string, cmd string) {
		n++
		d := g.Decide(detourContext(), shell(cmd, dialect))
		if d.Decision != want[0] {
			t.Errorf("line %d (%s) %q: got %s (%s: %s), want %s", line, dialect, cmd, d.Decision, d.Rule, d.Reason, want[0])
		}
	})
	if n < 350 {
		t.Errorf("only %d ordinary commands", n)
	}
}

// instrumented reports whether the race detector or coverage counters are built in. They make the guard's loops over
// single bytes up to two hundred times slower, so the time such a run takes says nothing about the product.
func instrumented() bool {
	if testing.CoverMode() != "" {
		return true
	}
	info, ok := debug.ReadBuildInfo()
	return ok && slices.ContainsFunc(info.Settings, func(s debug.BuildSetting) bool { return s.Key == "-race" && s.Value == "true" })
}

// TestLongCommandsStayWithinTheBudget: long scripts, deep nesting and expansions that would multiply are decided well
// within a hook's time, and none of them runs into the guard's timeout. An instrumented run checks only that each is
// read to its end; the plain runs (the job with the oldest git, the export) hold it to the time.
func TestLongCommandsStayWithinTheBudget(t *testing.T) {
	g := newGuard(t)
	ctx, limit := detourContext(), 2*time.Second
	if instrumented() {
		limit = time.Minute
		ctx.Timeout = limit
	}
	py := strings.Repeat("import os\nfor x in ['a','b']:\n    p = os.path.join('src', x)\n    open(p, 'w').write('hello' + str(1))\n", 100)
	python := func(code string) string { return "python3 - <<'EOF'\n" + code + "\nEOF" }
	posix := map[string]string{
		"a script of 400 lines":  "python3 - <<'EOF'\n" + py + "EOF",
		"nested braces":          "echo " + strings.Repeat("{a,b}", 60),
		"nested calls":           "python3 -c '" + strings.Repeat("os.system(", 500) + "'",
		"open brackets":          "python3 -c 'subprocess.run(" + strings.Repeat("[", 5000) + "'",
		"a loop with values":     "for a in 1 2 3 4 5 6 7 8; do " + strings.Repeat("echo $a $(echo $a);", 200) + "done",
		"many variables":         strings.Repeat("x=1; echo $x; ", 400),
		"a long pattern":         "echo x > " + strings.Repeat("*a", 200) + "/" + strings.Repeat("*b/", 100) + "c",
		"one variable run often": python("import subprocess\ncmd = ['ls']\n" + strings.Repeat("subprocess.run(cmd)  # and a comment\n", 500)),
		"arguments used often":   "python3 -c '" + strings.Repeat("sys.argv[1:] ", 400) + "' " + strings.Repeat("aaaa ", 400),
		"names on one line":      python(strings.Repeat("a = ", 4000) + "1\nimport os\nos.system(a)"),
		"a long pipeline":        strings.Repeat("a | ", 4000) + "b",
		"groups in a pipeline":   strings.Repeat("{ a; } | ", 1000) + "b",
		"open parentheses":       strings.Repeat("(", 8000),
		"open sums":              "echo " + strings.Repeat("$((", 4000),
		"open substitutions":     "echo " + strings.Repeat("$(", 8000),
		"nested quotes":          "echo " + strings.Repeat(`"$(echo `, 8) + "1" + strings.Repeat(`)"`, 8),
		"continued lines":        "echo a" + strings.Repeat("\\\n", 8000) + "b",
		"many here-documents":    strings.Repeat("cat <<E\nx\nE\n", 1500),
		"open here-documents":    strings.Repeat("cat <<E ", 1500) + "\n" + strings.Repeat("x\n", 1500),
		"a long commit message":  "git commit -m \"$(cat <<'EOF'\n" + strings.Repeat("some text (with) 'quotes\n", 3000) + "EOF\n)\"",
		"exports":                strings.Repeat("export A=1; git status; ", 500),
		"many patterns":          "cat " + strings.Repeat("~/.s*/a* ", 1500),
		"many search terms":      "find . " + strings.Repeat("-name x -o ", 1500) + "-exec sed -i s/a/b/ {} +",
	}
	powershell := map[string]string{
		"comments":           strings.Repeat("<# #>", 20000) + "ls",
		"comments in a list": "echo $(" + strings.Repeat("<# #>", 20000) + "ls)",
		"a long list":        "git " + strings.Repeat("a,", 5000) + "b",
		"open strings":       "echo $(" + strings.Repeat("@'\nx\n", 2000),
	}
	for dialect, commands := range map[guard.Dialect]map[string]string{guard.POSIX: posix, guard.PowerShell: powershell} {
		for name, cmd := range commands {
			var d guard.Decision
			took := time.Hour
			for try := 0; try < 3 && took > limit/2; try++ { // a busy machine is not what this measures
				start := time.Now()
				d = g.Decide(ctx, shell(cmd, dialect))
				took = min(took, time.Since(start))
			}
			// Text that is never closed is denied as unreadable, at once; everything else is read.
			unread := strings.HasPrefix(d.Rule, "GR-FAIL") && (d.Rule != "GR-FAIL-PARSE" || !strings.HasPrefix(name, "open "))
			if took > limit || unread {
				t.Errorf("%s (%d bytes): %s after %s", name, len(cmd), d.Text(), took)
			}
		}
	}
}

// TestMakefileOnStandardInput: the recipes of a makefile given to "make -f -" run.
func TestMakefileOnStandardInput(t *testing.T) {
	g := newGuard(t)
	for cmd, want := range map[string]string{
		"make -f - <<'EOF'\nall:\n\t@rm -rf x\nEOF":       guard.Deny,
		"make -f - <<'EOF'\nall: ; git push --force\nEOF": guard.Deny,
		"make -f - <<'EOF'\nX := $(shell rm x)\nEOF":      guard.Deny,
		"make -f - <<'EOF'\nall:\n\t@echo $$HOME\nEOF":    guard.Allow,
		"cat Makefile.in | make -f - all":                 guard.Ask,
		"make -f build/Makefile all":                      guard.Allow,
	} {
		expect(t, cmd, g.Decide(detourContext(), shell(cmd, guard.POSIX)), want)
	}
}

// TestEngineFiles: a link to the engine's binary under another name is the engine, wherever the command names it from,
// and nothing writes over the binary. Without EngineFiles nothing changes.
func TestEngineFiles(t *testing.T) {
	g := newGuard(t)
	ctx := detourContext()
	ctx.Resolve = func(p string) string {
		if p == "/work/proj/tool" || p == "/work/proj/bin/tool" {
			return "/usr/local/bin/agentready" // a symbolic link
		}
		return p
	}
	for cmd, want := range map[string]string{
		"./tool ui":                          guard.Deny,
		"cd bin && ./tool ui":                guard.Deny,
		"./tool run -- rm x":                 guard.Deny,
		"./tool status":                      guard.Allow,
		"cp x /usr/local/bin/agentready":     guard.Deny,
		"cp ./tool y":                        guard.Deny,
		"echo x > /usr/local/bin/agentready": guard.Deny,
		"./other ui":                         guard.Allow,
	} {
		expect(t, cmd, g.Decide(ctx, shell(cmd, guard.POSIX)), want)
	}
	// The binary's path as Windows gives it, and a hard link the file system resolves to it.
	win := detourContext()
	win.Root, win.EngineFiles = "C:/work/proj", []string{`C:\Users\me\bin\agentready.exe`}
	win.Resolve = func(p string) string { return strings.Replace(p, "/tool.exe", "/agentready.exe", 1) }
	for cmd, want := range map[string]string{
		`C:\Users\me\bin\tool.exe ui`:          guard.Deny,
		`C:\Users\me\bin\tool.exe status`:      guard.Allow,
		`& "C:\Users\me\bin\tool.exe" lazy on`: guard.Deny,
	} {
		call := shell(cmd, guard.PowerShell)
		call.Cwd = "C:/work/proj"
		expect(t, cmd, g.Decide(win, call), want)
	}
	ctx.EngineFiles = nil
	expect(t, "without EngineFiles", g.Decide(ctx, shell("./tool ui", guard.POSIX)), guard.Allow)
	expect(t, "write call", g.Decide(detourContext(), write("/usr/local/bin/agentready")), guard.Deny)
}

// TestProtectedRefs: on a protected branch, pulling another branch into it, or renaming it, is a merge or a deletion.
func TestProtectedRefs(t *testing.T) {
	g := newGuard(t)
	for cmd, want := range map[string]string{
		"git pull . feat/x":       guard.Deny,
		"git pull origin feat/x":  guard.Deny,
		"git branch -m old":       guard.Deny,
		"git pull":                guard.Allow,
		"git pull origin main":    guard.Allow,
		"git pull --ff-only":      guard.Allow,
		"git fetch origin feat/x": guard.Allow,
	} {
		ctx := detourContext()
		ctx.Branch = "main"
		expect(t, cmd, g.Decide(ctx, shell(cmd, guard.POSIX)), want)
	}
}

// TestHiddenCommandsAreNoReads: while work is stopped, a program that runs something the guard cannot read is no read.
func TestHiddenCommandsAreNoReads(t *testing.T) {
	g := newGuard(t)
	ctx := detourContext()
	ctx.Stopped = true
	for cmd, want := range map[string]string{
		`awk -v c="$X" 'BEGIN{system(c)}'`:        guard.Deny,
		`awk 'BEGIN{system("make")}'`:             guard.Deny,
		`awk '{print $1}' f`:                      guard.Allow,
		"find . -name '*.go' -exec cat {} +":      guard.Allow,
		"find . -name '*.go' -exec gofmt -w {} +": guard.Deny,
	} {
		expect(t, cmd, g.Decide(ctx, shell(cmd, guard.POSIX)), want)
	}
}
