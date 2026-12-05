package platform

import (
	"os"
	"os/exec"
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
// The probe is chosen when the binary is built: proc_windows.go holds the Windows one, proc_other.go
// the POSIX one (AR-AC-00083).
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return processAlive(pid)
}
