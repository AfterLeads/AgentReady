package cli

import (
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

func init() {
	Register(
		&Command{Path: "mcp list", Summary: "List the MCP servers the project's agent tools start, and whether each is pinned",
			Help: "Reads the MCP settings of the project's agent tools (.mcp.json, .cursor/mcp.json, .roo/mcp.json, " +
				".gemini/settings.json, .vscode/mcp.json, opencode.json, .opencode/opencode.json and .codex/config.toml) and lists each server with " +
				"how it starts, a fingerprint of that, and its pin: pinned, changed since it was pinned, or not pinned. " +
				"Only the names of environment variables are shown; credential values never count toward the fingerprint. " +
				"No server is started.",
			Examples: []string{"agentready mcp list", "agentready mcp list --json"},
			Who:      WhoAny,
			Run:      runMCPList},
		&Command{Path: "mcp pin", Args: "[<server>…]", Summary: "Record MCP servers as checked (human channel)",
			Help: "Pins the named servers (all of them when none is named) with their current fingerprints. With " +
				"guard.require_mcp_pins on, agents may call only pinned servers, and a server whose settings change needs " +
				"pinning again. Pinning says a human checked what the server runs, so it is a human decision.",
			Examples: []string{"agentready mcp pin github", "agentready mcp pin"},
			Who:      WhoHuman, Mutates: true,
			Run: runMCPPin},
	)
}

func runMCPList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	servers, err := e.MCPServers()
	if err != nil {
		return nil, err
	}
	for _, s := range servers {
		how := s.URL
		if how == "" {
			how = strings.TrimSpace(s.Command + " " + strings.Join(s.Args, " "))
		}
		c.Printf("%-20s %-12s %s  %s  (%s)\n", s.Name, s.Pin, s.Fingerprint, how, s.Source)
	}
	pinned := 0
	for _, s := range servers {
		if s.Pin == "pinned" {
			pinned++
		}
	}
	c.Printf("%s, %d pinned\n", core.Count(len(servers), "MCP server"), pinned)
	if e.Cfg.Guard.RequireMCPPins {
		c.Printf("guard.require_mcp_pins is on: agents may call only pinned servers\n")
	}
	return map[string]any{"servers": servers, "require_pinned": e.Cfg.Guard.RequireMCPPins}, nil
}

func runMCPPin(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	what := "Pin every MCP server the project's settings name"
	if len(c.Args) > 0 {
		what = "Pin the MCP servers " + strings.Join(c.Args, ", ")
	}
	if err := c.HumanChannel(what + " as checked: agents may then call them."); err != nil {
		return nil, err
	}
	pinned, err := e.PinMCP(c.Args)
	if err != nil {
		return nil, err
	}
	for _, s := range pinned {
		c.Printf("pinned %s (%s) %s\n", s.Name, s.Source, s.Fingerprint)
	}
	if len(pinned) == 0 {
		c.Printf("no MCP server to pin\n")
	}
	return map[string]any{"pinned": pinned}, nil
}
