package main

import (
	"bytes"
	"strings"
	"testing"
)

func okChecker(r *fakeRunner) checker {
	r.set("gofmt -l", "", nil)
	r.set("go vet", "", nil)
	r.set("golangci-lint run", "", nil)
	return checker{
		run:  r,
		root: "fake-root",
		deps: func() ([]moduleDep, error) {
			return []moduleDep{{"golang.org/x/term", "v0.30.0", "BSD-3-Clause"}}, nil
		},
		arch: func() []string { return nil },
	}
}

func TestCheckReportsEveryStepOkWhenEverythingPasses(t *testing.T) {
	var log bytes.Buffer
	if code := okChecker(newFakeRunner()).runCheck(&log); code != 0 {
		t.Fatalf("all-green check must exit 0, log:\n%s", log.String())
	}
	for _, want := range []string{"gofmt ok", "go vet ./... ok", "golangci-lint run ok", "architecture ok",
		"message-catalog lint ok", "dependencies (1 required modules) ok", "check: ok"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("log lacks %q:\n%s", want, log.String())
		}
	}
}

// The check runs the message-catalog lint (09 §1) and fails naming what the lint finds; a lint that
// cannot run fails the check as well — a catalog nobody looked at is not a catalog that passed.
func TestCheckFailsOnCatalogProblemsAndOnALintThatCannotRun(t *testing.T) {
	var log bytes.Buffer
	c := okChecker(newFakeRunner())
	c.catalog = func() ([]string, error) {
		return []string{"code AR-E2001: the do part is missing", "code AR-E3001 is in the catalog and nothing in the engine uses it"}, nil
	}
	if code := c.runCheck(&log); code != 1 || !strings.Contains(log.String(), "the do part is missing") ||
		!strings.Contains(log.String(), "nothing in the engine uses it") {
		t.Fatalf("catalog problems must fail the check naming them, exit=%d log:\n%s", code, log.String())
	}
	log.Reset()
	c.catalog = func() ([]string, error) { return nil, errBoom }
	if code := c.runCheck(&log); code != 1 || !strings.Contains(log.String(), "message-catalog lint: ") {
		t.Fatalf("a lint that cannot run must fail the check, exit=%d log:\n%s", code, log.String())
	}
	log.Reset()
	c.catalog = func() ([]string, error) { return nil, nil }
	if code := c.runCheck(&log); code != 0 || !strings.Contains(log.String(), "message-catalog lint ok") {
		t.Fatalf("a catalog without problems passes, exit=%d log:\n%s", code, log.String())
	}
}

func TestCheckFailsAndNamesUnformattedFiles(t *testing.T) {
	r := newFakeRunner()
	r.set("gofmt -l", "internal/a/a.go\n", nil)
	var log bytes.Buffer
	if code := okChecker(r).runCheck(&log); code != 1 || !strings.Contains(log.String(), "internal/a/a.go") {
		t.Fatalf("unformatted file must fail naming it, exit=%d log:\n%s", code, log.String())
	}
}

func TestCheckFailsWhenGolangciLintIsMissing(t *testing.T) {
	r := newFakeRunner()
	r.paths["golangci-lint"] = errBoom
	var log bytes.Buffer
	if code := okChecker(r).runCheck(&log); code != 1 || !strings.Contains(log.String(), "not on the PATH") {
		t.Fatalf("missing golangci-lint must fail with the install hint, exit=%d log:\n%s", code, log.String())
	}
}

func TestCheckFailsOnDependencyViolation(t *testing.T) {
	var log bytes.Buffer
	c := okChecker(newFakeRunner())
	c.deps = func() ([]moduleDep, error) {
		return []moduleDep{{"example.com/unknown", "v1.0.0", "MIT"}}, nil
	}
	if code := c.runCheck(&log); code != 1 || !strings.Contains(log.String(), "example.com/unknown") {
		t.Fatalf("dependency violation must fail naming the module, exit=%d log:\n%s", code, log.String())
	}
}

func TestCheckFailsOnArchitectureViolations(t *testing.T) {
	var log bytes.Buffer
	c := okChecker(newFakeRunner())
	c.arch = func() []string { return []string{"internal/brand (layer 0) imports internal/state (layer 2)"} }
	if code := c.runCheck(&log); code != 1 || !strings.Contains(log.String(), "internal/brand (layer 0) imports internal/state") {
		t.Fatalf("architecture violations must fail with the details, exit=%d log:\n%s", code, log.String())
	}
}

func TestCheckFailsWhenVetFails(t *testing.T) {
	r := newFakeRunner()
	r.set("go vet", "vet noise", errBoom)
	var log bytes.Buffer
	c := okChecker(r)
	c.deps = func() ([]moduleDep, error) { return nil, nil }
	if code := c.runCheck(&log); code != 1 || !strings.Contains(log.String(), "vet noise") {
		t.Fatalf("vet failure must fail with its output, exit=%d log:\n%s", code, log.String())
	}
}
