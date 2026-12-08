package platform

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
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
	fset := token.NewFileSet()
	for _, f := range pkg.GoFiles { // the package's own files; a test may branch on the platform
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range runtimeGOOSLines(file, fset) {
			t.Errorf("%s:%d: the operating system is read at run time; code for one platform alone belongs in a file built only there", f, line)
		}
	}
	built := make(map[string]bool)
	for _, f := range append(append([]string{}, pkg.GoFiles...), pkg.TestGoFiles...) {
		built[f] = true
	}
	for _, f := range []string{"proc_windows.go", "rename_windows.go", "rename_windows_test.go", "lockrecord_windows.go", "lockrecord_windows_test.go"} {
		if built[f] != onWindows {
			t.Errorf("%s is built on %s: %t", f, build.Default.GOOS, built[f])
		}
	}
	for _, f := range []string{"proc_other.go", "rename_other.go", "lockrecord_unix.go", "lockrecord_unix_test.go"} {
		if built[f] == onWindows {
			t.Errorf("%s is built on %s: %t", f, build.Default.GOOS, built[f])
		}
	}
	for _, f := range []string{"write.go", "proc.go", "lockrecord.go", "terminal.go"} {
		if !built[f] {
			t.Errorf("%s must be built on every platform; on %s it is not", f, build.Default.GOOS)
		}
	}
}

// runtimeGOOSLines returns the lines on which file refers to runtime.GOOS: through the import of
// "runtime", under its own name or under an alias, or through a dot import. Every reference counts.
// A comparison and a switch both choose the platform at run time, and a scan that knows only the
// forms its author thought of is passed by the next one; a value kept for later is read all the same.
func runtimeGOOSLines(file *ast.File, fset *token.FileSet) []int {
	name, dot := "", false
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) != "runtime" {
			continue
		}
		switch {
		case imp.Name == nil:
			name = "runtime"
		case imp.Name.Name == ".":
			dot = true
		case imp.Name.Name != "_":
			name = imp.Name.Name
		}
	}
	var lines []int
	ast.Inspect(file, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok && name != "" && x.Name == name && e.Sel.Name == "GOOS" {
				lines = append(lines, fset.Position(e.Pos()).Line)
			}
		case *ast.Ident:
			if dot && e.Name == "GOOS" {
				lines = append(lines, fset.Position(e.Pos()).Line)
			}
		}
		return true
	})
	return lines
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
