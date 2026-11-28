// Command agentready is the only entry point (02 §3 layer 6). It forwards to internal/cli once that
// package is delivered; until then it serves the version command directly.
package main

import (
	"fmt"
	"os"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

// version is pinned by the release process (AR-FEAT-1204) and set at build time:
//
//	go build -ldflags "-X github.com/AfterLeads/AgentReady/cmd/agentready.version=<v>"
var version = "0.0.0"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(brand.Binary() + " " + version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: agentready version")
	os.Exit(1)
}
