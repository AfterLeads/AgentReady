package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// AgentMarkers are environment variables whose presence means an agent runs the command. They disable the human
// channel. AGENTREADY_AGENT is set by every adapter and launcher, the others by the agent tools themselves for the
// commands their agent runs (see agentMarks), and AGENTREADY_SESSION points at a live agent session, so a shell that
// carries it acts for that session.
var AgentMarkers = append([]string{"AGENTREADY_AGENT", "AGENTREADY_SESSION"}, toolMarks()...)

func toolMarks() []string {
	var out []string
	for _, m := range agentMarks {
		out = append(out, m.name)
	}
	return out
}

// CodeAlphabet avoids characters that are easy to confuse.
const CodeAlphabet = "ACDEFHJKMNPRTVWXY3479"

// HumanChannel proves a human at an interactive terminal (channel tty): a terminal, no agent marker and a
// random four-character code typed back. what is shown above the code.
func (c *Ctx) HumanChannel(what string) error {
	if err := c.humanProblem(c.typed()); err != nil {
		return err
	}
	return c.confirmCode(what)
}

// typed is the command as the person runs it: its path, its arguments and the flags given, so that a refusal's Do
// names the very command (hooks install --replace, not hooks install, which does something else).
func (c *Ctx) typed() string {
	parts := []string{c.Cmd.Path}
	for _, a := range c.Args { // a path may hold spaces and, on Windows, backslashes that Git Bash would drop
		parts = append(parts, core.ShellArg(a))
	}
	if c.flags != nil {
		c.flags.Visit(func(f *flag.Flag) {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				parts = append(parts, "--"+f.Name)
				return
			}
			values := []string{f.Value.String()}
			if m, ok := f.Value.(*multiFlag); ok {
				values = *m
			}
			for _, v := range values {
				parts = append(parts, "--"+f.Name, core.ShellArg(v))
			}
		})
	}
	return strings.Join(parts, " ")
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
	// What is asked can quote text an agent wrote; an escape sequence in it must not redraw the lines a person
	// decides on. The line breaks of the text itself stay.
	lines := strings.Split(what, "\n")
	for i, l := range lines {
		lines[i] = approval.Printable(l)
	}
	fmt.Fprintf(c.IO.Stderr, "%s\nType %s to confirm: ", strings.Join(lines, "\n"), code)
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
