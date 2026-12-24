package cli

import (
	"flag"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestLazyStepCommandsExist: every command a Lazy mode step names, which an agent session or the person runs as it
// stands, is a command of the engine with the flags it passes.
func TestLazyStepCommandsExist(t *testing.T) {
	lit := regexp.MustCompile(`"agentready (?:[^"\\]|\\.)*"`)
	n := 0
	for _, file := range []string{"lazyrun.go", "lazy.go", "lazyreport.go", "rescue.go", "mandate.go", "production.go", "interview.go", "matrix.go", "sealed.go"} {
		src, err := os.ReadFile("../engine/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range lit.FindAllString(string(src), -1) {
			s, err := strconv.Unquote(q)
			if err != nil {
				t.Fatalf("%s: %s: %v", file, q, err)
			}
			for _, one := range strings.Split(s, "&&") { // a step may chain a git command and an engine command
				words := strings.Fields(strings.TrimSpace(one))
				if len(words) < 2 || words[0] != "agentready" {
					continue
				}
				n++
				cmd, rest := lookup(words[1:])
				if cmd == nil {
					t.Errorf("%s: %q names no command", file, s)
					continue
				}
				fs := flag.NewFlagSet(cmd.Path, flag.ContinueOnError)
				if cmd.Flags != nil {
					cmd.Flags(fs, &Ctx{vals: map[string]any{}})
				}
				for _, w := range rest {
					if !strings.HasPrefix(w, "--") {
						continue
					}
					name, _, _ := strings.Cut(strings.TrimPrefix(w, "--"), "=")
					if fs.Lookup(name) == nil && name != "json" {
						t.Errorf("%s: %q: %s has no flag --%s", file, s, cmd.Path, name)
					}
				}
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d step commands found", n)
	}
}

// TestHelpListsEveryCommand: the overview of 'agentready help' lists every command that is not hidden.
func TestHelpListsEveryCommand(t *testing.T) {
	sandbox(t)
	code, out, errOut := runCLI(t, nil, "help")
	if code != 0 {
		t.Fatalf("help: %d %s", code, errOut)
	}
	for _, c := range Commands() {
		if c.Hidden {
			continue
		}
		if !strings.Contains(out, "\n  "+c.Path+" ") {
			t.Errorf("the help overview misses %q", c.Path)
		}
	}
}
