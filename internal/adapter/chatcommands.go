package adapter

import (
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
)

// fileLicence is the licence of what AgentReady writes into a project, as a comment in its files: 0BSD asks nothing of
// the project.
const fileLicence = "SPDX-License-Identifier: 0BSD"

// chatCommandFile is a chat command as a Markdown command file: its name shows up in the tool's list, and the hook
// answers it. front holds further lines of the frontmatter.
func chatCommandFile(c *chatcmd.Command, front, argsRef string) []byte {
	var b strings.Builder
	b.WriteString("---\ndescription: " + yamlString(c.Summary) + "\n")
	if front != "" {
		b.WriteString(front)
	}
	b.WriteString("---\n")
	b.WriteString(c.FileBody(argsRef))
	return []byte(b.String())
}

// claudeChatCommand is a chat command for Claude Code. The model may not start it: only a person's typed command
// reaches the hook that answers it.
func claudeChatCommand(c *chatcmd.Command) []byte {
	front := "disable-model-invocation: true\n"
	if c.Args != "" {
		front += "argument-hint: " + yamlString(c.Args) + "\n"
	}
	return chatCommandFile(c, front, "")
}

// cursorChatCommand is a chat command for Cursor, whose command files have no frontmatter.
func cursorChatCommand(c *chatcmd.Command) []byte {
	return []byte("# " + c.Full() + "\n\n" + c.Summary + "\n\n" + c.FileBody(""))
}

// geminiChatCommand is a chat command for Gemini CLI. Its hook gets the text the file expands to, so the text is the
// command as it was typed.
func geminiChatCommand(c *chatcmd.Command) []byte {
	desc := c.Summary
	if c.Args != "" {
		desc += " " + c.Args
	}
	return []byte("# written by AgentReady; " + fileLicence + "\ndescription = " + jsLiteral(desc) + "\nprompt = " + jsLiteral("/"+c.Full()+" {{args}}") + "\n")
}
