package cli

import (
	"strings"

	"github.com/afterleads/agentready/internal/agenthook"
)

// agentMarks are the variables an agent tool sets for the commands its agent runs. A tool started from such a shell was
// started by an agent, so what is typed in it is not a person's word.
var agentMarks = []struct{ name, tool string }{
	{"CLAUDECODE", "claude-code"},
	{"GEMINI_CLI", "gemini"},
	{"CURSOR_AGENT", "cursor"},
	{"CODEX_SANDBOX", "codex"},
	{"CODEX_THREAD_ID", "codex"},
	{"CLINE_ACTIVE", "cline"},
	{"OPENCODE", "opencode"},
}

// notPerson says why a message in an agent tool may not come from the person, or "". It looks at the tool's own
// environment, which the hook inherits, and at what the tool says about the message; a chat command then decides
// nothing. It cannot see a program that an agent wrote and runs outside a sandbox, which docs/limits.md says.
func notPerson(getenv func(string) string, ev *agenthook.Event) string {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	const restart = "close the tool and start it yourself, in a terminal no agent uses"
	switch {
	case ev.NotPerson != "":
		return ev.NotPerson
	case ev.Agent.ID != "":
		return "this message was written for a subagent"
	case getenv("AGENTREADY_SESSION") != "":
		return "this tool was started from an agent's shell (AGENTREADY_SESSION is set); " + restart
	}
	if a := getenv("AGENTREADY_AGENT"); a != "" && a != ev.Tool {
		return "this tool was started by another agent tool (AGENTREADY_AGENT is " + a + "); " + restart
	}
	for _, m := range agentMarks {
		if getenv(m.name) != "" && m.tool != ev.Tool {
			return "this tool was started from " + m.tool + " (" + m.name + " is set); " + restart
		}
	}
	if ev.Tool == "claude-code" {
		attended, entry := getenv("CLAUDE_CODE_SESSION_ATTENDED"), getenv("CLAUDE_CODE_ENTRYPOINT")
		if attended == "0" || attended == "" && strings.HasPrefix(entry, "sdk") {
			return "this Claude Code runs without a person at it"
		}
	}
	return ""
}
