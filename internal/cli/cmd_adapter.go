package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/agenthook"
	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/chatcmd"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/memory/secrets"
)

// MaxOrientationLines bounds the session-start orientation.
const MaxOrientationLines = 40

func init() {
	tools := strings.Join(adapter.ToolNames(), ", ")
	Register(
		&Command{Path: "adapter install", Args: "<tool>…", Summary: "Install the adapter of an agent tool",
			Help: "Writes the tool's files into the project (" + tools + "): skills, roles, the pointer to " +
				".agentready/AGENTREADY.md and, for tools with hooks, the wiring that sends every tool call through the guard. " +
				"Each written path is recorded with its hash in kit/adapters.json and added to .git/info/exclude, so no " +
				"tracked file changes. A file of the user's that would be replaced is backed up first; shared files change " +
				"only inside the agentready markers. Installing again updates the adapter and leaves unchanged files alone.",
			Examples: []string{"agentready adapter install generic", "agentready adapter install claude-code,generic",
				"agentready adapter install opencode --with plugin", "agentready adapter install codex --with agents,hooks",
				"agentready adapter install codex --with none"},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "with", "", "optional parts to turn on, comma-separated (opencode: plugin, the live guard; codex: agents, hooks); none turns them off; "+
					"without it, installing again keeps the parts chosen before; turning off a part an installed adapter has is a human decision")
			},
			Run: runAdapterInstall},
		&Command{Path: "adapter status", Args: "[tool]…", Summary: "Show the installed adapters, their drift and protections",
			Help: "For each installed adapter: every managed file (ok, missing, or drifted when edited by hand), whether the " +
				"engine path its hooks call still holds the engine, the result of a dry-run hook call, and the degradation " +
				"matrix: which protections this tool gets.",
			Examples: []string{"agentready adapter status", "agentready adapter status generic --json"},
			Who:      WhoAny,
			Run:      runAdapterStatus},
		&Command{Path: "adapter sandbox", Args: "[tool]…", Summary: "Show the recommended sandbox and permission settings of each tool",
			Help: "Prints, for each named tool (default: every tool), the sandbox and permission settings that fit this project's " +
				"profile and guard.network, where they go, and what AgentReady cannot enforce. AgentReady writes none of them: " +
				"they belong to your own tool configuration. Tools: " + strings.Join(adapter.SandboxTools(), ", ") + ".",
			Examples: []string{"agentready adapter sandbox claude-code", "agentready adapter sandbox --json"},
			Who:      WhoAny,
			Run:      runAdapterSandbox},
		&Command{Path: "adapter update", Args: "[tool]…", Summary: "Rewrite installed adapters with this engine",
			Help: "Brings the installed adapters (all, or the named ones) up to this engine's kit and records this engine's " +
				"path. A managed file edited by hand is backed up under state/backups/adapters/ before it is rewritten.",
			Examples: []string{"agentready adapter update", "agentready adapter update generic"},
			Who:      WhoAny, Mutates: true,
			Run: runAdapterUpdate},
		&Command{Path: "adapter remove", Args: "<tool>…", Summary: "Remove an adapter's managed content (human channel)",
			Help: "Deletes only what the adapter wrote: its own files (a copy is kept when one was edited by hand) and its " +
				"marker block inside shared files. Files it had replaced come back from their backups, and its entries " +
				"leave .git/info/exclude. Taking a protection away is a human decision.",
			Examples: []string{"agentready adapter remove generic", "agentready adapter remove generic --json"},
			Who:      WhoHuman, Mutates: true,
			Run: runAdapterRemove},
		&Command{Path: "hook agent", Summary: "Answer an agent tool's hook (called by adapters)",
			Help: "The single entry point of the agent-hook contract: reads the tool's payload on standard input, " +
				"normalises it, lets the engine decide and writes the answer in the tool's format. A pre-tool call that cannot " +
				"be decided is denied. --dry-run decides without recording anything. Tools: " + strings.Join(agenthook.Tools(), ", ") +
				". Events: " + strings.Join(agenthook.Events, ", ") + ".",
			Examples: []string{"agentready hook agent --tool claude-code --event pre-tool < payload.json"},
			Who:      WhoInternal, Hidden: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "tool", "", "the agent tool whose payload arrives")
				c.StrFlag(fs, "event", "", "the normalised event")
				c.BoolFlag(fs, "dry-run", "decide without recording")
			},
			Run: runHookAgent},
	)
}

