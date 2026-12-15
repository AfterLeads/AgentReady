package arch

import (
	"go/ast"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// networkPackages are the standard packages that open connections or listeners. net/url and net/netip only parse.
var networkPackages = map[string]bool{"net": true, "net/http": true, "net/rpc": true, "net/smtp": true, "crypto/tls": true,
	"net/http/httptest": true, "net/http/pprof": true}

// netOnlyFrom are the packages that may import net without the binary linking its network code: x/sys/windows
// imports net only for a few address types in its declarations. The check below makes sure that no code of net
// beyond its init functions ends up in the binary.
var netOnlyFrom = map[string]bool{"golang.org/x/sys/windows": true}

// releaseTargets are the systems the binary is released for; the check runs for each, whatever system runs it.
var releaseTargets = []string{"linux", "darwin", "windows"}

// TestAR_AC_00111_TheBinaryLinksNoNetworkCode: the agentready binary, with every dependency, links no package that can
// open a connection or a listener, so no command opens a listener and only git subprocesses (push, a tag push) ever
// reach a remote. On Windows, golang.org/x/sys/windows imports net for its type declarations; there the test builds
// the binary and reads its symbol table, and allows no code of net but its init functions.
func TestAR_AC_00111_TheBinaryLinksNoNetworkCode(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not available")
	}
	root := repoRoot(t)
	for _, goos := range releaseTargets {
		t.Run(goos, func(t *testing.T) {
			env := append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
			cmd := exec.Command(gobin, "list", "-deps", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./cmd/agentready")
			cmd.Dir, cmd.Env = root, env
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list: %v", err)
			}
			importers := map[string][]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.Fields(line)
				for _, imp := range f[1:] {
					importers[imp] = append(importers[imp], f[0])
				}
			}
			var found []string
			for p := range networkPackages {
				if len(importers[p]) == 0 {
					continue
				}
				if p == "net" && onlyFrom(importers[p], netOnlyFrom) {
					continue
				}
				found = append(found, p+" (imported by "+strings.Join(importers[p], ", ")+")")
			}
			if len(found) > 0 {
				sort.Strings(found)
				t.Fatalf("the binary links network packages: %v", found)
			}
			if len(importers["net"]) > 0 {
				if code := netCode(t, gobin, root, env, goos); len(code) > 0 {
					t.Fatalf("the binary links code of package net: %v", code)
				}
			}
		})
	}
}

func onlyFrom(pkgs []string, allowed map[string]bool) bool {
	for _, p := range pkgs {
		if !allowed[p] {
			return false
		}
	}
	return true
}

// netInit is a function of package net that only sets up its variables.
var netInit = regexp.MustCompile(`^net\.init(\.\d+)?$`)

// netCode builds the binary for goos and returns the functions of package net in it, other than its init functions.
func netCode(t *testing.T, gobin, root string, env []string, goos string) []string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agentready-"+goos)
	build := exec.Command(gobin, "build", "-trimpath", "-o", bin, "./cmd/agentready")
	build.Dir, build.Env = root, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	nm := exec.Command(gobin, "tool", "nm", bin)
	out, err := nm.Output()
	if err != nil {
		t.Fatalf("go tool nm: %v", err)
	}
	var code []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || (f[1] != "T" && f[1] != "t") {
			continue
		}
		name := f[len(f)-1]
		if strings.HasPrefix(name, "net.") && !netInit.MatchString(name) {
			code = append(code, name)
		}
	}
	if len(code) > 20 {
		code = append(code[:20], "…")
	}
	return code
}

// TestNoSourceCallsSocketsDirectly: no product source reaches the socket calls of syscall or x/sys, which would
// get around the import check above.
func TestNoSourceCallsSocketsDirectly(t *testing.T) {
	calls := map[string]bool{"Socket": true, "Listen": true, "Bind": true, "Connect": true, "Accept": true, "Accept4": true}
	for pkg, files := range packages(t, repoRoot(t)) {
		for name, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); ok && (x.Name == "syscall" || x.Name == "unix" || x.Name == "windows") && calls[sel.Sel.Name] {
					t.Errorf("%s (%s) calls %s.%s", pkg, filepath.Base(name), x.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}
