package main

import (
	"bytes"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

func TestVersionCommandPrintsOneLineAndExitsZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"version"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("version must exit 0 silently, got %d, stderr %q", code, stderr.String())
	}
	if stdout.String() != brand.Binary()+" "+version+"\n" {
		t.Fatalf("unexpected version line %q", stdout.String())
	}
}

func TestUnknownCommandPrintsUsageAndExitsOne(t *testing.T) {
	var stdout, stderr bytes.Buffer
	want := "usage: " + brand.Binary() + " version\n"
	if code := run([]string{"nope"}, &stdout, &stderr); code != 1 || stdout.Len() != 0 || stderr.String() != want {
		t.Fatalf("unknown command must print usage to stderr and exit 1, got %d %q %q", code, stdout.String(), stderr.String())
	}
}
