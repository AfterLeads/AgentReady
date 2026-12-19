package arch

import (
	"go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// networkPackages are the standard packages that open connections or listeners. net/url and net/netip only parse.
var networkPackages = map[string]bool{"net": true, "net/http": true, "net/rpc": true, "net/smtp": true, "crypto/tls": true,
	"net/http/httptest": true, "net/http/pprof": true, "net/http/httputil": true, "net/http/cgi": true, "net/http/fcgi": true}

// neverLinked are network packages that no part of the binary may link at all.
var neverLinked = map[string]bool{"net/rpc": true, "net/smtp": true, "net/http/httptest": true, "net/http/pprof": true,
	"net/http/httputil": true, "net/http/cgi": true, "net/http/fcgi": true}

// networkImporters are the packages outside the standard library that may import a network package: the platform
// package, which holds the one local page server, and x/sys/windows, which imports net only for a few address
// types in its declarations.
var networkImporters = map[string]bool{
	"github.com/afterleads/agentready/internal/platform": true,
	"golang.org/x/sys/windows":                           true,
}

// localServeFile is the one source file that may use package net or net/http.
const localServeFile = "localserve.go"

// releaseTargets are the systems the binary is released for; the check runs for each, whatever system runs it.
var releaseTargets = []string{"linux", "darwin", "windows"}

// TestAR_AC_00111_TheBinaryLinksNoNetworkCode: outside the standard library, only the platform package imports a
// package that can open a connection or a listener, so only git subprocesses (push, a tag push) ever reach a remote
// and the one listener is the settings page that 'agentready ui' serves on 127.0.0.1 while a person runs it. No
// package that serves remote procedures, mail or debug pages is linked at all. The source check below pins down
// what the platform package does with the network packages.
func TestAR_AC_00111_TheBinaryLinksNoNetworkCode(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not available")
	}
	root := repoRoot(t)
	for _, goos := range releaseTargets {
		t.Run(goos, func(t *testing.T) {
			env := append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
			cmd := exec.Command(gobin, "list", "-deps", "-f", "{{.ImportPath}} {{.Standard}} {{join .Imports \" \"}}", "./cmd/agentready")
			cmd.Dir, cmd.Env = root, env
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list: %v", err)
			}
			var found []string
			linked := map[string]bool{}
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.Fields(line)
				if len(f) < 2 {
					continue
				}
				linked[f[0]] = true
				standard := f[1] == "true" || strings.HasPrefix(f[0], "vendor/")
				for _, imp := range f[2:] {
					if networkPackages[imp] && !standard && !networkImporters[f[0]] {
						found = append(found, f[0]+" imports "+imp)
					}
				}
			}
			for p := range neverLinked {
				if linked[p] {
					found = append(found, "the binary links "+p)
				}
			}
			if len(found) > 0 {
				sort.Strings(found)
				t.Fatalf("network code outside the platform package: %v", found)
			}
		})
	}
}

// allowedNetwork are the names of net and net/http that the local page server may use: listening on the loopback
// address and answering requests. Nothing that dials out (Dial, http.Client, http.Get, a Transport) is among them.
var allowedNetwork = map[string]map[string]bool{
	"net":      {"Listen": true, "Listener": true, "TCPAddr": true, "JoinHostPort": true},
	"net/http": {"Server": true, "HandlerFunc": true, "ResponseWriter": true, "Request": true, "Error": true},
}

// TestOnlyTheLocalPageServerUsesTheNetwork: in the product source only platform/localserve.go imports net or
// net/http, it uses only the names that listen and answer, and its one net.Listen listens on LoopbackHost.
func TestOnlyTheLocalPageServerUsesTheNetwork(t *testing.T) {
	listens := 0
	for pkg, files := range packages(t, repoRoot(t)) {
		for name, f := range files {
			names := map[string]string{} // local name -> network package
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if !networkPackages[path] {
					continue
				}
				if pkg != "platform" || filepath.Base(name) != localServeFile {
					t.Errorf("%s (%s) imports %s; only platform/%s may", pkg, filepath.Base(name), path, localServeFile)
					continue
				}
				if allowedNetwork[path] == nil {
					t.Errorf("platform/%s imports %s", localServeFile, path)
					continue
				}
				local := filepath.Base(path)
				if imp.Name != nil {
					local = imp.Name.Name
				}
				names[local] = path
			}
			if len(names) == 0 {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					id, ok := x.X.(*ast.Ident)
					if !ok {
						return true
					}
					path, ok := names[id.Name]
					if !ok {
						return true
					}
					name := x.Sel.Name
					if !allowedNetwork[path][name] && (path != "net/http" || !strings.HasPrefix(name, "Status")) {
						t.Errorf("platform/%s uses %s.%s, which the local page server does not need", localServeFile, path, name)
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					id, ok := sel.X.(*ast.Ident)
					if !ok || names[id.Name] != "net" || sel.Sel.Name != "Listen" {
						return true
					}
					listens++
					if len(x.Args) != 2 || !isTCP(x.Args[0]) || !mentions(x.Args[1], "LoopbackHost") {
						t.Errorf("platform/%s: net.Listen must listen on tcp at LoopbackHost", localServeFile)
					}
				}
				return true
			})
		}
	}
	if listens != 1 {
		t.Errorf("the product source calls net.Listen %d times; the local page server is the one listener", listens)
	}
}

func isTCP(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Kind == token.STRING && lit.Value == `"tcp"`
}

func mentions(e ast.Expr, ident string) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == ident {
			found = true
		}
		return !found
	})
	return found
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
