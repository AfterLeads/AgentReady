package chatcmd

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		message, name, args string
		lines, plain        bool
	}{
		{"/agentready-lazy on", Lazy, "on", false, false},
		{"  /agentready-lazy   ON \n", Lazy, "ON", false, false},
		{"$agentready-lazy off", Lazy, "off", false, false},
		{"agentready-status", Status, "", false, false},
		{"/AgentReady-Status", Status, "", false, false},
		{"/agentready-lazy on\nand then build it", Lazy, "on and then build it", true, false},
		{"/agentready-answer 2 no refunds\nafter 30 days", Answer, "2 no refunds after 30 days", true, false},
		{"approve AR-APR-0001", Approve, "AR-APR-0001", false, true},
		{"approve AR-RQ-0002", Approve, "AR-RQ-0002", false, true},
		{"deny AR-APR-0001 not sorted", Deny, "AR-APR-0001 not sorted", false, true},
	} {
		call, ok := Parse(c.message)
		if !ok || call.Name != c.name || call.Args != c.args || call.Lines != c.lines || call.Plain != c.plain {
			t.Errorf("%q: %v %+v", c.message, ok, call)
		}
	}
	for _, m := range []string{
		"", "/agentready-plan", "/agentready-lazyon", "/agentready", "/agentready-", "please run /agentready-lazy on",
		"I typed:\n/agentready-lazy on", "`/agentready-lazy on`", "> /agentready-lazy on", "//agentready-lazy on",
		"approve", "approve AR-APR-0001 now", "approve AR-APR-0001\ndeny AR-APR-0002", "Approve AR-APR-0001", "approve AR-FEAT-0001",
		"deny AR-APR-0001\nplease", "you can approve AR-APR-0001", "/agentready-approve-all", "lazy on",
	} {
		if call, ok := Parse(m); ok {
			t.Errorf("%q was read as %+v", m, call)
		}
	}
}

func TestInTerminal(t *testing.T) {
	for message, want := range map[string]string{
		"/agentready-lazy":                         "agentready lazy status",
		"/agentready-lazy on":                      "agentready lazy on",
		"/agentready-lazy seen":                    "agentready mandate checkpoint",
		"/agentready-status":                       "agentready status",
		"/agentready-approve":                      "agentready approval list",
		"/agentready-approve AR-APR-0001":          "agentready approve AR-APR-0001",
		`/agentready-deny AR-APR-0001 it says "x"`: `agentready deny AR-APR-0001 --note "it says 'x'"`,
		"/agentready-answer":                       "agentready interview status",
		"/agentready-answer 2 no refunds":          `agentready interview answer 2 "no refunds"`,
		"/agentready-stop it is wrong":             `agentready stop --reason "it is wrong"`,
	} {
		call, ok := Parse(message)
		if !ok || call.InTerminal() != want {
			t.Errorf("%q: %q, want %q", message, call.InTerminal(), want)
		}
	}
}

// TestCatalogue: every command names itself in its uses, each use parses back to it, and its file tells an agent that
// the command is not its to run.
func TestCatalogue(t *testing.T) {
	for _, c := range Commands {
		if len(c.Uses) == 0 || c.Summary == "" || c.Terminal == "" || Find(c.Name) != c {
			t.Errorf("%s: incomplete", c.Name)
		}
		for _, u := range c.Uses {
			if call, ok := Parse(u.Form); !ok || call.Command != c {
				t.Errorf("%s: its form %q does not parse", c.Name, u.Form)
			}
		}
		body := c.FileBody("$ARGUMENTS")
		if !strings.Contains(body, "$ARGUMENTS") || !strings.Contains(body, "nothing changed") {
			t.Errorf("%s: %s", c.Name, body)
		}
		if c.Name != Status && !strings.Contains(body, "run nothing for it") {
			t.Errorf("%s: the file does not keep the agent out: %s", c.Name, body)
		}
	}
	if Find("plan") != nil {
		t.Error("plan is a skill, not a chat command")
	}
}
