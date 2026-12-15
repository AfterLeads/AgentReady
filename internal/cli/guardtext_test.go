package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// commandRef matches "agentready <words>" as the guard's advice writes it.
var commandRef = regexp.MustCompile(`agentready ([a-z][a-z-]*(?: [a-z][a-z-]*){0,2})`)

// TestGuardAdviceNamesRealCommands: every command the guard and the agent hooks name as the way to do a denied action instead exists,
// so an agent that follows a denial's advice is never sent to a command that fails.
func TestGuardAdviceNamesRealCommands(t *testing.T) {
	texts := map[string][]string{}
	yaml, err := os.ReadFile(filepath.Join("..", "..", "assets", "rules", "guard.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	texts["assets/rules/guard.yaml"] = []string{string(yaml)}
	files, _ := filepath.Glob(filepath.Join("..", "guard", "*.go"))
	more, _ := filepath.Glob(filepath.Join("..", "agenthook", "*.go"))
	files = append(append(files, more...), filepath.Join("..", "engine", "agenthook.go"), filepath.Join("..", "engine", "adapters.go"))
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					texts[f] = append(texts[f], s)
				}
			}
			return true
		})
	}
	groups := map[string]bool{}
	for _, c := range Commands() {
		if head, _, ok := strings.Cut(c.Path, " "); ok {
			groups[head] = true
		}
	}
	seen := 0
	for where, list := range texts {
		for _, text := range list {
			for _, m := range commandRef.FindAllStringSubmatch(text, -1) {
				seen++
				words := strings.Fields(m[1])
				c, rest := lookup(words)
				switch {
				case c == nil:
					t.Errorf("%s: %q names no command", where, m[0])
				case groups[c.Path] && len(rest) > 0:
					t.Errorf("%s: %q names no subcommand of %q", where, m[0], c.Path)
				}
			}
		}
	}
	if seen < 20 {
		t.Fatalf("found only %d command references; the scan is broken", seen)
	}
}
