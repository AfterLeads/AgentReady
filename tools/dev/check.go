package main

import (
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/cli"
)

// runner abstracts process execution so the step logic is testable; the real runner is execRunner.
type runner interface {
	LookPath(file string) (string, error)
	Run(name string, args ...string) (output string, err error)
}

type execRunner struct{}

func (execRunner) LookPath(file string) (string, error) { return exec.LookPath(file) }

func (execRunner) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

// checker runs the `check` steps: gofmt, vet, golangci-lint, the dependency allowlist and licence
// check, the architecture rules, the message-catalog lint and the generated-files check
// (AR-TASK-00032, AR-NFR-0012, AR-NFR-0015). deps, arch and catalog are injectable for tests; the
// real loaders read the repository.
type checker struct {
	run     runner
	root    string                      // the repository root
	deps    func() ([]moduleDep, error) // injectable; defaults to requiredModules(<root>/go.mod)
	arch    func() []string             // injectable; defaults to checkArchitecture(<root>)
	catalog func() ([]string, error)    // injectable; defaults to cli.LintCatalog()
}

func (c checker) runCheck(log io.Writer) int {
	failed := false
	fail := func(format string, args ...any) {
		failed = true
		fmt.Fprintf(log, "FAIL: %s\n", fmt.Sprintf(format, args...))
	}
	step := func(name string, ok bool, detail string) {
		if ok {
			fmt.Fprintf(log, "check: %s ok\n", name)
		} else {
			fail("%s\n%s", name, detail)
		}
	}

	loadDeps := c.deps
	if loadDeps == nil {
		loadDeps = func() ([]moduleDep, error) { return requiredModules(c.root + "/go.mod") }
	}
	loadArch := c.arch
	if loadArch == nil {
		loadArch = func() []string { return checkArchitecture(c.root) }
	}

	// gofmt — no file may need formatting.
	out, err := c.run.Run("gofmt", "-l", c.root)
	unformatted := strings.TrimSpace(out)
	step("gofmt", err == nil && unformatted == "", func() string {
		if err != nil {
			return out
		}
		return "files need formatting:\n" + unformatted
	}())

	// go vet ./...
	out, err = c.run.Run("go", "vet", "./...")
	step("go vet ./...", err == nil, out)

	// golangci-lint run (a pre-approved tool, 12 §8); its config lives beside the tool.
	if _, err := c.run.LookPath("golangci-lint"); err != nil {
		step("golangci-lint", false, "golangci-lint is not on the PATH; install it per VERSIONS.md")
	} else {
		out, err = c.run.Run("golangci-lint", "run", "-c", c.root+"/tools/dev/.golangci.yml")
		step("golangci-lint run", err == nil, out)
	}

	// dependency allowlist and licences (AR-NFR-0012).
	if deps, err := loadDeps(); err != nil {
		fail("dependency check: %v", err)
	} else if err := checkDeps(deps); err != nil {
		fail("dependency check: %v", err)
	} else {
		fmt.Fprintf(log, "check: dependencies (%d required modules) ok\n", len(deps))
	}

	// architecture test (AR-NFR-0014).
	if violations := loadArch(); len(violations) > 0 {
		fail("architecture: %d violation(s):\n  - %s", len(violations), strings.Join(violations, "\n  - "))
	} else {
		fmt.Fprintln(log, "check: architecture ok")
	}

	// message-catalog lint (AR-NFR-0015, 09 §1): every entry has its three parts, and the codes
	// the engine uses and the codes the catalog lists are the same.
	lintCatalog := c.catalog
	if lintCatalog == nil {
		lintCatalog = cli.LintCatalog
	}
	if problems, err := lintCatalog(); err != nil {
		fail("message-catalog lint: %v", err)
	} else if len(problems) > 0 {
		fail("message-catalog lint: %d problem(s):\n  - %s", len(problems), strings.Join(problems, "\n  - "))
	} else {
		fmt.Fprintln(log, "check: message-catalog lint ok")
	}

	// generated files current — gen regenerates them and the check compares.
	if ok, detail := generatedCurrent(); ok {
		fmt.Fprintln(log, "check: generated files ok")
	} else {
		fail("generated files: %s", detail)
	}

	if failed {
		fmt.Fprintln(log, "check: FAILED")
		return 1
	}
	fmt.Fprintln(log, "check: ok")
	return 0
}
