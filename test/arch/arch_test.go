// Package arch enforces the package boundaries of docs/architecture.md: a package imports only packages of lower
// layers (plus the named same-layer exceptions), only platform touches the operating system, only cli writes to the
// standard streams, and there is no panic outside the allowed places.
package arch

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/afterleads/agentready"

// layers is the boundary table. A package may import any package of a lower layer and the same-layer packages in
// sameLayer.
var layers = map[string]int{
	"brand": 0, "core": 0, "platform": 0,
	"vault": 1, "gitx": 1, "config": 1, "eventlog": 1, "items": 1, "deps": 1, "checks": 1, "toml": 1,
	"state": 2, "verify": 2, "memory": 2, "detect": 2, "speccheck": 2, "trace": 2,
	"plan": 3, "session": 3, "review": 3, "approval": 3, "request": 3, "guard": 3, "report": 3, "lazy": 3,
	"hooks": 4, "agenthook": 4, "adapter": 4, "chatcmd": 1,
	"engine": 4,
	"cli":    5, "ui": 4,
	"testkit": 6, // test support: imported by tests only (a non-test import from a lower layer fails this test)
}

var sameLayer = map[string][]string{
	"vault":   {"gitx"},
	"trace":   {"state"},
	"request": {"approval"},
	"report":  {"plan"},
	"engine":  {"hooks", "agenthook", "adapter", "ui"},
	"hooks":   {"agenthook"},
}

// osOnly lists imports that only platform may use.
var osOnly = map[string]bool{"os/exec": true, "syscall": true, "golang.org/x/term": true, "golang.org/x/sys/unix": true,
	"golang.org/x/sys/windows": true, "net": true, "net/http": true}

func TestPackageBoundaries(t *testing.T) {
	for _, p := range boundaryProblems(packages(t, repoRoot(t))) {
		t.Error(p)
	}
}

// boundaryProblems lists every import that breaks the boundary table.
func boundaryProblems(pkgs map[string]map[string]*ast.File) []string {
	var problems []string
	for pkg, files := range pkgs {
		top := strings.Split(pkg, "/")[0]
		layer, known := layers[top]
		if !known {
			problems = append(problems, fmt.Sprintf("package internal/%s is not in the boundary table (test/arch/arch_test.go)", pkg))
			continue
		}
		for _, f := range files {
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if osOnly[path] && top != "platform" {
					problems = append(problems, fmt.Sprintf("internal/%s imports %s; only platform may", pkg, path))
				}
				if !strings.HasPrefix(path, module+"/internal/") {
					continue
				}
				dep := strings.Split(strings.TrimPrefix(path, module+"/internal/"), "/")[0]
				if dep == top {
					continue
				}
				dl, ok := layers[dep]
				if !ok {
					problems = append(problems, fmt.Sprintf("internal/%s imports unknown package %s", pkg, dep))
					continue
				}
				if dl < layer || contains(sameLayer[top], dep) {
					continue
				}
				problems = append(problems, fmt.Sprintf("internal/%s (layer %d) must not import internal/%s (layer %d)", pkg, layer, dep, dl))
			}
		}
	}
	return problems
}

func TestOnlyCLIWritesStandardStreams(t *testing.T) {
	root := repoRoot(t)
	for pkg, files := range packages(t, root) {
		top := strings.Split(pkg, "/")[0]
		if top == "cli" || top == "platform" {
			continue
		}
		for name, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				if id.Name == "os" && (sel.Sel.Name == "Stdout" || sel.Sel.Name == "Stderr" || sel.Sel.Name == "Exit") {
					t.Errorf("%s uses os.%s; only cli writes to the standard streams", name, sel.Sel.Name)
				}
				if id.Name == "fmt" && (sel.Sel.Name == "Print" || sel.Sel.Name == "Println" || sel.Sel.Name == "Printf") {
					t.Errorf("%s uses fmt.%s; only cli writes to the standard streams", name, sel.Sel.Name)
				}
				if id.Name == "time" && sel.Sel.Name == "Now" && top != "core" && top != "platform" {
					t.Errorf("%s reads the clock directly; use core.Clock", name)
				}
				return true
			})
		}
	}
}

func TestNoPanicOutsideInvariants(t *testing.T) {
	for _, p := range panicProblems(packages(t, repoRoot(t))) {
		t.Error(p)
	}
}

// panicProblems lists every panic call that is not marked as an invariant on its line.
func panicProblems(pkgs map[string]map[string]*ast.File) []string {
	var problems []string
	for pkg, files := range pkgs {
		for name, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
					src, _ := os.ReadFile(name)
					if !strings.Contains(lineOf(src, f, call), "invariant:") {
						problems = append(problems, fmt.Sprintf("%s (package %s): panic without an 'invariant:' comment", name, pkg))
					}
				}
				return true
			})
		}
	}
	return problems
}

func lineOf(src []byte, f *ast.File, n ast.Node) string {
	off := int(n.Pos()) - int(f.FileStart)
	if off < 0 || off >= len(src) {
		return ""
	}
	end := off
	for end < len(src) && src[end] != '\n' {
		end++
	}
	return string(src[off:end])
}

func packages(t *testing.T, root string) map[string]map[string]*ast.File {
	t.Helper()
	out := map[string]map[string]*ast.File{}
	base := filepath.Join(root, "internal")
	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(base, filepath.Dir(p))
		pkg := filepath.ToSlash(rel)
		full, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if out[pkg] == nil {
			out[pkg] = map[string]*ast.File{}
		}
		out[pkg][p] = full
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no packages found")
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
