package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDropPathEntriesKeepsEveryOtherCharacter(t *testing.T) {
	env := func(k string) string {
		return map[string]string{"LOCALAPPDATA": `C:\Users\me\AppData\Local`, "ROOT": "C:"}[k]
	}
	dir := `C:\Users\me\AppData\Local\agentready\bin`
	for _, c := range []struct {
		value, rest string
		dropped     int
	}{
		{dir + `;%USERPROFILE%\bin;C:\tools\;`, `%USERPROFILE%\bin;C:\tools\;`, 1},
		{`C:\a;;"C:\b c";` + strings.ToUpper(dir) + `\;%NOPE%\x`, `C:\a;;"C:\b c";%NOPE%\x`, 1},
		{`%LOCALAPPDATA%\agentready\bin;C:/Users/me/AppData/Local/agentready/bin; "` + dir + `" ;C:\a`, `C:\a`, 3},
		{dir + `\sub;C:\a` + dir + `;100%;%;%%`, dir + `\sub;C:\a` + dir + `;100%;%;%%`, 0},
		{`50%\%ROOT%\Users\me\AppData\Local\agentready\bin;C:\a`, `50%\%ROOT%\Users\me\AppData\Local\agentready\bin;C:\a`, 0},
		{dir, "", 1},
		{"", "", 0},
	} {
		rest, dropped := DropPathEntries(c.value, dir, env)
		if rest != c.rest || len(dropped) != c.dropped {
			t.Errorf("%s\n got %s, %q\nwant %s, %d", c.value, rest, dropped, c.rest, c.dropped)
		}
	}
	if PathEntryKey(`D:\`, env) != `d:\` {
		t.Error("the root of a drive keeps its backslash")
	}
}

func TestRewriteFileKeepsTheLinkAndTheMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("startup files are for Linux and macOS")
	}
	dir := t.TempDir()
	real, link := filepath.Join(dir, "dotfiles", "zshrc"), filepath.Join(dir, ".zshrc")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dotfiles/zshrc", link); err != nil {
		t.Fatal(err)
	}
	if err := RewriteFile(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(link)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link: %v %v", st, err)
	}
	b, _ := os.ReadFile(real)
	if st, _ := os.Stat(real); string(b) != "new" || st.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", b, st.Mode())
	}
	if err := RewriteFile(filepath.Join(dir, "none"), nil); err == nil {
		t.Fatal("a file that is not there is not made")
	}
}

// removeSelfEnv makes the test binary a program that removes itself.
const removeSelfEnv = "AGENTREADY_REMOVE_SELF_TEST"

func init() {
	if os.Getenv(removeSelfEnv) == "" {
		return
	}
	self, err := os.Executable()
	if err == nil {
		var aside string
		if aside, err = RemoveProgram(self); err == nil {
			_, _ = os.Stdout.WriteString(aside)
			os.Exit(0)
		}
	}
	_, _ = os.Stderr.WriteString(err.Error())
	os.Exit(1)
}

// TestRemoveProgramRemovesTheOneThatRuns: nothing finds the program any more. On Windows its file stays, in the temporary
// folder or, without one, where it was.
func TestRemoveProgramRemovesTheOneThatRuns(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), `odd & (name) %PATH% !x!`)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "agentready.exe")
	temp := filepath.Join(t.TempDir(), `t&mp %OS% !y!`)
	if err := os.Mkdir(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ temp, folder string }{{temp, temp}, {filepath.Join(temp, "missing"), dir}} {
		if err := os.WriteFile(prog, b, 0o755); err != nil {
			t.Fatal(err)
		}
		res, err := Run(Cmd{Args: []string{prog}, Extra: []string{removeSelfEnv + "=1", "TMP=" + c.temp, "TEMP=" + c.temp, "TMPDIR=" + c.temp}})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("%v %d %s", err, res.ExitCode, res.Stderr)
		}
		if Exists(prog) {
			t.Fatalf("the folder still holds %v", ListedNames(dir))
		}
		aside := string(res.Stdout)
		if runtime.GOOS != "windows" {
			if aside != "" || !RemoveEmptyDir(dir) || os.Mkdir(dir, 0o755) != nil {
				t.Fatalf("left as %s", aside)
			}
			continue
		}
		if !SameFile(filepath.Dir(aside), c.folder) || !strings.HasPrefix(filepath.Base(aside), "agentready.exe.old-") {
			t.Fatalf("left as %s, want it in %s", aside, c.folder)
		}
		if err := Remove(aside); err != nil { // the program has ended
			t.Fatal(err)
		}
	}
}
