package platform

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Run starts one child process in dir with env appended to the inherited environment and returns its
// combined output. Only platform starts processes (02 §3); gitx and the gates call this with
// argument vectors, never a shell string built from data.
func Run(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// ProcessAlive reports whether a process with this pid exists on this host. When the probe itself
// fails the answer is "alive": a lock must never be stolen from a live owner because a probe broke.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH", "/FO", "CSV").Output()
		if err != nil {
			return true // probe failed: assume alive
		}
		return strings.Contains(string(out), fmt.Sprintf("\"%d\"", pid))
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(stillAlive) == nil
}
