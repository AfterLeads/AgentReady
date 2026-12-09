package cli

import (
	"runtime"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

func init() {
	successLines["version"] = success{args: []string{"version"}}
	jsonCases["version"] = []jsonCase{
		{args: []string{"version"}, ok: true},
		{args: []string{"version", "--bogus"}, ok: false},
	}
}

// The version command prints the version on the first line, in the form every skill reads, and the
// build facts after it (Go version and platform; commit and build time only when set at build
// time). Quiet prints only the first line. An argument is a usage error: the command takes none.
func TestVersionPrintsTheVersionAndBuildFactsAndRefusesAnArgument(t *testing.T) {
	runWith := func(commit, built string, args ...string) (int, string, string) {
		t.Helper()
		h := newHarness()
		h.opt.Version = "1.2.3"
		h.opt.Commit = commit
		h.opt.BuildTime = built
		return h.run(args...)
	}
	code, out, errText := runWith("", "", "version")
	if code != 0 || errText != "" {
		t.Fatalf("version must exit 0 silently, got %d %q %q", code, out, errText)
	}
	wantPlatform := runtime.GOOS + "/" + runtime.GOARCH
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 || lines[0] != brand.Binary()+" 1.2.3" ||
		lines[1] != "Go      : "+runtime.Version() || lines[2] != "Platform: "+wantPlatform {
		t.Fatalf("version prints the version on the first line and Go and platform after it, got %q", out)
	}
	if strings.Contains(out, "Commit") || strings.Contains(out, "Built") {
		t.Fatalf("commit and build time appear only when set at build time, got %q", out)
	}
	if code, qOut, qErr := runWith("", "", "version", "--quiet"); code != 0 || qErr != "" || qOut != brand.Binary()+" 1.2.3\n" {
		t.Fatalf("with --quiet only the version line is printed, got %d %q %q", code, qOut, qErr)
	}
	if code, jOut, jErr := runWith("", "", "version", "--json"); code != 0 || jErr != "" {
		t.Fatalf("with --json version must exit 0 silently, got %d %q %q", code, jOut, jErr)
	} else {
		data := dataOf(t, jOut)
		if data["version"] != "1.2.3" || data["go"] != runtime.Version() || data["platform"] != wantPlatform {
			t.Fatalf("with --json the envelope holds the version and build facts, got %s", jOut)
		}
		if _, hasCommit := data["commit"]; hasCommit {
			t.Errorf("unset commit is omitted from JSON, got %s", jOut)
		}
		if _, hasBuilt := data["build_time"]; hasBuilt {
			t.Errorf("unset build_time is omitted from JSON, got %s", jOut)
		}
	}
	// When commit and build time are set at build time, both appear after Go and platform and in JSON.
	code, out, errText = runWith("abc1234", "2026-12-08T12:00:00Z", "version")
	if code != 0 || errText != "" {
		t.Fatalf("version with build facts must exit 0 silently, got %d %q %q", code, out, errText)
	}
	lines = strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 5 || lines[0] != brand.Binary()+" 1.2.3" ||
		lines[3] != "Commit  : abc1234" || lines[4] != "Built   : 2026-12-08T12:00:00Z" {
		t.Fatalf("commit and build time follow Go and platform when set, got %q", out)
	}
	if code, jOut, jErr := runWith("abc1234", "2026-12-08T12:00:00Z", "version", "--json"); code != 0 || jErr != "" {
		t.Fatalf("with --json and build facts version exits 0, got %d %q %q", code, jOut, jErr)
	} else {
		data := dataOf(t, jOut)
		if data["commit"] != "abc1234" || data["build_time"] != "2026-12-08T12:00:00Z" {
			t.Fatalf("set commit and build_time appear in JSON, got %s", jOut)
		}
	}
	if code, _, err := runWith("", "", "version", "extra"); code != 2 || !strings.Contains(err, "agentready version takes no argument") {
		t.Fatalf("an argument is a usage error that names the command, got %d %q", code, err)
	}
	// Everything after -- is an argument, never a flag.
	if code, _, err := runWith("", "", "version", "--", "--json"); code != 2 || !strings.Contains(err, "takes no argument") {
		t.Fatalf("after -- nothing is a flag, got %d %q", code, err)
	}
}
