// Package e2e drives the built agentready binary end to end (10-QUALITY §2: type e2e).
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

// AR-AC-12011: agentready version prints the version and exits 0; the binary is statically linked.
func TestAR_AC_12011_VersionPrintsVersionAndExitsZeroStatically(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agentready")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	build := exec.Command("go", "build", "-o", exe, "github.com/AfterLeads/AgentReady/cmd/agentready")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	// CGO_ENABLED=0 produces a statically linked binary; the build settings recorded in the binary prove it.
	probe := exec.Command("go", "version", "-m", exe)
	probe.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	info, err := probe.CombinedOutput()
	if err != nil || !strings.Contains(string(info), "CGO_ENABLED=0") {
		t.Fatalf("binary is not statically linked (CGO_ENABLED=0 missing from build settings): %v\n%s", err, info)
	}
	run := exec.Command(exe, "version")
	out, err := run.Output()
	if err != nil {
		t.Fatalf("version did not exit 0: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one version line, got %q", string(out))
	}
	fields := strings.Fields(lines[0])
	if len(fields) != 2 || fields[0] != brand.Binary() || fields[1] == "" {
		t.Fatalf("expected '<binary name> <version>' with the name from internal/brand, got %q", lines[0])
	}
}
