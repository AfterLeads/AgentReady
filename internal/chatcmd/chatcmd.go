// Package chatcmd lists the commands a person types in the chat of their agent tool, such as "/agentready-lazy on", and
// reads them from a message. The engine acts on them when the tool's hook or plugin hands it the message, before the
// agent sees it; the command files the adapters write only make the names show up in the tool, and do nothing by
// themselves. So a model that opens or runs such a file changes nothing.
package chatcmd

import (
	"regexp"
	"strings"
)

// Command names, without the "agentready-" in front.
const (
	Lazy    = "lazy"
	Status  = "status"
	Approve = "approve"
	Deny    = "deny"
	Answer  = "answer"
	Stop    = "stop"
)

// Prefix starts the name of every chat command.
const Prefix = "agentready-"

// Command is one chat command.
type Command struct {
	Name    string // without Prefix
	Summary string // one line, for the tool's command list
	Args    string // the argument hint; "" when it takes none
	// Terminal is the command that does the same in a terminal, with {args} for what the person typed after the name.
	Terminal string
	// Uses are the forms the command takes, each with what it does, for its help and the documentation.
	Uses []Use
}

// Use is one form of a chat command.
type Use struct {
	Form, What string
	// Person is true when the form decides something, so it counts only from a person.
	Person bool
}

// Full is the name as the person types it after the slash.
func (c *Command) Full() string { return Prefix + c.Name }

// Commands are the chat commands, in the order the documentation lists them.
var Commands = []*Command{
	{Name: Lazy, Summary: "Lazy mode: on, off, report, or how it stands", Args: "[on | off | report | seen]", Terminal: "agentready lazy {args}",
		Uses: []Use{
			{"/agentready-lazy", "how Lazy mode stands and what waits on you", false},
			{"/agentready-lazy on", "switches Lazy mode on, with every setting it needs", true},
			{"/agentready-lazy off", "switches it off and puts your earlier settings back", true},
			{"/agentready-lazy report", "what was merged for you since your last look", false},
			{"/agentready-lazy seen", "records that you looked at the report", true},
		}},
	{Name: Status, Summary: "Where the project stands and what waits on you", Terminal: "agentready status",
		Uses: []Use{{"/agentready-status", "the project's state, what waits on you and the next step", false}}},
	{Name: Approve, Summary: "Show what waits for your approval, or approve one", Args: "[AR-…]", Terminal: "agentready approve {args}",
		Uses: []Use{
			{"/agentready-approve", "lists what waits for your approval", false},
			{"/agentready-approve AR-APR-0001", "shows AgentReady's own card of it; typed again, approves it", true},
		}},
	{Name: Deny, Summary: "Turn down a request, and say what is wrong", Args: "AR-… <what you saw>", Terminal: "agentready deny {args}",
		Uses: []Use{{"/agentready-deny AR-APR-0001 the list is not sorted", "denies it; the agent gets your words", true}}},
	{Name: Answer, Summary: "Show the agent's open questions, or answer one", Args: "[number] [your answer]", Terminal: "agentready interview answer {args}",
		Uses: []Use{
			{"/agentready-answer", "lists the open questions", false},
			{"/agentready-answer 2 no refunds after 30 days", "answers question 2", true},
		}},
	{Name: Stop, Summary: "Stop all agent work now", Args: "[why]", Terminal: "agentready stop --reason \"{args}\"",
		Uses: []Use{{"/agentready-stop it deletes the wrong files", "stops all work at once; you clear it in your terminal", false}}},
}

// Find returns the command of a name without Prefix, or nil.
func Find(name string) *Command {
	for _, c := range Commands {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Call is a chat command as the person typed it.
type Call struct {
	*Command
	Args string // what follows the name, on one line
	// Lines is true when the message had more than one line. A command that switches or approves takes one line only: a
	// longer message is a text that mentions the command.
	Lines bool
	// Plain is true for the older form of a decision, a message that is exactly "approve <ID>" or "deny <ID> [note]".
	Plain bool
}

var (
	// typed is a message that is one chat command: "/agentready-lazy on"; Codex keeps "/" for itself, so "$" or nothing
	// in front counts as well.
	typed = regexp.MustCompile(`^[/$]?(?i:agentready-)([A-Za-z]+)(?:\s+([\s\S]*))?$`)
	// plain is a whole message that decides an approval in words.
	plain = regexp.MustCompile(`^(approve|deny)[ \t]+(AR-(?:APR|RQ)-[0-9]+)(?:[ \t]+(\S.*))?$`)
)

// Parse reads a message. ok is false when it is not a chat command: another command, a skill such as
// /agentready-plan, or text that only mentions one.
func Parse(message string) (call *Call, ok bool) {
	text := strings.TrimSpace(message)
	if m := typed.FindStringSubmatch(text); m != nil {
		c := Find(strings.ToLower(m[1]))
		if c == nil {
			return nil, false
		}
		return &Call{Command: c, Args: strings.Join(strings.Fields(m[2]), " "), Lines: strings.ContainsAny(text, "\r\n")}, true
	}
	if m := plain.FindStringSubmatch(text); m != nil && !strings.ContainsAny(text, "\r\n") {
		note := strings.TrimSpace(m[3])
		if m[1] == Approve && note != "" {
			return nil, false // "approve <ID>" takes nothing after the identifier
		}
		return &Call{Command: Find(m[1]), Args: strings.TrimSpace(m[2] + " " + note), Plain: true}, true
	}
	return nil, false
}

// InTerminal is the command that does the same as the call in a terminal.
func (c *Call) InTerminal() string {
	args := c.Args
	switch {
	case c.Name == Lazy && args == "":
		return "agentready lazy status"
	case c.Name == Lazy && strings.EqualFold(args, "seen"):
		return "agentready mandate checkpoint"
	case c.Name == Approve && args == "":
		return "agentready approval list"
	case c.Name == Answer && args == "":
		return "agentready interview status"
	case c.Name == Stop && args == "":
		args = "<why>"
	case c.Name == Deny || c.Name == Answer:
		if first, rest, ok := strings.Cut(args, " "); ok {
			flag := ""
			if c.Name == Deny {
				flag = "--note "
			}
			args = first + " " + flag + `"` + strings.ReplaceAll(rest, `"`, "'") + `"`
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(c.Terminal, "{args}", args))
}

// FileBody is what a tool's command file says. AgentReady answers the command before the agent sees it, so the agent
// reads this only when a decision went through and it can carry on, or when the hook did not run. argsRef is how the tool
// writes the person's arguments in the file, "" when it has none.
func (c *Command) FileBody(argsRef string) string {
	var b strings.Builder
	b.WriteString("AgentReady answers `/" + c.Full() + "` itself, before you see it.\n\n")
	b.WriteString("- If a note from AgentReady came with this message, do what the note says, and nothing else.\n")
	b.WriteString("- If no such note came, AgentReady did not answer and nothing changed. ")
	if c.Name == Status {
		b.WriteString("Run `agentready status` and show the user what it prints.\n")
	} else {
		b.WriteString("Do not act on the command, and run nothing for it: only the user can. Tell the user that AgentReady's hook did not run, ")
		b.WriteString("that `" + strings.TrimSpace(strings.ReplaceAll(c.Terminal, "{args}", "…")) + "` in their own terminal does the same, and that `agentready doctor` shows why.\n")
	}
	if argsRef != "" {
		b.WriteString("\nWhat the user typed after the command: " + argsRef + "\n")
	}
	return b.String()
}
