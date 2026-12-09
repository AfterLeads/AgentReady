// Command dev is the development tool of this repository: `go run ./tools/dev <command>` from the
// repository root (blueprint/01, AR-NFR-0012..0014). Commands: check, test, verify, gen — and
// `gen --golden`, which regenerates the golden files of the generated output.
package main

import (
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdout))
}

func dispatch(args []string, log io.Writer) int {
	golden := len(args) == 2 && args[0] == "gen" && args[1] == "--golden"
	if len(args) != 1 && !golden {
		usage(log)
		return 2
	}
	switch args[0] {
	case "check":
		return checker{run: execRunner{}, root: "."}.runCheck(log)
	case "test":
		t, code := newTester(log)
		if code != 0 {
			return code
		}
		return t.runTest(log)
	case "verify":
		return runVerify(log)
	case "gen":
		return runGen(log, golden)
	default:
		usage(log)
		return 2
	}
}

// newTester builds the tester for the configured thresholds; a misconfigured thresholds file fails
// before any test runs.
func newTester(log io.Writer) (tester, int) {
	tm, err := loadThresholds("tools/dev/thresholds.txt")
	if err != nil {
		fmt.Fprintf(log, "FAIL: thresholds: %v\n", err)
		return tester{}, 1
	}
	return tester{run: execRunner{}, profile: liveProfile, thresholds: tm}, 0
}

func usage(log io.Writer) {
	fmt.Fprintln(log, "usage: go run ./tools/dev check|test|verify|gen [--golden]")
}