func printAdapterChanges(c *Ctx, chs []*engine.AdapterChange) {
	for _, ch := range chs {
		c.Printf("%s: %s (%d written, %d unchanged, %d removed)\n", ch.Tool, ch.Action, len(ch.Written), len(ch.Unchanged), len(ch.Removed))
		for _, p := range ch.BackedUp {
			c.Printf("  backed up %s under state/backups/adapters/\n", p)
		}
		for _, p := range ch.Restored {
			c.Printf("  restored %s\n", p)
		}
		for _, s := range ch.Skipped {
			c.Printf("  skipped %s\n", s)
		}
		for _, s := range ch.Notes {
			c.Printf("  note: %s\n", s)
		}
	}
}

func adapterResult(chs []*engine.AdapterChange) map[string]any {
	if chs == nil {
		chs = []*engine.AdapterChange{}
	}
	return map[string]any{"adapters": chs}
}

func runAdapterInstall(c *Ctx) (any, error) {
	if _, err := c.Arg(0, "<tool>"); err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	var with []string
	if w := strings.TrimSpace(c.String("with")); w != "" {
		with = splitTools([]string{w})
	}
	tools := splitTools(c.Args)
	// Turning off an optional part of an installed adapter (Codex's hooks, OpenCode's plugin) takes a protection
	// away, as removing the adapter does: the human channel decides it.
	if dropped, err := e.AdapterOptionsDropped(tools, with); err != nil {
		return nil, err
	} else if len(dropped) > 0 {
		if e, err = human(c, func(*engine.Engine) (string, error) {
			return "Turn off " + strings.Join(dropped, ", ") + ": the adapter's files for it leave the project, and the tool " +
				"stops getting the protections they gave it.", nil
		}); err != nil {
			return nil, err
		}
	}
	chs, err := e.AdapterInstall(tools, with)
	if err != nil {
		return nil, err
	}
	printAdapterChanges(c, chs)
	return adapterResult(chs), nil
}

func runAdapterUpdate(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	chs, err := e.AdapterUpdate(splitTools(c.Args))
	if err != nil {
		return nil, err
	}
	if len(chs) == 0 {
		c.Printf("No adapter is installed. Next: agentready adapter install <tool>\n")
	}
	printAdapterChanges(c, chs)
	return adapterResult(chs), nil
}

func runAdapterRemove(c *Ctx) (any, error) {
	if _, err := c.Arg(0, "<tool>"); err != nil {
		return nil, err
	}
	tools := splitTools(c.Args)
	e, err := human(c, func(*engine.Engine) (string, error) {
		return "Remove the adapter of " + strings.Join(tools, ", ") + ": its files and marker blocks leave the project, " +
			"and the tool stops getting the protections the adapter gave it.", nil
	})
	if err != nil {
		return nil, err
	}
	chs, err := e.AdapterRemove(tools)
	if err != nil {
		return nil, err
	}
	printAdapterChanges(c, chs)
	return adapterResult(chs), nil
}

