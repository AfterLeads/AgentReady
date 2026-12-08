package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/cli"
	"github.com/AfterLeads/AgentReady/internal/core"
)

// The entry command adds nothing to the engine: the command line it hands over is served as
// internal/cli serves it, with the version the build set. (The built binary is driven end to end
// in test/e2e.)
func TestTheEntryCommandLineServesVersionWithTheBuiltVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Execute([]string{"version"}, cli.Options{Stdout: &stdout, Stderr: &stderr, Version: version})
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("version must exit 0 silently, got %d, stderr %q", code, stderr.String())
	}
	if stdout.String() != brand.Binary()+" "+version+"\n" {
		t.Fatalf("unexpected version line %q", stdout.String())
	}
}

// An unknown command is a usage error (04 §4): exit 2, nothing on the standard output, and the
// refusal in its three labelled lines on the error stream.
func TestAnUnknownCommandIsAUsageErrorInThreeLines(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Execute([]string{"nope"}, cli.Options{Stdout: &stdout, Stderr: &stderr, Version: version})
	if code != core.ExitUsage || stdout.Len() != 0 {
		t.Fatalf("unknown command must exit 2 and print nothing to standard output, got %d %q", code, stdout.String())
	}
	for _, line := range []string{"What: ", "Why: ", "Do: "} {
		if !strings.Contains(stderr.String(), "\n"+line) && !strings.HasPrefix(stderr.String(), line) {
			t.Fatalf("the refusal must carry %q, got %q", line, stderr.String())
		}
	}
}
