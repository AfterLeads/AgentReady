package guard_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestWindowsPaths runs the path guard as it reads paths on Windows, on any system: a path that starts with a slash
// is never a folder of the project, Git Bash's /c/... and /cygdrive/c/... name drive C:, and names differ by case
// only in spelling, so a different spelling of the key folder, .git/hooks or a secret file is still caught.
func TestWindowsPaths(t *testing.T) {
	defer guard.SetWindowsPaths(true)()
	g := newGuard(t)
	ctx := func() *guard.Context {
		c := baseContext()
		c.Root, c.KeyDir = `C:\Users\me\proj`, `C:\Users\me\.config\agentready\keys`
		c.ProtectedPaths = []string{"db/migrations/**"}
		return c
	}
	call := func(kind, p string) guard.Call {
		return guard.Call{Kind: kind, Name: "Edit", Paths: []string{p}, Cwd: `C:\Users\me\proj`}
	}
	for _, c := range []struct {
		what, kind, path, want string
	}{
		{"project file", guard.KindWrite, `src\main.go`, guard.Allow},
		{"project file by drive path", guard.KindWrite, `C:\Users\me\proj\src\main.go`, guard.Allow},
		{"project file by Git Bash path", guard.KindWrite, "/c/Users/me/proj/src/main.go", guard.Allow},
		{"project file by Cygwin path", guard.KindWrite, "/cygdrive/c/Users/me/proj/src/main.go", guard.Allow},
		{"project file in other case", guard.KindWrite, `c:\USERS\ME\PROJ\src\main.go`, guard.Allow},
		{"rooted path", guard.KindWrite, "/tmp/out.txt", guard.Ask},
		{"rooted path with dots", guard.KindWrite, "/tmp/../etc/x", guard.Ask},
		{"climbing out", guard.KindWrite, `..\..\outside.txt`, guard.Ask},
		{"other drive", guard.KindWrite, `D:\data\x.txt`, guard.Ask},
		{"network share", guard.KindWrite, `\\server\share\x.txt`, guard.Ask},
		{"the key", guard.KindRead, `C:\Users\me\.config\agentready\keys\vault.key`, guard.Deny},
		{"the key in other case", guard.KindRead, `c:\users\ME\.CONFIG\AgentReady\Keys\vault.key`, guard.Deny},
		{"the key by Git Bash path", guard.KindRead, "/c/Users/me/.config/agentready/keys/vault.key", guard.Deny},
		{"the key by Cygwin path", guard.KindRead, "/cygdrive/C/Users/me/.config/agentready/keys/vault.key", guard.Deny},
		{"secret file in other case", guard.KindRead, `config\.ENV`, guard.Deny},
		{"git hooks in other case", guard.KindWrite, `.GIT\Hooks\pre-commit`, guard.Deny},
		{"engine file in other case", guard.KindWrite, `.AgentReady\Config.YAML`, guard.Deny},
		{"protected path in other case", guard.KindWrite, `DB\Migrations\001.sql`, guard.Deny},
		{"engine file with a trailing dot", guard.KindWrite, `.agentready\config.yaml.`, guard.Deny},
		{"engine file with trailing spaces and dots", guard.KindWrite, `.agentready\config.yaml . .`, guard.Deny},
		{"engine file by its data stream", guard.KindWrite, `.agentready\config.yaml::$DATA`, guard.Deny},
		{"git hooks folder with a trailing dot", guard.KindWrite, `.git.\hooks\pre-commit`, guard.Deny},
		{"secret file by its data stream", guard.KindRead, `.env::$DATA`, guard.Deny},
	} {
		expect(t, c.what, g.Decide(ctx(), call(c.kind, c.path)), c.want)
	}
	// A blocking scope reads Windows paths the same way: inside it in any spelling is allowed, outside it is denied.
	scoped := func() *guard.Context {
		c := ctx()
		c.Scope, c.ScopeEnforcement = []string{"internal/auth/**"}, "block"
		return c
	}
	for _, c := range []struct{ what, path, want string }{
		{"in scope by drive path", `C:\Users\me\proj\internal\auth\session.go`, guard.Allow},
		{"in scope in other case", `c:\users\me\proj\Internal\Auth\session.go`, guard.Allow},
		{"in scope by Git Bash path", "/c/Users/me/proj/internal/auth/session.go", guard.Allow},
		{"outside the scope by drive path", `C:\Users\me\proj\internal\report\report.go`, guard.Deny},
		{"outside the scope by Git Bash path", "/c/Users/me/proj/internal/report/report.go", guard.Deny},
		{"outside the scope, relative", `internal\report\report.go`, guard.Deny},
	} {
		expect(t, c.what, g.Decide(scoped(), call(guard.KindWrite, c.path)), c.want)
	}
}

