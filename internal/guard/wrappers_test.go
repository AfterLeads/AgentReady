package guard

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestWrappersAreSeenThrough checks that each launcher form reaches the command it runs, so a rule about that
// command still applies.
func TestWrappersAreSeenThrough(t *testing.T) {
	cases := []struct {
		d          Dialect
		text, want string
	}{
		{POSIX, `env -i -u HOME FOO=1 rm -rf x`, "rm"},
		{POSIX, `env -S "rm -rf x"`, "rm"},
		{POSIX, `env --chdir /tmp rm x`, "rm"},
		{POSIX, `wsl -d Ubuntu -e rm -rf x`, "rm"},
		{POSIX, `wsl --cd /tmp -- rm x`, "rm"},
		{POSIX, `eval rm -rf x`, "rm"},
		{POSIX, `npx -p cowsay rm x`, "rm"},
		{POSIX, `pnpm dlx -p pkg rm x`, "rm"},
		{POSIX, `npm x rm x`, "rm"},
		{POSIX, `python3 -m pip install x`, "pip"},
		{POSIX, `xargs -n 1 rm`, "rm"},
		{POSIX, `busybox rm -rf x`, "rm"},
		{POSIX, `sh -ec "rm -rf x"`, "rm"},
		{POSIX, `find . -name '*.tmp' -exec rm {} \;`, "rm"},
		{Cmd, `cmd /c del x`, "del"},
		{POSIX, `pwsh -NoProfile -Command Remove-Item x`, "remove-item"},
		{POSIX, `pwsh -NoProfile Remove-Item x`, "remove-item"},
		{PowerShell, `Invoke-Expression "Remove-Item x"`, "remove-item"},
	}
	for _, c := range cases {
		segs, err := analyze(c.text, c.d, nil, 0)
		if err != nil {
			t.Errorf("%q: %v", c.text, err)
			continue
		}
		var progs []string
		for _, s := range segs {
			progs = append(progs, s.Program)
		}
		if !slices.Contains(progs, c.want) {
			t.Errorf("%q: programs %v lack %q", c.text, progs, c.want)
		}
	}
}

func TestInlineCodeAndAssignmentsAreRecorded(t *testing.T) {
	code := map[string]string{
		`python -c "import os"`:    "import os",
		`python -cprint`:           "print",
		`node --eval=1`:            "1",
		`deno eval "Deno.exit(1)"`: "Deno.exit(1)",
		`perl -E 'say 1'`:          "say 1",
	}
	for text, want := range code {
		segs, err := analyze(text, POSIX, nil, 0)
		if err != nil || len(segs) == 0 || segs[len(segs)-1].Code != want {
			t.Errorf("%q: %+v %v", text, segs, err)
		}
	}
	segs, err := analyze(`setx Path C:\x`, Cmd, nil, 0)
	if err != nil || len(segs) == 0 || !slices.Contains(segs[0].Env, "PATH") {
		t.Errorf("setx: %+v %v", segs, err)
	}
	segs, err = analyze(`pwsh -File script.ps1`, POSIX, nil, 0)
	if err != nil || len(segs) != 1 || segs[0].Program != "pwsh" {
		t.Errorf("pwsh -File: %+v %v", segs, err)
	}
}

func TestNestingTooDeepIsUnparsable(t *testing.T) {
	text := "rm x"
	for range maxDepth + 2 {
		text = "eval " + text
	}
	if _, err := analyze(text, POSIX, nil, 0); !errors.Is(err, errUnparsable) {
		t.Fatalf("deep nesting: %v", err)
	}
	if _, err := analyze(strings.Repeat("sh -c ", 1)+`"unterminated`, POSIX, nil, 0); err == nil {
		t.Fatal("an unterminated quote parsed")
	}
}
