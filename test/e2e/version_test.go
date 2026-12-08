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
	if len(lines) != 3 {
		t.Fatalf("expected version line plus Go and platform build facts, got %q", string(out))
	}
	fields := strings.Fields(lines[0])
	if len(fields) != 2 || fields[0] != brand.Binary() || fields[1] == "" {
		t.Fatalf("expected '<binary name> <version>' with the name from internal/brand on the first line, got %q", lines[0])
	}
	if lines[1] != "Go      : "+runtime.Version() || lines[2] != "Platform: "+runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("expected Go version and platform after the version line, got %q", string(out))
	}
	// When commit and buildTime are injected through -ldflags, both appear after Go and platform.
	stamped := filepath.Join(dir, "agentready-stamped")
	if runtime.GOOS == "windows" {
		stamped += ".exe"
	}
	ldflags := "-X main.version=1.2.3 -X main.commit=abc1234 -X main.buildTime=2026-12-08T12:00:00Z"
	buildStamped := exec.Command("go", "build", "-ldflags", ldflags, "-o", stamped, "github.com/AfterLeads/AgentReady/cmd/agentready")
	buildStamped.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := buildStamped.CombinedOutput(); err != nil {
		t.Fatalf("stamped build failed: %v\n%s", err, out)
	}
	stampedOut, err := exec.Command(stamped, "version").Output()
	if err != nil {
		t.Fatalf("stamped version did not exit 0: %v\n%s", err, stampedOut)
	}
	stampedLines := strings.Split(strings.TrimSpace(string(stampedOut)), "\n")
	if len(stampedLines) != 5 || stampedLines[0] != brand.Binary()+" 1.2.3" ||
		stampedLines[3] != "Commit  : abc1234" || stampedLines[4] != "Built   : 2026-12-08T12:00:00Z" {
		t.Fatalf("expected ldflags version, commit and build time in output, got %q", string(stampedOut))
	}
}
