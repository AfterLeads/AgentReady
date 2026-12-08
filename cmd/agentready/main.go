// Command agentready is the only entry point (02 §3, layer 6): it hands the command line to the
// engine — internal/cli — together with the standard streams, and exits with the code the engine
// returns. It writes nothing itself. It answers the one question it alone can ask: which of the
// standard streams is a terminal.
package main

import (
	"os"

	"github.com/AfterLeads/AgentReady/internal/cli"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// version, commit and buildTime are pinned by the release process (AR-FEAT-1204) and set at build
// time:
//
//	go build -ldflags "-X main.version=<v> -X main.commit=<sha> -X main.buildTime=<rfc3339>"
var (
	version   = "0.0.0"
	commit    = ""
	buildTime = ""
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], cli.Options{
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		Version:   version,
		Commit:    commit,
		BuildTime: buildTime,
		Terminal: cli.Terminal{
			In:  platform.IsTerminal(os.Stdin),
			Out: platform.IsTerminal(os.Stdout),
			Err: platform.IsTerminal(os.Stderr),
		},
	}))
}
