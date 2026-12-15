// Command agentready is the AgentReady engine.
package main

import (
	"os"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/platform"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], cli.IO{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		IsTTY:  platform.StdinIsTerminal,
		Getenv: os.Getenv,
	}))
}
