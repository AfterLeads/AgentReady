//go:build !windows

package platform

import (
	"os/exec"
	"syscall"
)

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// cmdLine is needed on Windows only, where cmd.exe reads its command line in its own way.
func cmdLine(*exec.Cmd, []string) {}

// scriptShell is "" on Unix: a script with its executable bit runs by itself, and one without it is not a program.
func scriptShell(string) string { return "" }

// startError explains a failed start; on Unix the error says enough as it is.
func startError(err error, _ string) error { return err }

// procTree is the process and everything it starts. On Unix the command leads its own process group, so the group
// is the tree and nothing needs attaching.
type procTree struct{}

func (*procTree) attach(*exec.Cmd)         {}
func (*procTree) kill(cmd *exec.Cmd) error { return killTree(cmd) }
func (*procTree) close()                   {}

// killTree terminates the process group the command leads.
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// ShellArgs wraps a user-configured command line for the platform shell.
func ShellArgs(line string) []string { return []string{"sh", "-c", line} }

// ProcessAlive reports whether a process with this identifier exists on this host.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
