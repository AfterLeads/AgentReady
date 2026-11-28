// Command agentready is the only entry point (02 §3 layer 6). It forwards to internal/cli once that
// package is delivered; until then it serves the version command directly.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

// version is pinned by the release process (AR-FEAT-1204) and set at build time:
//
//	go build -ldflags "-X github.com/AfterLeads/AgentReady/cmd/agentready.version=<v>"
var version = "0.0.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run serves one command line and returns the exit code. Only this command writes standard output
// and standard error; every other package is silent (02 §3).
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintln(stdout, brand.Binary()+" "+version)
		return 0
	}
	fmt.Fprintf(stderr, "usage: %s version\n", brand.Binary())
	return 1
}
