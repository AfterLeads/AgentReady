package cli

import (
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

// The version command prints the version on one line, in the form every skill reads, and in the
// JSON envelope for a script. An argument is a usage error: the command takes none.
func TestVersionPrintsTheVersionAndRefusesAnArgument(t *testing.T) {
	h := newHarness()
	h.opt.Version = "1.2.3"
	if code, out, err := h.run("version"); code != 0 || err != "" || out != brand.Binary()+" 1.2.3\n" {
		t.Fatalf("version must print one line and exit 0, got %d %q %q", code, out, err)
	}
	if code, out, _ := h.run("version", "--json"); code != 0 || !strings.Contains(out, `"ok":true,"command":"version"`) ||
		!strings.Contains(out, `"data":{"version":"1.2.3"}`) {
		t.Fatalf("with --json the version is in the envelope, got %d %q", code, out)
	}
	if code, _, err := h.run("version", "extra"); code != 2 || !strings.Contains(err, "agentready version takes no argument") {
		t.Fatalf("an argument is a usage error that names the command, got %d %q", code, err)
	}
	// Everything after -- is an argument, never a flag.
	if code, _, err := h.run("version", "--", "--json"); code != 2 || !strings.Contains(err, "takes no argument") {
		t.Fatalf("after -- nothing is a flag, got %d %q", code, err)
	}
}
