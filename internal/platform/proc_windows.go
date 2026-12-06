//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strings"
)

// processAlive is the Windows probe: `tasklist` filtered to the pid. A failed probe counts as alive.
func processAlive(pid int) bool {
	out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH", "/FO", "CSV").Output()
	if err != nil {
		return true // probe failed: assume alive
	}
	return strings.Contains(string(out), fmt.Sprintf("\"%d\"", pid))
}
