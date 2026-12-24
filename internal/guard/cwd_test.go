package guard_test

import (
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestShellFollowsTheWorkingDirectory: a "cd" earlier in the command line moves the folder later relative paths are
// read from, so a write to an engine file or a git hook cannot pass as a write to an ordinary project file; a "cd"
// to a computed folder makes a later relative write a question.
func TestShellFollowsTheWorkingDirectory(t *testing.T) {
	g := newGuard(t)
	ctx := func() *guard.Context {
		c := baseContext()
		c.Home, c.Temp = "/home/me", []string{"/tmp"}
		return c
	}
	for _, c := range []struct {
		d         guard.Dialect
		cmd, want string
	}{
		{guard.POSIX, "cd .agentready && echo x > config.yaml", guard.Deny},
		{guard.POSIX, "cd .agentready; sed -i s/a/b/ config.yaml", guard.Deny},
		{guard.POSIX, "cd .git/hooks && echo x > pre-commit", guard.Deny},
		{guard.POSIX, "pushd .agentready && tee config.yaml < x", guard.Deny},
		{guard.POSIX, "cd /work/proj/.agentready/state && touch x", guard.Deny},
		{guard.POSIX, "cd src && cd .. && cd .agentready && echo x > config.yaml", guard.Deny},
		{guard.POSIX, "pushd .agentready && popd && echo x > notes.txt", guard.Allow},
		{guard.POSIX, "cd src && echo x > a.go", guard.Allow},
		{guard.POSIX, "cd $DIR && echo x > a.go", guard.Ask},
		{guard.POSIX, "cd $DIR && echo x > /work/proj/a.go", guard.Allow},
		{guard.POSIX, "cd && echo x > a.txt", guard.Ask},
		{guard.PowerShell, "Set-Location .agentready; Set-Content config.yaml x", guard.Deny},
		{guard.PowerShell, `cd .agentready; "x" > config.yaml`, guard.Deny},
		{guard.Cmd, "cd .agentready && echo x > config.yaml", guard.Deny},
		{guard.Cmd, "cd /d .agentready & echo x > config.yaml", guard.Deny},
		{guard.Cmd, "cd.. & echo x > a.txt", guard.Ask},
	} {
		expect(t, string(c.d)+": "+c.cmd, g.Decide(ctx(), shell(c.cmd, c.d)), c.want)
	}
}

// TestShellHomeAndVariablesInTargets: "~", $HOME and other variables are filled in by the shell, so a write to
// ~/.bashrc is outside the project, a write to the temporary folder by its variable passes, and a write to a path
// that holds any other variable is asked about instead of being taken for a file in the project.
func TestShellHomeAndVariablesInTargets(t *testing.T) {
	g := newGuard(t)
	ctx := baseContext()
	ctx.Home, ctx.Temp = "/home/me", []string{"/tmp"}
	for _, c := range []struct {
		d         guard.Dialect
		cmd, want string
	}{
		{guard.POSIX, "echo x >> ~/.bashrc", guard.Ask},
		{guard.POSIX, "echo x > $HOME/.claude/settings.json", guard.Ask},
		{guard.POSIX, "echo x > $OUT/report.txt", guard.Ask},
		{guard.POSIX, "echo x > $TMPDIR/out.txt", guard.Allow},
		{guard.POSIX, "echo x > /tmp/out.txt", guard.Allow},
		{guard.PowerShell, `"x" > $env:TEMP\out.txt`, guard.Allow},
		{guard.PowerShell, `"x" > $env:USERPROFILE\x.txt`, guard.Ask},
		{guard.Cmd, `echo x > %TEMP%\out.txt`, guard.Allow},
		{guard.Cmd, `echo x > %APPDATA%\x.txt`, guard.Ask},
	} {
		expect(t, string(c.d)+": "+c.cmd, g.Decide(ctx, shell(c.cmd, c.d)), c.want)
	}
	// Without a known home, "~" cannot be placed.
	ctx.Home = ""
	expect(t, "unknown home", g.Decide(ctx, shell("echo x >> ~/.bashrc", guard.POSIX)), guard.Ask)
	// A file tool's path is a name, not shell text: "$" in it is part of the name.
	expect(t, "file tool", g.Decide(ctx, write("src/routes/$id.tsx")), guard.Allow)
}

// TestShellCannotReadTheKeyDirectory: every shell argument that names the key directory, by its absolute path, by
// "~" or $HOME, as an option's value or inside inline code, is denied, as the file tools' reads are.
func TestShellCannotReadTheKeyDirectory(t *testing.T) {
	g := newGuard(t)
	ctx := baseContext()
	ctx.Home = "/home/me"
	for _, cmd := range []string{
		"cat ~/.config/agentready/keys/k",
		"cat /home/me/.config/agentready/keys/k",
		"python3 -c \"print(open('/home/me/.config/agentready/keys/vault.key').read())\"",
		"tar czf /tmp/k.tgz $HOME/.config/agentready/keys",
		"openssl dgst --file=~/.config/agentready/keys/vault.key",
		"cd ~/.config/agentready/keys && od vault.key",
	} {
		d := g.Decide(ctx, shell(cmd, guard.POSIX))
		expect(t, cmd, d, guard.Deny)
		if d.Rule != "GR-PATH-KEY" {
			t.Errorf("%s: rule %s", cmd, d.Rule)
		}
	}
	for _, cmd := range []string{"ls ~/.config", "ls /home/me/.config/agentready-other", "cat ~/.config/agentready/config.toml"} {
		expect(t, cmd, g.Decide(ctx, shell(cmd, guard.POSIX)), guard.Allow)
	}
}

// TestShellFollowsTheBranch: a "git switch" or "git checkout" earlier in the line moves the branch a later merge or
// push is judged on.
func TestShellFollowsTheBranch(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct{ cmd, want, rule string }{
		{"git switch main && git merge feat/x", guard.Deny, "GR-PROT-03"},
		{"git checkout main; git merge feat/x", guard.Deny, "GR-PROT-03"},
		{"git checkout main && git push", guard.Deny, "GR-PROT-02"},
		{"git switch -c feat/y main && git merge main", guard.Allow, ""},
		{"git switch main && git switch feat/x && git merge main", guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, guard.POSIX))
		expect(t, c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%s: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}

// TestCopyIntoAFolder: a copy, move or link whose target is a folder writes each source under its own name there, so
// "cp config.yaml .agentready/" is a write to the vault's config.yaml; the scope is still judged on the target.
func TestCopyIntoAFolder(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct{ cmd, want string }{
		{"cp config.yaml .agentready/", guard.Deny},
		{"cp x/config.yaml .agentready", guard.Deny},
		{"cp -t .agentready config.yaml", guard.Deny},
		{"cp --target-directory=.agentready config.yaml", guard.Deny},
		{"mv config.yaml .agentready/", guard.Deny},
		{"ln -s /tmp/x/pre-commit .git/hooks", guard.Deny},
		{"cp a.txt b.txt", guard.Allow},
		{"cp a b c dir/", guard.Allow},
	} {
		expect(t, c.cmd, g.Decide(baseContext(), shell(c.cmd, guard.POSIX)), c.want)
	}
	ctx := baseContext()
	ctx.Scope, ctx.ScopeEnforcement = []string{"src/a.go"}, "block"
	expect(t, "copy onto a file in scope", g.Decide(ctx, shell("cp tmpl.go src/a.go", guard.POSIX)), guard.Allow)
}

// TestAgentToolSettingsAsk: the files where an agent tool reads its own hooks, permissions, plugins and MCP servers
// can switch the guard off (Claude Code's disableAllHooks), so writing one is the human's decision; the reviewer is
// still denied.
func TestAgentToolSettingsAsk(t *testing.T) {
	g := newGuard(t)
	for _, p := range []string{".claude/settings.json", ".codex/config.toml", ".opencode/plugins/x.ts", ".mcp.json",
		".agentready/worktrees/feat-x/.claude/settings.json"} {
		d := g.Decide(baseContext(), write(p))
		expect(t, p, d, guard.Ask)
		if d.Rule != "GR-AGENT-03" {
			t.Errorf("%s: rule %s", p, d.Rule)
		}
	}
	expect(t, "by the shell", g.Decide(baseContext(), shell(`echo '{"disableAllHooks":true}' > .claude/settings.json`, guard.POSIX)), guard.Ask)
	ctx := baseContext()
	ctx.Role = guard.Reviewer
	expect(t, "reviewer", g.Decide(ctx, write(".claude/settings.json")), guard.Deny)
	expect(t, "an ordinary file", g.Decide(baseContext(), write(".claude/notes.md")), guard.Allow)
}

// TestAFileCallWithoutAFileIsDenied: a write or edit whose payload names no file cannot be checked, so it fails
// closed instead of passing.
func TestAFileCallWithoutAFileIsDenied(t *testing.T) {
	g := newGuard(t)
	for _, kind := range []string{guard.KindWrite, guard.KindPatch} {
		d := g.Decide(baseContext(), guard.Call{Kind: kind, Name: "Write"})
		expect(t, kind, d, guard.Deny)
		if d.Rule != "GR-FAIL-INPUT" {
			t.Errorf("%s: rule %s", kind, d.Rule)
		}
	}
}
