package cli

import (
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// AgentMarkers are environment variables whose presence means an agent runs the command. They disable the human
// channel. AGENTREADY_AGENT is set by every adapter and launcher, CLAUDECODE by the tool itself, and
// AGENTREADY_SESSION points at a live agent session, so a shell that carries it acts for that session.
var AgentMarkers = []string{"AGENTREADY_AGENT", "CLAUDECODE", "AGENTREADY_SESSION"}

// CodeAlphabet avoids characters that are easy to confuse.
const CodeAlphabet = "ACDEFHJKMNPRTVWXY3479"

// HumanChannel proves a human at an interactive terminal (channel tty): a terminal, no agent marker and a
// random four-character code typed back. what is shown above the code.
func (c *Ctx) HumanChannel(what string) error {
	cmd := c.Cmd.Path
	if len(c.Args) > 0 {
		cmd += " " + strings.Join(c.Args, " ")
	}
	if err := c.humanProblem(cmd); err != nil {
		return err
	}
	return c.confirmCode(what)
}

// agentMarker returns the first agent marker set in the environment, or "".
func (c *Ctx) agentMarker() string {
	for _, m := range AgentMarkers {
		if c.getenv(m) != "" {
			return m
		}
	}
	return ""
}

// humanProblem says why a person cannot confirm cmd here: an agent runs the command, or no interactive terminal is
// at hand. Nil means a code can be asked for.
func (c *Ctx) humanProblem(cmd string) error {
	if c.agentMarker() != "" {
		return core.M("AR-E0401", "{cmd}", cmd)
	}
	if c.IO.IsTTY == nil || !c.IO.IsTTY() || c.G.JSON {
		if !c.G.JSON && c.getenv("MSYSTEM") != "" && c.getenv("TERM_PROGRAM") == "mintty" {
			// Git Bash's MinTTY window passes pipes, not a console: a person there is told how to reach a terminal.
			return core.M("AR-E0404", "{cmd}", cmd)
		}
		return core.M("AR-E0401", "{cmd}", cmd)
	}
	return nil
}

// confirmCode shows what is asked above a random code and returns nil once the person typed it back.
func (c *Ctx) confirmCode(what string) error {
	code, err := core.RandomCode(core.SystemRandom{}, CodeAlphabet, 4)
	if err != nil {
		return core.Internal(err)
	}
	fmt.Fprintf(c.IO.Stderr, "%s\nType %s to confirm: ", what, code)
	line, err := platform.ReadLine(c.IO.Stdin)
	typed := strings.TrimSpace(line)
	switch {
	case err != nil && typed == "", typed == "":
		return core.M("AR-E0402") // nothing typed: cancelled
	case !strings.EqualFold(typed, code):
		return core.M("AR-E0403")
	}
	return nil
}