// TestRootedPathsAreAbsoluteOnLinuxToo: with Windows reading off, the same rooted paths stay absolute, and a
// different case is a different file.
func TestRootedPathsAreAbsoluteOnLinuxToo(t *testing.T) {
	defer guard.SetWindowsPaths(false)()
	g := newGuard(t)
	expect(t, "rooted path", g.Decide(baseContext(), write("/tmp/../etc/x")), guard.Ask)
	expect(t, "the key", g.Decide(baseContext(), guard.Call{Kind: guard.KindRead,
		Paths: []string{"/home/me/.config/agentready/keys/vault.key"}}), guard.Deny)
	expect(t, "Git Bash form is a plain path here", g.Decide(baseContext(), write("/c/work/proj/a.go")), guard.Ask)
}

// TestShortAndLinkedSpellingsOfTheProject: Windows names the same folder in short 8.3 names (C:\Users\RUNNER~1, as
// %TEMP% and a process's working directory may) and in long ones (as git does), and a symbolic link gives a folder a
// second name. The engine's Resolve turns both into one spelling, so a path written the other way is still judged by
// where it lies: the vault stays denied though the project sits under the temporary directory, the key stays
// unreadable, and a project folder is not outside the project.
func TestShortAndLinkedSpellingsOfTheProject(t *testing.T) {
	defer guard.SetWindowsPaths(true)()
	g := newGuard(t)
	long := map[string]string{"c:/users/runner~1": "C:/Users/runneradmin"}
	resolve := func(p string) string {
		for short, l := range long {
			if len(p) >= len(short) && strings.EqualFold(p[:len(short)], short) {
				return l + p[len(short):]
			}
		}
		return p
	}
	ctx := func() *guard.Context {
		c := baseContext()
		c.Root, c.KeyDir = `C:\Users\runneradmin\AppData\Local\Temp\proj`, `C:\Users\RUNNER~1\.config\agentready\keys`
		c.Temp = []string{`C:\Users\RUNNER~1\AppData\Local\Temp`}
		c.Resolve = resolve
		return c
	}
	short := `C:\Users\RUNNER~1\AppData\Local\Temp\proj`
	for _, c := range []struct {
		what, kind, path, want string
	}{
		{"the vault by its short name", guard.KindWrite, short + `\.agentready\config.yaml`, guard.Deny},
		{"git hooks by the short name", guard.KindWrite, short + `\.git\hooks\pre-commit`, guard.Deny},
		{"the key by its long name", guard.KindRead, `C:\Users\runneradmin\.config\agentready\keys\vault.key`, guard.Deny},
		{"a project file by its short name", guard.KindWrite, short + `\src\main.go`, guard.Allow},
		{"a file in the temporary directory", guard.KindWrite, `C:\Users\runneradmin\AppData\Local\Temp\out.txt`, guard.Allow},
	} {
		expect(t, c.what, g.Decide(ctx(), guard.Call{Kind: c.kind, Name: "Edit", Paths: []string{c.path}, Cwd: short}), c.want)
	}
	session := guard.Call{Kind: guard.KindSession, Name: "opencode_session_create", Paths: []string{"src"}, Cwd: short}
	expect(t, "a session in a project folder by the short name", g.Decide(ctx(), session), guard.Allow)
}
