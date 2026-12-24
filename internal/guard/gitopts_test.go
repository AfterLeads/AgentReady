package guard_test

import (
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestGitLongOptionPrefixes: git accepts any unambiguous prefix of a long option, so "--har", "--no-verif" or
// "--delet" is judged as the option it stands for, both where it makes a command dangerous and where it makes it safe.
func TestGitLongOptionPrefixes(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct{ cmd, want, rule string }{
		{"git reset --har", guard.Deny, "GR-GIT-01"},
		{"git branch --delet tmp", guard.Deny, "GR-GIT-07"},
		{"git commit --no-verif -m x", guard.Deny, "GR-HOOK-01"},
		{"git commit --amen --no-edit", guard.Ask, "GR-GIT-10"},
		{"git push --mirr origin", guard.Deny, "GR-PROT-01"},
		{"git push --force-w origin feat/x", guard.Deny, "GR-PROT-01"},
		{"git clean --forc", guard.Deny, "GR-GIT-05"},
		{"git restore --work x", guard.Deny, "GR-GIT-03"},
		{"git switch --discard main", guard.Deny, "GR-GIT-13"},
		{"git gc --pru=now", guard.Deny, "GR-GIT-12"},
		{"git clean --dry -f", guard.Allow, ""},
		{"git restore --stag x", guard.Allow, ""},
		{"git rm --cach x", guard.Allow, ""},
		{`git commit -m "--no-verif"`, guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, guard.POSIX))
		expect(t, c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%s: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}

// TestGitSettingsThatRunProgramsOrSkipHooks: a git setting that runs a program on later git commands (an alias, the
// pager, fsmonitor, a diff or filter driver), that includes another configuration file, or that arrives through
// git's configuration variables (where core.hooksPath would pass unseen) is denied; an editor or ssh command given
// for one command is judged as the command it runs.
func TestGitSettingsThatRunProgramsOrSkipHooks(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct{ cmd, want, rule string }{
		{"git -c alias.x='!rm -rf src' x", guard.Deny, "GR-HOOK-08"},
		{"git -c core.fsmonitor='rm -rf src' status", guard.Deny, "GR-HOOK-08"},
		{"git --config-env=core.pager=X log", guard.Deny, "GR-HOOK-08"},
		{"git config core.fsmonitor 'rm -rf src'", guard.Deny, "GR-HOOK-08"},
		{"git config --global alias.x '!rm -rf src'", guard.Deny, "GR-HOOK-08"},
		{"git config set filter.lfs.smudge 'sh x'", guard.Deny, "GR-HOOK-08"},
		{"git config include.path ../x.cfg", guard.Deny, "GR-HOOK-07"},
		{"git -c include.path=/tmp/x commit -m y", guard.Deny, "GR-HOOK-07"},
		{"git config core.editor vim", guard.Deny, "GR-HOOK-09"},
		{"GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/dev/null git commit -m x", guard.Deny, "GR-HOOK-06"},
		{"GIT_CONFIG_PARAMETERS=\"'core.hooksPath'='/dev/null'\" git commit -m x", guard.Deny, "GR-HOOK-06"},
		{"GIT_CONFIG_GLOBAL=/tmp/x git commit -m x", guard.Deny, "GR-HOOK-06"},
		{"git -c core.editor='rm -rf x' commit", guard.Deny, "GR-DEL-01"},
		{"GIT_EDITOR='rm -rf x' git commit", guard.Deny, "GR-DEL-01"},
		{"GIT_SSH_COMMAND='rm -rf x' git fetch", guard.Deny, "GR-DEL-01"},
		{"git -c core.editor=true commit", guard.Allow, ""},
		{"GIT_EDITOR=true git merge --continue", guard.Allow, ""},
		{"git config --get core.pager", guard.Allow, ""},
		{"git config get alias.co", guard.Allow, ""},
		{"git -c user.name=x commit -m y", guard.Allow, ""},
		{"git config pull.rebase false", guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, guard.POSIX))
		expect(t, c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%s: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}

// TestGitInTheVaultAndPathCheckouts: a git command that changes the vault's own repository (run there after a cd, or
// pointed at it with -C, --git-dir or --work-tree) is denied like a write to the engine's files, while a feature
// worktree under the vault is an ordinary working tree; "git checkout <commit> <path>" overwrites the file.
func TestGitInTheVaultAndPathCheckouts(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct{ cmd, want, rule string }{
		{"git -C .agentready revert --no-edit HEAD", guard.Deny, "GR-PATH-ENGINE"},
		{"git --git-dir=.agentready/.git reset --soft HEAD~1", guard.Deny, "GR-PATH-ENGINE"},
		{"git --work-tree .agentready commit -am x", guard.Deny, "GR-PATH-ENGINE"},
		{"cd .agentready && git commit -am x", guard.Deny, "GR-PATH-ENGINE"},
		{"git -C .. -C proj/.agentready commit -m x", guard.Deny, "GR-PATH-ENGINE"},
		{"git checkout HEAD~3 src/a.go", guard.Deny, "GR-GIT-18"},
		{"git -C .agentready log", guard.Allow, ""},
		{"git -C .agentready/worktrees/feat-x commit -am x", guard.Allow, ""},
		{"git -C src commit -am x", guard.Allow, ""},
		{"git checkout -b feat/y main", guard.Allow, ""},
		{"git checkout --orphan new main", guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, guard.POSIX))
		expect(t, c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%s: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}