// splitTools accepts "a b" and "a,b".
func splitTools(args []string) []string {
	var out []string
	for _, a := range args {
		for _, t := range strings.Split(a, ",") {
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

func runAdapterStatus(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	rep, err := e.AdapterStatus(splitTools(c.Args))
	if err != nil {
		return nil, err
	}
	if len(rep.Tools) == 0 {
		c.Printf("No adapter is installed (available: %s). Next: agentready adapter install <tool>\n", strings.Join(rep.Available, ", "))
		return rep, nil
	}
	for i, st := range rep.Tools {
		if i > 0 {
			c.Printf("\n")
		}
		c.Printf("%s · %s\n", st.Tool, st.Summary)
		c.Printf("Files    : %d managed, %d drifted, %d missing\n", len(st.Files), st.Drifted, st.Missing)
		for _, f := range st.Files {
			if f.State != "ok" {
				c.Printf("  %-8s %s\n", f.State, f.Path)
			}
		}
		engineState := "ok"
		if !st.EngineOK {
			engineState = "missing: agentready adapter update " + st.Tool
		}
		c.Printf("Engine   : %s (%s)\nHook     : %s\n", st.Engine, engineState, st.Probe)
		if st.Plugin != "" {
			c.Printf("Plugin   : %s\n", st.Plugin)
		}
		if st.Format != "" {
			c.Printf("Version  : %s: agentready adapter update %s\n", st.Format, st.Tool)
		}
		c.Printf("Protection%s Level\n", strings.Repeat(" ", 42))
		for _, m := range st.Matrix {
			c.Printf("  %-50s %s\n", m.Protection, m.Level)
		}
	}
	return rep, nil
}

// orientation is the session-start orientation: the status, at most MaxOrientationLines lines, ending with the
// next command and the file to read.
func orientation(e *engine.Engine) string {
	return strings.Join(capOrientation(statusLines(buildStatus(e))), "\n")
}

// capOrientation keeps the first lines and the last two (the next command and the file to read) within
// MaxOrientationLines, saying how many it left out.
func capOrientation(lines []string) []string {
	if len(lines) <= MaxOrientationLines {
		return lines
	}
	tail := lines[len(lines)-2:]
	keep := MaxOrientationLines - 3
	more := len(lines) - 2 - keep
	return append(append(lines[:keep:keep], fmt.Sprintf("More     : %d more lines in 'agentready status'", more)), tail...)
}

// runHookAgent answers one hook call. It never fails as a command: every problem becomes the tool's own answer, a
// denial for pre-tool.
func runHookAgent(c *Ctx) (any, error) {
	tool, event := c.String("tool"), c.String("event")
	tr, ok := agenthook.Lookup(tool)
	write := func(r agenthook.Reply) (any, error) {
		// The answer can quote the call (a guard reason names the command); a secret in it is redacted (NFR-0010).
		if len(r.Stdout) > 0 {
			_, _ = c.IO.Stdout.Write(secrets.RedactJSON(r.Stdout))
		}
		if r.Stderr != "" {
			_, _ = io.WriteString(c.IO.Stderr, secrets.Redact(r.Stderr)+"\n")
		}
		c.ExitCode = r.Exit
		return nil, nil
	}
	if !ok {
		_, _ = io.WriteString(c.IO.Stderr, "AgentReady: unknown tool "+tool+" (one of "+strings.Join(agenthook.Tools(), ", ")+"); the call is denied\n")
		c.ExitCode = 2
		return nil, nil
	}
	payload, err := io.ReadAll(io.LimitReader(c.IO.Stdin, 8<<20))
	if err != nil {
		return write(tr.Fail(event, "the payload could not be read: "+err.Error()))
	}
	ev, err := tr.Parse(event, payload)
	if err != nil {
		return write(tr.Fail(event, err.Error()))
	}
	e, err := c.Engine()
	if err != nil {
		if ev.Event == agenthook.UserPrompt && ev.Prompt != nil {
			if call, ok := chatcmd.Parse(*ev.Prompt); ok {
				x := core.As(err)
				return write(tr.Render(ev, agenthook.Output{Answer: "Nothing changed: AgentReady could not open this project. " +
					approval.Printable(x.What+". "+x.Why+". "+x.Do) + ".\nIn your own terminal: " + call.InTerminal()}))
			}
		}
		return write(tr.Fail(event, "the project could not be opened: "+err.Error()))
	}
	e.DryRun = c.Bool("dry-run")
	if ev.Event == agenthook.UserPrompt {
		ev.NotPerson = notPerson(c.getenv, ev)
	}
	out, err := func() (out agenthook.Output, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("internal error: %v", r)
			}
		}()
		return e.AgentHook(ev, func() string { return orientation(e) })
	}()
	if err != nil {
		return write(tr.Fail(event, err.Error()))
	}
	return write(tr.Render(ev, out))
}

// SandboxView is one tool's sandbox guidance.
type SandboxView struct {
	Tool     string `json:"tool"`
	Guidance string `json:"guidance"`
}

func runAdapterSandbox(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	names := splitTools(c.Args)
	if len(names) == 0 {
		names = adapter.SandboxTools()
	}
	in := adapter.SandboxInput{Profile: e.Cfg.Profile, Network: e.Cfg.Guard.Network, VaultDir: brand.VaultDir}
	if key, _ := e.KeyStatus(); key != "" {
		// The folder that holds the approval key, written from the home folder as the tool's settings take it.
		in.KeyDir = filepath.ToSlash(filepath.Dir(key))
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if rel, err := filepath.Rel(home, filepath.Dir(key)); err == nil && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
				in.KeyDir = "~/" + filepath.ToSlash(rel)
			}
		}
	}
	out := make([]SandboxView, 0, len(names))
	for i, n := range names {
		g, ok := adapter.SandboxGuidance(n, in)
		if !ok {
			return nil, core.M("AR-E0005", "{value}", n, "{name}", "tool", "{reason}", "there is no sandbox guidance for that tool", "{allowed}", strings.Join(adapter.SandboxTools(), ", "))
		}
		if i > 0 {
			c.Printf("\n")
		}
		c.Printf("%s", g)
		out = append(out, SandboxView{Tool: n, Guidance: g})
	}
	return map[string]any{"tools": out}, nil
}
