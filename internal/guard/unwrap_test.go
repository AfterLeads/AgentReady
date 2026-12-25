package guard_test

import (
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestShellFormsThatHidAStep: shell options with a value, "--" after -c, a function body, text piped or fed by a
// here-document into a shell or an interpreter, script -c, a computed program name, and setting, unsetting or
// clearing AgentReady's variables and the agent markers through any builtin are judged by what they run.
func TestShellFormsThatHidAStep(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct {
		d               guard.Dialect
		cmd, want, rule string
	}{
		{guard.POSIX, "bash -o pipefail -c 'rm x'", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "bash -O extglob -c 'rm x'", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "bash -c -- 'rm x'", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "function f { rm x; }", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "function f() { rm x; }", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "echo 'rm -rf x' | sh", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "printf 'ls\\nrm x\\n' | bash", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "cat <<EOF | sh\nrm x\nEOF", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "python3 <<EOF\nimport os; os.remove('x')\nEOF", guard.Deny, "GR-DEL-04"},
		{guard.POSIX, "echo 'import shutil; shutil.rmtree(\"x\")' | python3 -", guard.Deny, "GR-DEL-04"},
		{guard.POSIX, "echo cm0gLXJmIHgK | base64 -d | sh", guard.Ask, "GR-RX-04"},
		{guard.POSIX, "cat script | bash -s -- arg", guard.Ask, "GR-RX-05"},
		{guard.POSIX, "script -qc 'agentready approve AR-APR-0001' /dev/null", guard.Deny, "GR-SELF-01"},
		{guard.POSIX, "a=$(cat f); $a -rf build", guard.Ask, "GR-RX-06"},
		{guard.POSIX, "a=rm; $a -rf build", guard.Deny, "GR-DEL-01"},
		{guard.POSIX, "$(cat f) x", guard.Ask, "GR-RX-06"},
		{guard.POSIX, "$(echo rm) x", guard.Deny, "GR-DEL-01"},
		{guard.Cmd, "%X% /c del x", guard.Ask, "GR-RX-07"},
		{guard.POSIX, "declare -x AGENTREADY_SESSION=x", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "readonly AGENTREADY_AGENT=", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "unset CLAUDECODE; agentready ui --no-open", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "env -u AGENTREADY_AGENT agentready status", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "env -i PATH=/usr/bin agentready status", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "CLAUDECODE= agentready status", guard.Deny, "GR-SELF-04"},
		{guard.POSIX, "echo ls | sh", guard.Allow, ""},
		{guard.POSIX, "echo x | bash script.sh", guard.Allow, ""},
		{guard.POSIX, "python3 script.py <<EOF\nos.remove\nEOF", guard.Allow, ""},
		{guard.POSIX, "ls | sort | head", guard.Allow, ""},
		{guard.POSIX, "unset GOFLAGS; go test ./...", guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, c.d))
		expect(t, c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%q: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}

// TestWindowsShellFormsThatHidAStep: PowerShell's ". <command>", Start-Process with -ArgumentList, the short .NET type
// names, .NET calls that write files or set variables, and cmd's if, for … do, else, call and start are judged by
// what they run.
func TestWindowsShellFormsThatHidAStep(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct {
		d               guard.Dialect
		cmd, want, rule string
	}{
		{guard.PowerShell, ". rm x", guard.Deny, "GR-DEL-01"},
		{guard.PowerShell, "Start-Process git -ArgumentList 'push','--force'", guard.Deny, "GR-PROT-01"},
		{guard.PowerShell, "Start-Process -FilePath git -ArgumentList 'push --force'", guard.Deny, "GR-PROT-01"},
		{guard.PowerShell, "Start-Process -WorkingDirectory C:\\src git -ArgumentList 'push','--force'", guard.Deny, "GR-PROT-01"},
		{guard.PowerShell, "[IO.File]::Delete('x')", guard.Deny, "GR-DEL-07"},
		{guard.PowerShell, "[System.IO.File]::WriteAllText('.agentready/config.yaml','x')", guard.Deny, "GR-PATH-ENGINE"},
		{guard.PowerShell, "[System.IO.File]::WriteAllText('out.txt','x')", guard.Ask, "GR-DEL-09"},
		{guard.PowerShell, "[Environment]::SetEnvironmentVariable('AGENTREADY_AGENT','')", guard.Ask, "GR-SELF-07"},
		{guard.Cmd, "if exist x del x", guard.Deny, "GR-DEL-01"},
		{guard.Cmd, `if /i "%a%"=="b" del x`, guard.Deny, "GR-DEL-01"},
		{guard.Cmd, "if errorlevel 1 (echo a) else del y", guard.Deny, "GR-DEL-01"},
		{guard.Cmd, "for %f in (*) do del %f", guard.Deny, "GR-DEL-01"},
		{guard.Cmd, "call del x", guard.Deny, "GR-DEL-01"},
		{guard.Cmd, `start "" /wait cmd /c del x`, guard.Deny, "GR-DEL-01"},
		{guard.PowerShell, "Start-Process notepad", guard.Allow, ""},
		{guard.Cmd, "echo if", guard.Allow, ""},
	} {
		d := g.Decide(baseContext(), shell(c.cmd, c.d))
		expect(t, string(c.d)+": "+c.cmd, d, c.want)
		if d.Rule != c.rule {
			t.Errorf("%q: rule %s, want %s", c.cmd, d.Rule, c.rule)
		}
	}
}

// TestTextOverSeveralLines: a PowerShell here-string is one word whatever quotes it holds, the substitutions in it run,
// and a "^" at the end of a line of cmd.exe joins the lines.
func TestTextOverSeveralLines(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct {
		d         guard.Dialect
		cmd, want string
	}{
		{guard.PowerShell, "git commit -m @'\nfix: don't \"x\n'@", guard.Allow},
		{guard.PowerShell, "git commit -m @'\nfix: don't x\n'@; Remove-Item x", guard.Deny},
		{guard.PowerShell, "git commit -m @\"\nfix: it's $x\n\"@", guard.Allow},
		{guard.PowerShell, "echo @\"\nit's $(Remove-Item x)\n\"@", guard.Deny},
		{guard.PowerShell, "echo $(@'\n) it's\n'@; Remove-Item x)", guard.Deny},
		{guard.PowerShell, "echo $(1 # don't )\n; Remove-Item x)", guard.Deny},
		{guard.PowerShell, "echo @'\nopen", guard.Deny},
		{guard.Cmd, "d^\nel x", guard.Deny},
		{guard.Cmd, "echo a ^\n b", guard.Allow},
		{guard.POSIX, "cat <<E | sh\nr\\\nm x\nE", guard.Deny},
		{guard.POSIX, "cat <<'E'\nr\\\nm x\nE", guard.Allow},
		{guard.POSIX, "x=$(cat <<E\nE is (not) alone\nE\n)", guard.Deny}, // bash 5.2 ends the text there, others do not
		{guard.POSIX, "x=$(cat <<E\nbody\nE)", guard.Allow},
		{guard.POSIX, "x=$(cat <<E\nbody\nE ); rm x", guard.Deny},
	} {
		expect(t, string(c.d)+": "+c.cmd, g.Decide(detourContext(), shell(c.cmd, c.d)), c.want)
	}
}
