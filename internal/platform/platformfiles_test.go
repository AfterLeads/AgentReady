package platform

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

// AR-AC-00083: the platform is chosen when the binary is built. No file of the package that is built
// on every platform compares the operating system at run time, and the files for one platform alone
// are built there alone — so a statement that cannot run on a platform is not held against its
// coverage. (A test may branch on the platform.)
func TestAR_AC_00083_ThePlatformIsChosenWhenTheBinaryIsBuilt(t *testing.T) {
	pkg, err := build.Default.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	onWindows := build.Default.GOOS == "windows"
	for _, f := range pkg.GoFiles { // the package's own files; a test may branch on the platform
		file, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			cmp, ok := n.(*ast.BinaryExpr)
			if !ok || (cmp.Op != token.EQL && cmp.Op != token.NEQ) {
				return true
			}
			for _, side := range []ast.Expr{cmp.X, cmp.Y} {
				if isRuntimeGOOS(side) {
					t.Errorf("%s: the operating system is compared at run time; code for one platform alone belongs in a file built only there", f)
				}
			}
			return true
		})
	}
	built := make(map[string]bool)
	for _, f := range append(append([]string{}, pkg.GoFiles...), pkg.TestGoFiles...) {
		built[f] = true
	}
	for _, f := range []string{"proc_windows.go", "rename_windows.go", "rename_windows_test.go"} {
		if built[f] != onWindows {
			t.Errorf("%s is built on %s: %t", f, build.Default.GOOS, built[f])
		}
	}
	for _, f := range []string{"proc_other.go", "rename_other.go"} {
		if built[f] == onWindows {
			t.Errorf("%s is built on %s: %t", f, build.Default.GOOS, built[f])
		}
	}
	for _, f := range []string{"write.go", "proc.go"} {
		if !built[f] {
			t.Errorf("%s must be built on every platform; on %s it is not", f, build.Default.GOOS)
		}
	}
}

func isRuntimeGOOS(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "runtime" && sel.Sel.Name == "GOOS"
}

// A file name without a directory is written in the working directory.
func TestAtomicWriteAcceptsAFileNameWithoutADirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := AtomicWrite("state.json", []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(".", "state.json"))
	if err != nil || string(data) != "{}\n" {
		t.Fatalf("the file must hold what was written, %q %v", data, err)
	}
}
